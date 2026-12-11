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

// TestE2E_WebUI_NavMenu drives the narrow-screen Menu, a popover the
// browser draws above all page content:
//
//   - a control's tooltip is drawn above the open menu, not under it;
//   - Tab past the last control closes the menu, so it does not cover the
//     control that receives focus next;
//   - widening the window past 480px closes it, so the controls go back
//     into the bar instead of over the heading.
func TestE2E_WebUI_NavMenu(t *testing.T) {
	t.Parallel()

	browserPath := chromeExecutable()
	if browserPath == "" {
		t.Skip("no Chrome/Chromium executable found; skipping browser-driven UI test")
	}

	addr := reserveLoopbackAddr(t)
	configPath := writeConfig(t, `[global]
  log-level = info

[job-local "e2e-web-nav-menu"]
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
	ctx, cancelTimeout := context.WithTimeout(browserCtx, 60*time.Second)
	t.Cleanup(cancelTimeout)

	read := func(what, expr string) string {
		t.Helper()
		got, err := chromedp.Run(ctx, chromedp.Evaluate[string](expr))
		if err != nil {
			t.Fatalf("%s: %v", what, err)
		}
		return got
	}
	const isOpen = `String(document.getElementById('navControls').matches(':popover-open'))`
	openMenu := func(t *testing.T) {
		t.Helper()
		if read("read the menu", isOpen) == "true" {
			return
		}
		err := chromedp.Do(ctx,
			chromedp.Focus(chromedp.CSS(`#navMenuBtn`)),
			chromedp.KeyEvent("\r"),
			chromedp.WaitVisible(chromedp.CSS(`#themeBtn`)),
		)
		if err != nil {
			t.Fatalf("open the menu: %v", err)
		}
		if read("read the menu", isOpen) != "true" {
			t.Fatal("Enter on Menu did not open the menu")
		}
	}

	err := chromedp.Do(ctx,
		chromedp.EmulateViewport(400, 800),
		chromedp.Navigate("http://"+addr+"/"),
		chromedp.WaitVisible(chromedp.CSS(`#jobs tbody button.job-name`)),
		// Focus in the page, so focus events fire as for a user.
		chromedp.Click(chromedp.CSS(`#jobSearch`)),
	)
	if err != nil {
		t.Fatalf("load the UI at 400px: %v", err)
	}

	t.Run("tooltip is drawn above the open menu", func(t *testing.T) {
		openMenu(t)
		// Tab from the time zone select to the theme button: a keyboard focus
		// that shows the button's tooltip.
		err := chromedp.Do(ctx,
			chromedp.Focus(chromedp.CSS(`#timezoneSelect`)),
			chromedp.KeyEvent("\t"),
			chromedp.WaitVisible(chromedp.CSS(`#custom-tooltip.visible`)),
		)
		if err != nil {
			t.Fatalf("show the theme button's tooltip: %v", err)
		}
		// The bubble ignores the pointer; it takes part in the hit test only
		// for this measurement.
		got := read("hit-test the tooltip", `(() => { const tip = document.getElementById('custom-tooltip');
			const r = tip.getBoundingClientRect();
			tip.style.pointerEvents = 'auto';
			const at = document.elementFromPoint(r.x + r.width / 2, r.y + r.height / 2);
			tip.style.pointerEvents = '';
			return String(tip.contains(at)) + '|' + (at?.id || at?.tagName); })()`)
		if got[:4] != "true" {
			t.Errorf("the element on top of the tooltip's center is %q, want the tooltip", got)
		}
	})

	t.Run("Tab past the last control closes the menu", func(t *testing.T) {
		openMenu(t)
		for range 6 {
			if read("read the focus", `String(document.getElementById('navControls').contains(document.activeElement))`) == "false" &&
				read("read the focus", `document.activeElement.id`) != "navMenuBtn" {
				break
			}
			if err := chromedp.Do(ctx, chromedp.KeyEvent("\t")); err != nil {
				t.Fatalf("press Tab: %v", err)
			}
		}
		if got := read("read the focus", `document.activeElement.id || document.activeElement.tagName`); got == "navMenuBtn" {
			t.Fatalf("focus is still on the Menu button after six Tabs")
		}
		if read("read the menu", isOpen) != "false" {
			t.Error("the menu stays open after focus left it, over the control that has focus")
		}
	})

	t.Run("widening the window closes the menu", func(t *testing.T) {
		openMenu(t)
		if err := chromedp.Do(ctx, chromedp.EmulateViewport(700, 800), chromedp.Sleep(200*time.Millisecond)); err != nil {
			t.Fatalf("widen the window: %v", err)
		}
		if read("read the menu", isOpen) != "false" {
			t.Error("the menu stays open at 700px, drawn over the heading")
		}
		got := read("read the bar", `(() => { const r = document.getElementById('themeBtn').getBoundingClientRect();
			const b = document.querySelector('nav').getBoundingClientRect();
			return String(r.width > 0 && r.top >= b.top && r.bottom <= b.bottom); })()`)
		if got != "true" {
			t.Error("at 700px the theme button is not in the navigation bar")
		}
	})
}
