//go:build e2e && unix

// Copyright (c) 2025-2026 Lufox Digital GmbH
// SPDX-License-Identifier: MIT

package e2e

import (
	"context"
	"testing"
	"time"

	"github.com/chromedp/chromedp"
	"github.com/chromedp/chromedp/kb"
)

// TestE2E_WebUI_ToastAndFocusRestore pins behaviors of the toast, the tabs
// and the focus restore after a poll rebuild, each of which a user hits:
//
//   - the error toast's Dismiss button is drawn in the page's text color
//     (Pico's button rule turned it white on the white card); the error text
//     can be selected, while a transient toast lets clicks through to the
//     rows beneath it;
//   - Dismiss leaves focus alone when the click did not focus it, and the
//     toast moves away from a control it would hide (SC 2.4.11);
//   - a tooltip shown to a keyboard user comes back when the poll rebuilds
//     the row and focus is put back on the new button, and one dismissed
//     with Escape stays dismissed (SC 1.4.13);
//   - arrow keys with Ctrl, Alt or Meta are left to the browser;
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
		// Input events give the page window focus; without it DOM focus
		// moves activeElement but fires no focusin, which the toast and
		// the tooltip listen to.
		chromedp.Click(chromedp.CSS(`#jobSearch`)),
	); err != nil {
		t.Fatalf("load the UI: %v", err)
	}

	// markRows tags the current row buttons; waitForRebuild then waits until
	// the poll has replaced them, so an assertion after it cannot pass
	// against rows a refresh never rebuilt.
	const markRows = `document.querySelectorAll('#jobs tbody button').forEach(b => { b.dataset.e2eOld = '1'; })`
	waitForRebuild := func(t *testing.T) {
		t.Helper()
		limit := pastRefresh + 5*time.Second
		for deadline := time.Now().Add(limit); time.Now().Before(deadline); time.Sleep(200 * time.Millisecond) {
			gone, err := chromedp.Run(ctx, chromedp.Evaluate[bool](`!document.querySelector('#jobs tbody [data-e2e-old]')`))
			if err != nil {
				t.Fatalf("read the jobs table: %v", err)
			}
			if gone {
				return
			}
		}
		t.Fatalf("the poll did not rebuild the jobs table within %v", limit)
	}

	// onToastText reports whether a click on the toast's text hits the toast.
	const onToastText = `(() => {
		const r = document.querySelector('#notice span').getBoundingClientRect();
		const hit = document.elementFromPoint(r.left + r.width / 2, r.top + r.height / 2);
		return !!(hit && hit.closest('#notice')); })()`

	t.Run("dismiss button readable, error text selectable, transient toast lets clicks through", func(t *testing.T) {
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
		if !got.OnText {
			t.Errorf("the error toast's text does not take the pointer, so it cannot be selected")
		}
		// The rest of the error toast (its padding) lets clicks through.
		onPadding, err := chromedp.Run(ctx, chromedp.Evaluate[bool](`(() => {
			const r = document.getElementById('notice').getBoundingClientRect();
			const hit = document.elementFromPoint(r.left + 6, r.top + 3);
			return !!(hit && hit.closest('#notice')); })()`))
		if err != nil {
			t.Fatalf("read the toast padding: %v", err)
		}
		if onPadding {
			t.Errorf("a click on the error toast's padding hits the toast; it should reach the page beneath")
		}
		err = chromedp.Do(ctx,
			chromedp.Evaluate[chromedp.Void](`document.querySelector('#notice .notice-close').click()`),
			chromedp.Evaluate[chromedp.Void](`toast.success('e2e done')`),
			chromedp.Sleep(300*time.Millisecond),
		)
		if err != nil {
			t.Fatalf("dismiss, then show a success toast: %v", err)
		}
		onText, err := chromedp.Run(ctx, chromedp.Evaluate[bool](onToastText))
		if err != nil {
			t.Fatalf("read the success toast: %v", err)
		}
		if onText {
			t.Errorf("a click on a success toast hits the toast; it should reach the page beneath")
		}
	})

	t.Run("keyboard tooltip comes back after a rebuild", func(t *testing.T) {
		err := chromedp.Do(ctx,
			chromedp.Focus(chromedp.CSS(`#jobSearch`)),
			chromedp.KeyEvent(kb.Tab), // keyboard focus, so :focus-visible
			chromedp.Focus(chromedp.CSS(runBtn)),
			chromedp.Evaluate[chromedp.Void](markRows),
		)
		if err != nil {
			t.Fatalf("focus the Run button: %v", err)
		}
		waitForRebuild(t)
		got, err := chromedp.Run(ctx, chromedp.Evaluate[string](`(() => { const a = document.activeElement;
			const tip = document.getElementById('custom-tooltip');
			return (a && a.dataset ? a.dataset.action : 'none') + '/' + (tip.hidden ? 'hidden' : 'shown') +
				(a && a.matches(':focus-visible') ? '' : ' (not focus-visible)'); })()`))
		if err != nil {
			t.Fatalf("read focus and tooltip: %v", err)
		}
		if got != "run/shown" {
			t.Fatalf("after a rebuild: focus/tooltip = %q, want %q", got, "run/shown")
		}
	})

	t.Run("dismissed tooltip stays dismissed across a rebuild", func(t *testing.T) {
		err := chromedp.Do(ctx,
			chromedp.Focus(chromedp.CSS(runBtn)),
			chromedp.KeyEvent("\x1b"), // Escape dismisses the bubble
			chromedp.Evaluate[chromedp.Void](markRows),
		)
		if err != nil {
			t.Fatalf("focus and dismiss the tooltip: %v", err)
		}
		waitForRebuild(t)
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

	t.Run("Dismiss clicked without taking focus leaves focus alone", func(t *testing.T) {
		// Safari and Firefox on macOS do not focus a clicked button.
		err := chromedp.Do(ctx,
			chromedp.Focus(chromedp.CSS(`#jobSearch`)),
			chromedp.Evaluate[chromedp.Void](`toast.error('e2e failure')`),
			chromedp.WaitVisible(chromedp.CSS(`#notice .notice-close`)),
			chromedp.Evaluate[chromedp.Void](`document.querySelector('#notice .notice-close').click()`),
		)
		if err != nil {
			t.Fatalf("dismiss with a click that does not focus: %v", err)
		}
		id, err := chromedp.Run(ctx, chromedp.Evaluate[string](`document.activeElement.id`))
		if err != nil {
			t.Fatalf("read focus: %v", err)
		}
		if id != "jobSearch" {
			t.Fatalf("focus after Dismiss = %q, want jobSearch", id)
		}
	})

	t.Run("Dismiss returns focus to the origin after the window regained focus", func(t *testing.T) {
		// Returning to the window fires focus on Dismiss again, with no
		// relatedTarget; the origin must survive that.
		err := chromedp.Do(ctx,
			chromedp.Focus(chromedp.CSS(runBtn)),
			chromedp.Evaluate[chromedp.Void](`toast.error('e2e failure')`),
			chromedp.WaitVisible(chromedp.CSS(`#notice .notice-close`)),
			chromedp.Focus(chromedp.CSS(`#notice .notice-close`)),
			chromedp.Evaluate[chromedp.Void](
				`document.querySelector('#notice .notice-close').dispatchEvent(new FocusEvent('focus', { relatedTarget: null }))`),
			chromedp.KeyEvent("\r"),
		)
		if err != nil {
			t.Fatalf("dismiss after the window regained focus: %v", err)
		}
		got, err := chromedp.Run(ctx, chromedp.Evaluate[string](
			`document.activeElement ? (document.activeElement.dataset.action || document.activeElement.id) : 'none'`))
		if err != nil {
			t.Fatalf("read focus: %v", err)
		}
		if got != "run" {
			t.Fatalf("focus after Dismiss = %q, want the Run button it came from", got)
		}
	})

	t.Run("Dismiss forgets the origin of an earlier toast", func(t *testing.T) {
		// The first toast returns focus to Run; the second is reached from
		// <body>, so it has no origin and Dismiss falls back to the tab.
		err := chromedp.Do(ctx,
			chromedp.Focus(chromedp.CSS(runBtn)),
			chromedp.Evaluate[chromedp.Void](`toast.error('e2e failure')`),
			chromedp.WaitVisible(chromedp.CSS(`#notice .notice-close`)),
			chromedp.Focus(chromedp.CSS(`#notice .notice-close`)),
			chromedp.KeyEvent("\r"),
			chromedp.Evaluate[chromedp.Void](`document.activeElement.blur()`),
			chromedp.Evaluate[chromedp.Void](`toast.error('e2e failure again')`),
			chromedp.WaitVisible(chromedp.CSS(`#notice .notice-close`)),
			chromedp.Evaluate[chromedp.Void](`document.querySelector('#notice .notice-close').focus()`),
			chromedp.KeyEvent("\r"),
		)
		if err != nil {
			t.Fatalf("dismiss two toasts: %v", err)
		}
		got, err := chromedp.Run(ctx, chromedp.Evaluate[string](
			`document.activeElement ? (document.activeElement.dataset.action || document.activeElement.id) : 'none'`))
		if err != nil {
			t.Fatalf("read focus: %v", err)
		}
		if got != "btn-jobs" {
			t.Fatalf("focus after the second Dismiss = %q, want the selected tab (the first toast's origin leaked)", got)
		}
	})

	t.Run("Dismiss scrolls back to the origin for the keyboard only", func(t *testing.T) {
		err := chromedp.Do(ctx,
			chromedp.Evaluate[chromedp.Void](`(() => {
				const s = document.createElement('div');
				s.id = 'e2e-spacer';
				s.style.height = '4000px';
				document.body.append(s);
			})()`),
			chromedp.Focus(chromedp.CSS(runBtn)),
			chromedp.Evaluate[chromedp.Void](`toast.error('e2e failure')`),
			chromedp.WaitVisible(chromedp.CSS(`#notice .notice-close`)),
			chromedp.Evaluate[chromedp.Void](`window.scrollTo(0, 2000)`),
			chromedp.Click(chromedp.CSS(`#notice .notice-close`)),
		)
		if err != nil {
			t.Fatalf("dismiss with the mouse: %v", err)
		}
		y, err := chromedp.Run(ctx, chromedp.Evaluate[float64](`window.scrollY`))
		if err != nil {
			t.Fatalf("read scroll: %v", err)
		}
		if y != 2000 {
			t.Errorf("scrollY after a mouse Dismiss = %v, want 2000 (the page jumped back to the row)", y)
		}
		// A keyboard user is taken back to the row.
		err = chromedp.Do(ctx,
			chromedp.Focus(chromedp.CSS(runBtn)),
			chromedp.Evaluate[chromedp.Void](`toast.error('e2e failure')`),
			chromedp.WaitVisible(chromedp.CSS(`#notice .notice-close`)),
			chromedp.Evaluate[chromedp.Void](`window.scrollTo(0, 2000)`),
			chromedp.Focus(chromedp.CSS(`#notice .notice-close`)),
			chromedp.KeyEvent("\r"),
		)
		if err != nil {
			t.Fatalf("dismiss with the keyboard: %v", err)
		}
		y, err = chromedp.Run(ctx, chromedp.Evaluate[float64](`window.scrollY`))
		if err != nil {
			t.Fatalf("read scroll: %v", err)
		}
		if err := chromedp.Do(ctx, chromedp.Evaluate[chromedp.Void](
			`document.getElementById('e2e-spacer').remove(); window.scrollTo(0, 0)`)); err != nil {
			t.Fatalf("clean up the spacer: %v", err)
		}
		if y >= 2000 {
			t.Errorf("scrollY after a keyboard Dismiss = %v, want the row scrolled into view", y)
		}
	})

	t.Run("a settled toast stays put for a control just above it", func(t *testing.T) {
		err := chromedp.Do(ctx,
			chromedp.Evaluate[chromedp.Void](`document.activeElement.blur()`),
			chromedp.Evaluate[chromedp.Void](`toast.error('e2e failure')`),
			chromedp.Sleep(400*time.Millisecond), // the fade-in settles
			chromedp.Evaluate[chromedp.Void](`(() => {
				const n = document.getElementById('notice');
				n.classList.remove('top');
				const r = n.getBoundingClientRect();
				const b = document.createElement('button');
				b.id = 'e2e-above';
				b.textContent = 'above';
				b.style.cssText = 'position:fixed;width:auto;height:20px;padding:0;left:' + (r.left + 10) + 'px;top:' + (r.top - 25) + 'px';
				document.body.append(b);
			})()`),
			chromedp.Focus(chromedp.CSS(`#e2e-above`)),
		)
		if err != nil {
			t.Fatalf("focus a control above the toast: %v", err)
		}
		moved, err := chromedp.Run(ctx, chromedp.Evaluate[bool](
			`document.getElementById('notice').classList.contains('top')`))
		if err != nil {
			t.Fatalf("read the toast: %v", err)
		}
		if err := chromedp.Do(ctx, chromedp.Evaluate[chromedp.Void](`(() => {
			document.getElementById('e2e-above').remove();
			document.querySelector('#notice .notice-close').click();
		})()`)); err != nil {
			t.Fatalf("clean up the probe and the toast: %v", err)
		}
		if moved {
			t.Fatalf("the toast moved to the top for a control 5px above it that it does not cover")
		}
	})

	t.Run("toast moves off a control it would hide", func(t *testing.T) {
		// A control placed where the toast sits, as the last table row's
		// buttons are when the table fills the viewport.
		err := chromedp.Do(ctx,
			chromedp.Evaluate[chromedp.Void](`(() => {
				const b = document.createElement('button');
				b.id = 'e2e-probe'; b.textContent = 'probe';
				b.style.cssText = 'position:fixed;right:2rem;bottom:1.5rem;width:auto';
				document.querySelector('main').appendChild(b);
				toast.error('e2e failure');
			})()`),
			chromedp.WaitVisible(chromedp.CSS(`#notice .notice-close`)),
			chromedp.Focus(chromedp.CSS(`#e2e-probe`)),
			chromedp.Sleep(300*time.Millisecond),
		)
		if err != nil {
			t.Fatalf("focus a control under the toast: %v", err)
		}
		const overlapJS = `(() => {
			const a = document.getElementById('e2e-probe').getBoundingClientRect();
			const b = document.getElementById('notice').getBoundingClientRect();
			return a.left < b.right && b.left < a.right && a.top < b.bottom && b.top < a.bottom; })()`
		overlap, err := chromedp.Run(ctx, chromedp.Evaluate[bool](overlapJS))
		if err != nil {
			t.Fatalf("read the positions: %v", err)
		}
		if overlap {
			t.Errorf("the toast still covers the focused control")
		}
		// A new error toast while focus stays on a control that the settled
		// toast overlaps by 2px. At show() the fade-in still holds the box
		// 8px lower, so a check of the box as it is then misses the overlap.
		err = chromedp.Do(ctx,
			chromedp.Evaluate[chromedp.Void](`(() => {
				const n = document.getElementById('notice');
				n.classList.remove('top');
				const r = n.getBoundingClientRect();
				document.querySelector('#notice .notice-close').click();
				const b = document.getElementById('e2e-probe');
				b.style.cssText = 'position:fixed;width:auto;height:20px;padding:0;left:' + (r.left + 10) + 'px;top:' + (r.top - 18) + 'px';
			})()`),
			chromedp.Sleep(300*time.Millisecond), // the toast fades out
			chromedp.Focus(chromedp.CSS(`#e2e-probe`)),
			chromedp.Evaluate[chromedp.Void](`toast.error('e2e failure again')`),
			chromedp.Sleep(300*time.Millisecond),
		)
		if err != nil {
			t.Fatalf("show a toast over the focused control: %v", err)
		}
		if overlap, err = chromedp.Run(ctx, chromedp.Evaluate[bool](overlapJS)); err != nil {
			t.Fatalf("read the positions: %v", err)
		}
		if overlap {
			t.Errorf("a toast shown while the control had focus covers it")
		}
		if err := chromedp.Do(ctx, chromedp.Evaluate[chromedp.Void](
			`document.getElementById('e2e-probe').remove(), document.querySelector('#notice .notice-close').click()`)); err != nil {
			t.Fatalf("clean up: %v", err)
		}
	})

	t.Run("modified arrow keys are left to the browser", func(t *testing.T) {
		err := chromedp.Do(ctx,
			chromedp.Focus(chromedp.CSS(`#btn-jobs`)),
			chromedp.KeyEvent(kb.End, chromedp.KeyModifiers(kb.ModifierCtrl)),
		)
		if err != nil {
			t.Fatalf("press Ctrl+End on the tabs: %v", err)
		}
		sel, err := chromedp.Run(ctx, chromedp.Evaluate[string](`document.getElementById('btn-jobs').getAttribute('aria-selected')`))
		if err != nil {
			t.Fatalf("read the selected tab: %v", err)
		}
		if sel != "true" {
			t.Errorf("Ctrl+End switched the tab; the browser shortcut was swallowed")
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
			// Where the save leaves focus when the row is not rendered; a
			// request still armed would move it on the next poll.
			chromedp.Focus(chromedp.CSS(`#btn-jobs`)),
			chromedp.Evaluate[chromedp.Void](markRows),
		)
		if err != nil {
			t.Fatalf("submit with a failing refresh: %v", err)
		}
		waitForRebuild(t)
		got, err := chromedp.Run(ctx, chromedp.Evaluate[string](
			`document.activeElement ? (document.activeElement.id || document.activeElement.dataset.action || document.activeElement.tagName) : 'none'`))
		if err != nil {
			t.Fatalf("read focus: %v", err)
		}
		if got != "btn-jobs" {
			t.Fatalf("focus a poll after the save = %q, want %q (a stale focus request moved it)", got, "btn-jobs")
		}
	})

	t.Run("a save focuses its row when the refresh did not render", func(t *testing.T) {
		// Same failing refresh, but focus stays where the save put it: the
		// row is in the table already, so focus goes there at once.
		err := chromedp.Do(ctx,
			chromedp.Evaluate[chromedp.Void](`(() => {
				window.fetch = (u, o) => {
					const s = String(u);
					if (s.includes('/api/jobs/create')) return Promise.resolve(new Response('', { status: 201 }));
					if (s.includes('/api/dashboard')) return Promise.reject(new TypeError('stubbed'));
					return window.__realFetch(u, o);
				};
				switchTab('form');
				document.getElementById('jobName').value = '`+job+`';
				document.getElementById('jobSchedule').value = '@every 1s';
				document.getElementById('jobForm').requestSubmit();
			})()`),
			chromedp.Sleep(time.Second),
			chromedp.Evaluate[chromedp.Void](`window.fetch = window.__realFetch`),
		)
		if err != nil {
			t.Fatalf("submit with a failing refresh: %v", err)
		}
		got, err := chromedp.Run(ctx, chromedp.Evaluate[string](
			`document.activeElement ? (document.activeElement.dataset.job || '') + '/' + (document.activeElement.dataset.action || document.activeElement.id) : 'none'`))
		if err != nil {
			t.Fatalf("read focus: %v", err)
		}
		if got != job+"/history" {
			t.Fatalf("focus after the save = %q, want %q", got, job+"/history")
		}
	})
}
