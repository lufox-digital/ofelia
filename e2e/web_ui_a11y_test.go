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

	"github.com/chromedp/cdproto/accessibility"
	"github.com/chromedp/cdproto/cdp"
	"github.com/chromedp/cdproto/emulation"
	"github.com/chromedp/chromedp"
)

// startUIBrowser starts a daemon with the given jobs and a browser on its
// web UI, and returns the browser context.
func startUIBrowser(t *testing.T, jobs string) (context.Context, string) {
	t.Helper()
	browserPath := chromeExecutable()
	if browserPath == "" {
		t.Skip("no Chrome/Chromium executable found; skipping browser-driven UI test")
	}
	addr := reserveLoopbackAddr(t)
	configPath := writeConfig(t, "[global]\n  log-level = info\n\n"+jobs)
	daemon := startDaemon(t, configPath, "--enable-web", "--web-address="+addr)
	t.Cleanup(func() { daemon.shutdown(t, 15*time.Second) })

	allocCtx, cancelAlloc := chromedp.NewExecAllocator(context.Background(),
		append(chromedp.DefaultExecAllocatorOptions[:], chromedp.ExecPath(browserPath))...)
	t.Cleanup(cancelAlloc)
	browserCtx, cancelBrowser := chromedp.NewContext(allocCtx)
	t.Cleanup(cancelBrowser)
	ctx, cancelTimeout := context.WithTimeout(browserCtx, 90*time.Second)
	t.Cleanup(cancelTimeout)
	return ctx, "http://" + addr + "/"
}

