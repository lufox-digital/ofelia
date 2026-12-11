//go:build e2e && unix

// Copyright (c) 2025-2026 Lufox Digital GmbH
// SPDX-License-Identifier: MIT

package e2e

import (
	"context"
	"testing"
	"time"

	"github.com/chromedp/chromedp"
	"golang.org/x/crypto/bcrypt"
)

// TestE2E_WebUI_LoginErrorSurvivesAndRepeats pins two defects of the
// sign-in error (https://github.com/lufox-digital/ofelia/issues/1007):
//
//   - a request sent before the dialog opened (the poll, a history load,
//     a row action) can answer 401 after the user's failed attempt. Its
//     handler blanked "Invalid username or password." (showLogin() without
//     a message) or replaced it with "Your session has expired." (apiPost)
//     before the user could read it. The poll itself pauses while the
//     dialog is open, so the test makes those late calls directly;
//   - a second failed attempt wrote the same text into the role="alert"
//     element, an unchanged alert that screen readers do not announce
//     again. The element must be emptied before it is refilled.
func TestE2E_WebUI_LoginErrorSurvivesAndRepeats(t *testing.T) {
	t.Parallel()

	browserPath := chromeExecutable()
	if browserPath == "" {
		t.Skip("no Chrome/Chromium executable found; skipping browser-driven UI test")
	}

	const username = "admin"
	hash, err := bcrypt.GenerateFromPassword([]byte("e2e-login-error-password"), bcrypt.MinCost)
	if err != nil {
		t.Fatalf("hash password: %v", err)
	}
	addr := reserveLoopbackAddr(t)
	configPath := writeConfig(t, `[global]
  log-level = info
  web-auth-enabled = true
  web-username = `+username+`
  web-password-hash = `+string(hash)+`
  web-secret-key = e2e-login-error-secret-key-at-least-32-chars

[job-local "e2e-web-login-error"]
  schedule = @every 1h
  command = echo login-error
`)
	daemon := startDaemon(t, configPath, "--enable-web", "--web-address="+addr)
	t.Cleanup(func() { daemon.shutdown(t, 15*time.Second) })

	allocCtx, cancelAlloc := chromedp.NewExecAllocator(context.Background(),
		append(chromedp.DefaultExecAllocatorOptions[:], chromedp.ExecPath(browserPath))...)
	t.Cleanup(cancelAlloc)
	browserCtx, cancelBrowser := chromedp.NewContext(allocCtx)
	t.Cleanup(cancelBrowser)
	ctx, cancelTimeout := context.WithTimeout(browserCtx, 90*time.Second)
	t.Cleanup(cancelTimeout)

	const (
		invalid    = "Invalid username or password."
		errorText  = `document.getElementById('loginError').textContent`
		showsError = errorText + ` === '` + invalid + `'`
		// Every text the alert has held since the observer started, in order,
		// and where the submit button stood at each.
		observe = `globalThis.alertTexts = []; globalThis.buttonTops = new Set();
			new MutationObserver(() => {
				alertTexts.push(document.getElementById('loginError').textContent);
				buttonTops.add(document.getElementById('loginSubmit').getBoundingClientRect().top);
			}).observe(document.getElementById('loginError'), {childList: true, characterData: true, subtree: true});`
	)
	// The first failure waits for the message; the second, whose message is
	// already on screen, for the observer to have seen the alert refilled.
	waitFor := showsError
	fail := func() error {
		return chromedp.Do(ctx,
			chromedp.Evaluate[chromedp.Void](`document.getElementById('loginPass').value = ''`),
			chromedp.SendKeys(chromedp.CSS(`#loginPass`), "wrong-password"),
			chromedp.Click(chromedp.CSS(`#loginSubmit`)),
			chromedp.Poll[chromedp.Void](waitFor, chromedp.WithPollingTimeout(15*time.Second)),
		)
	}

	err = chromedp.Do(ctx,
		chromedp.Navigate("http://"+addr+"/"),
		chromedp.Poll[chromedp.Void](`document.getElementById('loginDialog').open`,
			chromedp.WithPollingTimeout(15*time.Second)),
		chromedp.SendKeys(chromedp.CSS(`#loginUser`), username),
	)
	if err == nil {
		err = fail()
	}
	if err != nil {
		t.Fatalf("a failed sign-in showed no error: %v", err)
	}

	// The password field names the error as its description.
	describedBy, err := chromedp.Run(ctx,
		chromedp.Evaluate[string](`document.getElementById('loginPass').getAttribute('aria-describedby') || ''`))
	if err != nil || describedBy != "loginError" {
		t.Fatalf("#loginPass aria-describedby = %q (err %v), want loginError", describedBy, err)
	}

	// A late 401 from a request sent before the dialog opened.
	got, err := chromedp.Run(ctx, chromedp.Evaluate[string](`showLogin(), `+errorText))
	if err != nil || got != invalid {
		t.Fatalf("sign-in error after a late 401 = %q (err %v), want %q kept", got, err, invalid)
	}
	// The same from an action's request, which answers 401 for real: the
	// server has no session to run the job with.
	got, err = chromedp.Run(ctx, chromedp.Evaluate[string](
		`apiPost('/api/jobs/run', {name: 'e2e-web-login-error'}).then(() => `+errorText+`)`,
		chromedp.EvalAwaitPromise))
	if err != nil || got != invalid {
		t.Fatalf("sign-in error after an action's late 401 = %q (err %v), want %q kept", got, err, invalid)
	}

	// A second identical failure: the alert must be emptied, then refilled.
	waitFor = `alertTexts.length > 0 && alertTexts.at(-1) === '` + invalid + `'`
	err = chromedp.Do(ctx, chromedp.Evaluate[chromedp.Void](observe))
	if err == nil {
		err = fail()
	}
	if err != nil {
		t.Fatalf("a second failed sign-in showed no error: %v", err)
	}
	texts, err := chromedp.Run(ctx, chromedp.Evaluate[[]string](`alertTexts`))
	if err != nil {
		t.Fatalf("reading the recorded alert texts: %v", err)
	}
	emptied := -1
	for i, s := range texts {
		if s == "" {
			emptied = i
			break
		}
	}
	if emptied < 0 || texts[len(texts)-1] != invalid {
		t.Fatalf("alert texts during the second failure = %q; want it emptied and then refilled with %q", texts, invalid)
	}
	// The emptied line keeps its height: the button does not jump.
	tops, err := chromedp.Run(ctx, chromedp.Evaluate[int](`buttonTops.size`))
	if err != nil || tops != 1 {
		t.Fatalf("the sign-in button stood at %d positions while the error was refilled (err %v), want 1", tops, err)
	}
}
