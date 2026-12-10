//go:build e2e && unix

// Copyright (c) 2025-2026 Lufox Digital GmbH
// SPDX-License-Identifier: MIT

package e2e

import (
	"context"
	"testing"
	"time"

	"github.com/chromedp/chromedp"
)

// TestE2E_WebUI_FocusSurvivesRefresh drives the real web UI and pins two
// focus guarantees (WCAG 2.4.3) that the 5s poll used to break:
//
//   - focus on a control in the jobs table stays on that control (same job,
//     same action) after a poll that rebuilt every row;
//   - closing the history dialog returns focus to the job's name button,
//     even when the poll has replaced the button that opened it.
//
// Both only fail after a refresh that changed the data: the job runs every
// second, so every poll tick rebuilds the rows. A markup assertion cannot
// see this; the defect lives in what the rebuild does to document focus.
func TestE2E_WebUI_FocusSurvivesRefresh(t *testing.T) {
	t.Parallel()

	browserPath := chromeExecutable()
	if browserPath == "" {
		t.Skip("no Chrome/Chromium executable found; skipping browser-driven UI test")
	}

	addr := reserveLoopbackAddr(t)
	const job = "e2e-web-focus"
	configPath := writeConfig(t, `[global]
  log-level = info

[job-local "`+job+`"]
  schedule = @every 1s
  command = echo focus
`)
	daemon := startDaemon(t, configPath, "--enable-web", "--web-address="+addr)
	t.Cleanup(func() { daemon.shutdown(t, 15*time.Second) })
	if err := daemon.waitForLog(`Job \"`+job+`\"`, 15*time.Second); err != nil {
		t.Fatalf("job did not run before the UI check: %v\nstdout=%s", err, daemon.stdout.String())
	}

	allocCtx, cancelAlloc := chromedp.NewExecAllocator(context.Background(),
		append(chromedp.DefaultExecAllocatorOptions[:], chromedp.ExecPath(browserPath))...)
	t.Cleanup(cancelAlloc)
	browserCtx, cancelBrowser := chromedp.NewContext(allocCtx)
	t.Cleanup(cancelBrowser)
	ctx, cancelTimeout := context.WithTimeout(browserCtx, 90*time.Second)
	t.Cleanup(cancelTimeout)

	const (
		nameBtn = `#jobs tbody button.job-name`
		runBtn  = `#jobs tbody button[data-action="run"]`
		// "job/action" of the focused element, or the tag name when focus
		// left the table.
		focused = `(() => { const a = document.activeElement;
			return a && a.dataset && a.dataset.job ? a.dataset.job + '/' + a.dataset.action : (a ? a.tagName : 'none'); })()`
	)
	// Long enough for at least one poll tick that rebuilds the rows.
	const pastRefresh = uiRefreshInterval + 2*time.Second

	err := chromedp.Do(ctx,
		chromedp.Navigate("http://"+addr+"/"),
		chromedp.WaitVisible(chromedp.CSS(runBtn)),
		chromedp.Focus(chromedp.CSS(runBtn)),
		chromedp.Sleep(pastRefresh),
	)
	if err != nil {
		t.Fatalf("drive the jobs table: %v", err)
	}
	got, err := chromedp.Run(ctx, chromedp.Evaluate[string](focused))
	if err != nil {
		t.Fatalf("drive the jobs table: %v", err)
	}
	if got != job+"/run" {
		t.Fatalf("focus after a refresh = %q, want %q (the rebuild dropped focus)", got, job+"/run")
	}

	err = chromedp.Do(ctx,
		chromedp.Focus(chromedp.CSS(nameBtn)),
		chromedp.KeyEvent("\r"),
		chromedp.WaitVisible(chromedp.CSS(`#historyModal[open]`)),
		chromedp.Sleep(pastRefresh),
		chromedp.KeyEvent("\x1b"), // Escape
		chromedp.WaitNotPresent(chromedp.CSS(`#historyModal[open]`)),
	)
	if err == nil {
		got, err = chromedp.Run(ctx, chromedp.Evaluate[string](focused))
	}
	if err != nil {
		t.Fatalf("open and close the history dialog: %v", err)
	}
	if got != job+"/history" {
		t.Fatalf("focus after closing the history dialog = %q, want %q", got, job+"/history")
	}

	// And it stays there through the next rebuild.
	if err := chromedp.Do(ctx, chromedp.Sleep(pastRefresh)); err != nil {
		t.Fatalf("wait out a refresh: %v", err)
	}
	if got, err = chromedp.Run(ctx, chromedp.Evaluate[string](focused)); err != nil {
		t.Fatalf("wait out a refresh: %v", err)
	}
	if got != job+"/history" {
		t.Fatalf("focus one refresh after closing the dialog = %q, want %q", got, job+"/history")
	}
}