// TestE2E_WebUI_A11yPage pins the page-level accessibility defects of
// https://github.com/lufox-digital/ofelia/issues/1007:
//
//   - the stat cards are a named group (a name on a role-less div is
//     prohibited and not announced);
//   - every job sharing the next slot is in the Next card's text, not only
//     in a tooltip on an element that cannot take focus;
//   - the focus ring of a tab is not clipped by the tab bar, which scrolls
//     horizontally at 1150px and below;
//   - the sort chevrons stay visible in forced colors;
//   - the footer links are at least 24px high (WCAG 2.5.8) on phones in
//     compact density, where they wrap onto two lines 20px apart.
func TestE2E_WebUI_A11yPage(t *testing.T) {
	t.Parallel()

	ctx, url := startUIBrowser(t, `[job-local "e2e-a11y-alpha"]
  schedule = @yearly
  command = echo alpha

[job-local "e2e-a11y-beta"]
  schedule = @yearly
  command = echo beta
`)
	read := func(what, expr string) string {
		t.Helper()
		got, err := chromedp.Run(ctx, chromedp.Evaluate[string](expr))
		if err != nil {
			t.Fatalf("%s: %v", what, err)
		}
		return got
	}

	err := chromedp.Do(ctx,
		chromedp.Navigate(url),
		chromedp.WaitVisible(chromedp.CSS(`#jobs tbody button.job-name`)),
		chromedp.Poll[chromedp.Void](`document.querySelector('#statNext .stat-job') !== null`,
			chromedp.WithPollingTimeout(15*time.Second)),
	)
	if err != nil {
		t.Fatalf("load the UI: %v", err)
	}

	if got := read("read the stats group", `(() => { const s = document.querySelector('.stats');
		return s.getAttribute('role') + '|' + s.getAttribute('aria-label'); })()`); got != "group|Job statistics" {
		t.Errorf(".stats role|aria-label = %q, want group|Job statistics", got)
	}

	// The full list reaches assistive technology as text of the card, and
	// the visible "+1" is not read as a bare number.
	// What a screen reader reads: the card's text without aria-hidden parts.
	got := read("read the Next card", `(() => { const c = document.getElementById('statNext').cloneNode(true);
		c.querySelectorAll('[aria-hidden="true"]').forEach(e => e.remove());
		return c.textContent.replace(/\s+/g, ' ').trim(); })()`)
	if !strings.Contains(got, "e2e-a11y-alpha") || !strings.Contains(got, "e2e-a11y-beta") || strings.Contains(got, "+1") {
		t.Errorf("Next card as read = %q, want both job names and no bare +1", got)
	}
	// The names keep their case in the accessibility tree: Chrome applies
	// the label's text-transform to the text it exposes, hidden text too.
	var upper []string
	err = chromedp.Do(ctx, chromedp.Func(func(ctx context.Context, tg *chromedp.Target) error {
		tree, err := cdp.Call(ctx, tg, accessibility.GetFullAXTree, accessibility.GetFullAXTreeParams{})
		if err != nil {
			return err
		}
		for _, n := range tree.Nodes {
			if n.Name != nil && strings.Contains(string(n.Name.Value), "E2E-A11Y-") {
				upper = append(upper, string(n.Name.Value))
			}
		}
		return nil
	}))
	if err != nil {
		t.Fatalf("read the accessibility tree: %v", err)
	}
	if len(upper) > 0 {
		t.Errorf("job names exposed in capitals: %v", upper)
	}

	// The ring is a 2px outline 3px off the button (styles.css); it must
	// fit inside the clip box of the tab bar. Measured at both widths where
	// the bar scrolls, in both densities.
	ring := `(() => { const tabs = document.querySelector('.tabs'); const t = tabs.getBoundingClientRect();
		const cs = getComputedStyle(tabs); const box = {top: t.top + parseFloat(cs.borderTopWidth),
			bottom: t.bottom - parseFloat(cs.borderBottomWidth), left: t.left + parseFloat(cs.borderLeftWidth)};
		const r = tabs.querySelector('button').getBoundingClientRect(); const ext = 5;
		const clipped = [r.top - ext < box.top - 0.5 ? 'top' : '', r.bottom + ext > box.bottom + 0.5 ? 'bottom' : '',
			r.left - ext < box.left - 0.5 ? 'left' : ''].filter(Boolean);
		const vscroll = tabs.scrollHeight > tabs.clientHeight;
		return clipped.join(',') + '|' + vscroll; })()`
	for _, width := range []int64{1000, 375} {
		for _, compact := range []bool{false, true} {
			err := chromedp.Do(ctx,
				chromedp.EmulateViewport(width, 800),
				chromedp.Evaluate[chromedp.Void](fmt.Sprintf(`document.body.classList.toggle('compact', %t)`, compact)),
				chromedp.Sleep(100*time.Millisecond),
			)
			if err != nil {
				t.Fatalf("set width %d: %v", width, err)
			}
			if got := read("measure the tab ring", ring); got != "|false" {
				t.Errorf("width %d compact %t: clipped ring edges|vertical scroll in the tab bar = %q, want none|false", width, compact, got)
			}
		}
	}

	// WCAG 2.5.8: each footer link at least 24px high, measured where the
	// links wrap (375px, compact).
	got = read("measure the footer links", `Array.from(document.querySelectorAll('.app-footer a'))
		.filter(a => a.getBoundingClientRect().height < 24)
		.map(a => a.textContent + ' ' + a.getBoundingClientRect().height.toFixed(1)).join(', ')`)
	if got != "" {
		t.Errorf("footer links below 24px at 375px compact: %s", got)
	}

	// Forced colors (Windows High Contrast): the chevron is a background
	// shown through a mask, and forced colors replace that background with
	// the page color unless the chevron opts out and paints CanvasText,
	// the color of the header text.
	err = chromedp.Do(ctx,
		chromedp.EmulateViewport(1280, 800),
		chromedp.Func(func(ctx context.Context, tg *chromedp.Target) error {
			_, err := cdp.Call(ctx, tg, emulation.SetEmulatedMedia, emulation.SetEmulatedMediaParams{
				Features: []*emulation.MediaFeature{{Name: "forced-colors", Value: "active"}},
			})
			return err
		}),
	)
	if err != nil {
		t.Fatalf("emulate forced colors: %v", err)
	}
	got = read("read the chevrons", `(() => { if (!matchMedia('(forced-colors: active)').matches) return 'not forced';
		const th = document.querySelector('#jobs th[data-sort]');
		const ink = getComputedStyle(th).color;
		return ['', 'sort-asc', 'sort-desc'].map(c => { th.classList.remove('sort-asc', 'sort-desc'); if (c) th.classList.add(c);
			const s = getComputedStyle(th, '::after'); return s.backgroundColor === ink ? 'ok' : c + ':' + s.backgroundColor + '!=' + ink; }).join(','); })()`)
	if got != "ok,ok,ok" {
		t.Errorf("sort chevrons in forced colors (unsorted, asc, desc) = %q, want each painted in the header's text color", got)
	}
}

