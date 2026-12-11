//go:build e2e && unix

// Copyright (c) 2025-2026 Lufox Digital GmbH
// SPDX-License-Identifier: MIT

package e2e

import (
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/chromedp/chromedp"
)

// TestE2E_WebUI_NextCardNames pins how the Next stat card shows jobs that
// share the next run: every name is on the card, in full and sorted, for
// sighted users and once for screen readers; there is no hover-only
// tooltip; and a long list wraps inside the card without breaking the row
// of stat cards.
func TestE2E_WebUI_NextCardNames(t *testing.T) {
	t.Parallel()

	// The long name has no hyphen for the browser to break at, like a
	// name written with underscores.
	names := []string{
		"e2e-next-alpha",
		"e2e-next-beta",
		"e2e-next-gamma",
		"e2e-next-delta",
		"e2e-next-a_really_long_job_name_that_cannot_fit_on_one_line_of_the_card",
	}
	var jobs strings.Builder
	for _, n := range names {
		fmt.Fprintf(&jobs, "[job-local %q]\n  schedule = @yearly\n  command = echo next\n\n", n)
	}
	ctx, url := startUIBrowser(t, jobs.String())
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
		chromedp.Poll[chromedp.Void](`document.querySelector('#statNext .stat-label').textContent.includes('e2e-next-')`,
			chromedp.WithPollingTimeout(15*time.Second)),
	)
	if err != nil {
		t.Fatalf("load the UI: %v", err)
	}

	if got := read("read the tooltip", `String(document.getElementById('statNext').hasAttribute('data-custom-tooltip'))`); got != "false" {
		t.Errorf("Next card has a hover tooltip: %s, want the names on the card only", got)
	}

	// What a sighted user gets: the card's text without visually hidden
	// parts. What a screen reader gets: without aria-hidden parts. Each
	// name must be in both, exactly once, and no "+N" stands in for names.
	seen := func(remove string) string {
		return `(() => { const c = document.getElementById('statNext').cloneNode(true);
			c.querySelectorAll('` + remove + `').forEach(e => e.remove());
			return c.textContent.replace(/\s+/g, ' ').trim(); })()`
	}
	for what, sel := range map[string]string{"shown": ".visually-hidden", "read": "[aria-hidden=\"true\"]"} {
		got := read("read the Next card", seen(sel))
		for _, n := range names {
			if c := strings.Count(got, n); c != 1 {
				t.Errorf("Next card as %s = %q: %q appears %d times, want 1", what, got, n, c)
			}
		}
		if strings.Contains(got, "+") {
			t.Errorf("Next card as %s = %q, want no +N in place of names", what, got)
		}
		// Sorted by name, so the list reads the same after a restart.
		if want := "Next · e2e-next-a_really_long_job_name_that_cannot_fit_on_one_line_of_the_card, e2e-next-alpha, e2e-next-beta, e2e-next-delta, e2e-next-gamma"; !strings.HasSuffix(got, want) {
			t.Errorf("Next card as %s = %q, want it to end with %q", what, got, want)
		}
	}

	// No name is cut off or split at a line break, and the cards stay one
	// grid: no horizontal overflow, no overlap, and the three cards share a
	// row where the viewport fits three columns.
	layout := `(() => { const card = document.getElementById('statNext');
		const cut = [card, ...card.querySelectorAll('*')].filter(e => e.scrollWidth > e.clientWidth + 0.5 && getComputedStyle(e).overflowX !== 'visible')
			.map(e => e.className || e.tagName);
		const stats = document.querySelector('.stats');
		const cards = Array.from(stats.children).map(e => e.getBoundingClientRect());
		const overlap = cards.some((a, i) => cards.some((b, j) => j > i && a.left < b.right - 0.5 && b.left < a.right - 0.5 && a.top < b.bottom - 0.5 && b.top < a.bottom - 0.5));
		const tops = new Set(cards.map(r => Math.round(r.top))).size;
		const split = Array.from(card.querySelectorAll('.stat-job-item')).filter(e => new Set(Array.from(e.getClientRects(), r => Math.round(r.top))).size > 1).map(e => e.textContent);
		return [cut.join(','), stats.scrollWidth > stats.clientWidth + 0.5, document.documentElement.scrollWidth > document.documentElement.clientWidth, overlap, tops, split.join(' ')].join('|'); })()`
	for _, width := range []int64{1440, 375} {
		for _, compact := range []bool{false, true} {
			err := chromedp.Do(ctx,
				chromedp.EmulateViewport(width, 900),
				chromedp.Evaluate[chromedp.Void](fmt.Sprintf(`document.body.classList.toggle('compact', %t)`, compact)),
				chromedp.Sleep(100*time.Millisecond),
			)
			if err != nil {
				t.Fatalf("set width %d: %v", width, err)
			}
			got := read("measure the stat cards", layout)
			parts := strings.Split(got, "|")
			if parts[0] != "" || parts[1] != "false" || parts[2] != "false" || parts[3] != "false" {
				t.Errorf("width %d compact %t: clipped elements|stats overflow|page overflow|overlap = %q, want none|false|false|false", width, compact, strings.Join(parts[:4], "|"))
			}
			if width == 1440 && parts[4] != "1" {
				t.Errorf("width %d compact %t: stat cards on %s rows, want 1", width, compact, parts[4])
			}
			// A line breaks between names: each name with its comma is
			// one box, however many lines a long name itself needs.
			if parts[5] != "" {
				t.Errorf("width %d compact %t: names split across lines: %q, want each name in one piece", width, compact, parts[5])
			}
		}
	}
}
