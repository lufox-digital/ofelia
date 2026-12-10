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

// TestE2E_WebUI_ToastAndFocusRestore pins three behaviors of the toast and
// of the focus restore after a poll rebuild, each of which a user hits:
//
//   - the error toast's Dismiss button is drawn in the page's text color
//     (Pico's button rule turned it white on the white card), and the toast
//     text does not swallow clicks meant for the rows beneath it;
//   - a tooltip dismissed with Escape stays dismissed when the poll rebuilds
//     the row and focus is put back on the new button (SC 1.4.13);
//   - a job the form asked to focus after a save is forgotten when the
//     refresh after that save did not render, so a later poll does not pull
//     focus out of whatever the user is doing by then.
func TestE2E_WebUI_ToastAndFocusRestore(t *testing.T) {
	t.Parallel()

	browserPath := chromeExecutable()
	if browserPath == "" {
		t.Skip("no Chrome/Chromium executable found; skipping browser-driven UI test")
	}

	addr := reserveLoopbackAddr(t)
	const job = "e2e-web-restore"
	configPath := writeConfig(t, `[global]
  log-level = info

[job-local "`+job+`"]
  schedule = @every 1s
  command = echo restore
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

	const runBtn = `#jobs tbody button[data-action="run"]`
	pastRefresh := uiRefreshInterval + 2*time.Second

	if err := chromedp.Do(ctx,
		chromedp.Navigate("http://"+addr+"/"),
		chromedp.WaitVisible(chromedp.CSS(runBtn)),
	); err != nil {
		t.Fatalf("load the UI: %v", err)
	}

	t.Run("dismiss button readable, toast text lets clicks through", func(t *testing.T) {
		type toastState struct {
			Button string `json:"button"`
			Body   string `json:"body"`
			OnText bool   `json:"onText"`
		}
		err := chromedp.Do(ctx,
			chromedp.Evaluate[chromedp.Void](`toast.error('e2e failure')`),
			chromedp.WaitVisible(chromedp.CSS(`#notice .notice-close`)),
			chromedp.Sleep(300*time.Millisecond), // the fade-in
		)
		if err != nil {
			t.Fatalf("show an error toast: %v", err)
		}
		got, err := chromedp.Run(ctx, chromedp.Evaluate[toastState](`(() => {
				const b = document.querySelector('#notice .notice-close');
				const r = document.querySelector('#notice span').getBoundingClientRect();
				const hit = document.elementFromPoint(r.left + r.width / 2, r.top + r.height / 2);
				return { button: getComputedStyle(b).color, body: getComputedStyle(document.body).color,
					onText: !!(hit && hit.closest('#notice')) };
			})()`))
		if err != nil {
			t.Fatalf("read the toast: %v", err)
		}
		if got.Button != got.Body {
			t.Errorf("Dismiss color = %s, want the page text color %s", got.Button, got.Body)
		}
		if got.OnText {
			t.Errorf("a click on the toast text hits the toast; it should reach the page beneath")
		}
		if err := chromedp.Do(ctx, chromedp.Evaluate[chromedp.Void](`document.querySelector('#notice .notice-close').click()`)); err != nil {
			t.Fatalf("dismiss the toast: %v", err)
		}
	})

	t.Run("dismissed tooltip stays dismissed across a rebuild", func(t *testing.T) {
		err := chromedp.Do(ctx,
			chromedp.Focus(chromedp.CSS(runBtn)),
			chromedp.KeyEvent("\x1b"), // Escape dismisses the bubble
			chromedp.Sleep(pastRefresh),
		)
		if err != nil {
			t.Fatalf("focus, dismiss and wait out a refresh: %v", err)
		}
		got, err := chromedp.Run(ctx, chromedp.Evaluate[string](`(() => { const a = document.activeElement;
				const tip = document.getElementById('custom-tooltip');
				return (a && a.dataset ? a.dataset.action : 'none') + '/' + (tip.hidden ? 'hidden' : 'shown'); })()`))
		if err != nil {
			t.Fatalf("read focus and tooltip: %v", err)
		}
		if got != "run/hidden" {
			t.Fatalf("after a rebuild: focus/tooltip = %q, want %q", got, "run/hidden")
		}
	})

	t.Run("save whose refresh did not render does not steal focus later", func(t *testing.T) {
		// The create answers 201 and every dashboard request fails while
		// the stub is in place, so the refresh after the save renders
		// nothing. The job name is the configured job, which the next
		// real poll renders.
		err := chromedp.Do(ctx,
			chromedp.Evaluate[chromedp.Void](`(() => {
				window.__realFetch = window.fetch;
				window.fetch = (u, o) => {
					const s = String(u);
					if (s.includes('/api/jobs/create')) return Promise.resolve(new Response('', { status: 201 }));
					if (s.includes('/api/dashboard')) return Promise.reject(new TypeError('stubbed'));
					return window.__realFetch(u, o);
				};
				document.getElementById('jobName').value = '`+job+`';
				document.getElementById('jobSchedule').value = '@every 1s';
				document.getElementById('jobForm').requestSubmit();
			})()`),
			chromedp.Sleep(time.Second),
			chromedp.Evaluate[chromedp.Void](`window.fetch = window.__realFetch`),
			chromedp.Focus(chromedp.CSS(`#jobSearch`)),
			chromedp.Sleep(pastRefresh),
		)
		if err != nil {
			t.Fatalf("submit with a failing refresh, then wait out a poll: %v", err)
		}
		got, err := chromedp.Run(ctx, chromedp.Evaluate[string](
			`document.activeElement ? (document.activeElement.id || document.activeElement.dataset.action || document.activeElement.tagName) : 'none'`))
		if err != nil {
			t.Fatalf("read focus: %v", err)
		}
		if got != "jobSearch" {
			t.Fatalf("focus a poll after the save = %q, want %q (a stale focus request moved it)", got, "jobSearch")
		}
	})
}