// TestE2E_WebUI_OutputToggleKeepsFocus pins the last focus defect of
// https://github.com/lufox-digital/ofelia/issues/1007: the poll rebuilds the
// history dialog's table when a new run arrives, and focus on a run's
// view/hide output toggle fell to <body>. It must stay on the toggle of the
// same run, found by its run key (the subrow id shifts when runs are added).
// A job keeps its last 10 runs: at @every 2s the focused run is still kept
// when the assertion runs (@every 1s dropped it on a slow machine).
func TestE2E_WebUI_OutputToggleKeepsFocus(t *testing.T) {
	t.Parallel()

	const job = "e2e-a11y-ticker"
	ctx, url := startUIBrowser(t, `[job-local "`+job+`"]
  schedule = @every 2s
  command = echo tick
`)
	const (
		toggle  = `#history tbody button[data-action="toggle-output"]`
		focused = `(() => { const a = document.activeElement;
			return a && a.dataset && a.dataset.action === 'toggle-output' ? a.dataset.key : (a ? a.tagName : 'none'); })()`
		runs = `Array.from(document.querySelectorAll('#history tbody tr.output-row')).map(r => r.dataset.key).join(',')`
	)
	err := chromedp.Do(ctx,
		chromedp.Navigate(url),
		chromedp.WaitVisible(chromedp.CSS(`#jobs tbody button.job-name`)),
		chromedp.Click(chromedp.CSS(`#jobs tbody button.job-name`)),
		chromedp.WaitVisible(chromedp.CSS(toggle)),
		// The newest run, the last to leave the kept history (oldest first).
		chromedp.Evaluate[chromedp.Void](`Array.from(document.querySelectorAll('`+toggle+`')).at(-1).focus()`),
	)
	if err != nil {
		t.Fatalf("open the history: %v", err)
	}
	before, err := chromedp.Run(ctx, chromedp.Evaluate[string](focused))
	if err != nil || before == "BODY" {
		t.Fatalf("focus a toggle: %q, %v", before, err)
	}
	runsBefore, err := chromedp.Run(ctx, chromedp.Evaluate[string](runs))
	if err != nil {
		t.Fatalf("count runs: %v", err)
	}
	// Long enough for a poll tick that brings new runs and rebuilds the rows.
	time.Sleep(uiRefreshInterval + 2*time.Second)
	runsAfter, err := chromedp.Run(ctx, chromedp.Evaluate[string](runs))
	if err != nil {
		t.Fatalf("count runs: %v", err)
	}
	if runsAfter == runsBefore {
		t.Fatalf("the history did not change (runs %s); the test needs a rebuild", runsAfter)
	}
	after, err := chromedp.Run(ctx, chromedp.Evaluate[string](focused))
	if err != nil || after != before {
		t.Fatalf("focus after the history refresh = %q (err %v), want the toggle of run %q", after, err, before)
	}

	// The focused run drops out of the kept history: focus goes to the
	// toggle now at its position. Rebuilt and read in one evaluation, so no
	// poll tick runs in between.
	dropped, err := chromedp.Run(ctx, chromedp.Evaluate[string](`(() => {
		const key = document.activeElement.dataset.key;
		historyCache = historyCache.filter(e => String(e.date) !== key);
		renderHistory();
		const a = document.activeElement;
		return a && a.dataset && a.dataset.action === 'toggle-output' && a.dataset.key !== key ? 'toggle' : (a ? a.tagName : 'none');
	})()`))
	if err != nil || dropped != "toggle" {
		t.Fatalf("focus after the focused run left the history = %q (err %v), want another run's toggle", dropped, err)
	}
}
