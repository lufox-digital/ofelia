//go:build e2e && unix

// Copyright (c) 2025-2026 Lufox Digital GmbH
// SPDX-License-Identifier: MIT

package e2e

import (
	"context"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/chromedp/chromedp"
)

// TestE2E_WebUI_Feedback drives the real web UI through the feedback paths
// a markup assertion cannot see:
//
//   - a schedule the parser refuses is reported at the Schedule field
//     (aria-invalid, focus, the parser's reason), not only in a toast;
//   - a valid save is confirmed and its row is marked;
//   - Delete asks in the page's dialog with Cancel focused, and Escape
//     keeps the job;
//   - the formatter for the Config tab prints durations the way Go does.
func TestE2E_WebUI_Feedback(t *testing.T) {
	t.Parallel()

	browserPath := chromeExecutable()
	if browserPath == "" {
		t.Skip("no Chrome/Chromium executable found; skipping browser-driven UI test")
	}

	addr := reserveLoopbackAddr(t)
	configPath := writeConfig(t, `[global]
  log-level = info

[job-local "e2e-web-feedback-seed"]
  schedule = @hourly
  command = echo seed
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

	const job = "e2e-web-feedback"
	read := func(what, expr string) string {
		t.Helper()
		got, err := chromedp.Run(ctx, chromedp.Evaluate[string](expr))
		if err != nil {
			t.Fatalf("%s: %v", what, err)
		}
		return got
	}

	err := chromedp.Do(ctx,
		chromedp.Navigate("http://"+addr+"/"),
		chromedp.WaitVisible(chromedp.CSS(`#jobs tbody button.job-name`)),
		chromedp.Click(chromedp.CSS(`#btn-form`)),
		chromedp.SendKeys(chromedp.CSS(`#jobName`), job),
		chromedp.SendKeys(chromedp.CSS(`#jobSchedule`), "every tuesday"),
		chromedp.SendKeys(chromedp.CSS(`#jobCommand`), "echo hi"),
		chromedp.Click(chromedp.CSS(`#formSubmitBtn`)),
		chromedp.WaitVisible(chromedp.CSS(`#jobScheduleError`)),
	)
	if err != nil {
		t.Fatalf("submit a bad schedule: %v", err)
	}
	got := read("read the field error", `[document.activeElement.id,
		document.getElementById('jobSchedule').getAttribute('aria-invalid'),
		document.getElementById('jobScheduleError').textContent].join('|')`)
	if !strings.HasPrefix(got, "jobSchedule|true|invalid schedule: ") {
		t.Fatalf("after a refused schedule: focus|aria-invalid|message = %q, want the Schedule field marked and focused with the parser's reason", got)
	}

	// Editing the marked field clears its error (the input event).
	got = read("correct the schedule", `(() => { const i = document.getElementById('jobSchedule');
		i.value = '@hourly'; i.dispatchEvent(new Event('input'));
		return String(i.hasAttribute('aria-invalid')); })()`)
	if got != "false" {
		t.Fatal("editing the schedule left it marked invalid")
	}
	err = chromedp.Do(ctx,
		chromedp.Click(chromedp.CSS(`#formSubmitBtn`)),
		chromedp.WaitVisible(chromedp.CSS(`#jobs tbody tr.just-saved`)),
		// The toast fills its live region 50 ms after it clears it, so a
		// repeated message is announced again.
		chromedp.Sleep(300*time.Millisecond),
	)
	if err != nil {
		t.Fatalf("save a valid job: %v", err)
	}
	got = read("read the save feedback", `document.querySelector('#jobs tbody tr.just-saved').dataset.jobName + '|' +
		document.getElementById('liveStatus').textContent`)
	if want := job + `|Job "` + job + `" created.`; got != want {
		t.Fatalf("after a save: marked row|announcement = %q, want %q", got, want)
	}

	del := fmt.Sprintf(`#jobs tbody button[data-action="delete"][data-job=%q]`, job)
	err = chromedp.Do(ctx,
		chromedp.Focus(chromedp.CSS(del)),
		chromedp.KeyEvent("\r"),
		chromedp.WaitVisible(chromedp.CSS(`#confirmDialog[open]`)),
	)
	if err != nil {
		t.Fatalf("open the delete confirmation: %v", err)
	}
	if got = read("read the focus in the dialog", `document.activeElement.id`); got != "confirmCancel" {
		t.Fatalf("focus in the delete confirmation = %q, want confirmCancel", got)
	}
	err = chromedp.Do(ctx,
		chromedp.KeyEvent("\x1b"), // Escape
		chromedp.WaitNotPresent(chromedp.CSS(`#confirmDialog[open]`)),
		chromedp.Sleep(uiRefreshInterval+time.Second),
	)
	if err != nil {
		t.Fatalf("cancel the delete: %v", err)
	}
	if got = read("look for the job", fmt.Sprintf(`String(!!document.querySelector('#jobs tbody tr[data-job-name=%q]'))`, job)); got != "true" {
		t.Fatal("Escape in the delete confirmation deleted the job")
	}

	for _, d := range []time.Duration{
		0, 999, 1500, 1234567, 1500 * time.Microsecond, 2*time.Second + 500*time.Millisecond,
		10 * time.Second, 90 * time.Minute, 24 * time.Hour, -3 * time.Second,
	} {
		got = read("format a duration", fmt.Sprintf(`formatGoDuration(%d)`, int64(d)))
		if got != d.String() {
			t.Errorf("formatGoDuration(%d) = %q, Go prints %q", int64(d), got, d.String())
		}
	}
}
