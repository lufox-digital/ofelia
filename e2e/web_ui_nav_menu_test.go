//go:build e2e && unix

// Copyright (c) 2025-2026 Lufox Digital GmbH
// SPDX-License-Identifier: MIT

package e2e

import (
	"context"
	"fmt"
	"testing"
	"time"

	"github.com/chromedp/cdproto/emulation"
	"github.com/chromedp/chromedp"
)

// TestE2E_WebUI_NavMenu drives the narrow-screen Menu, a popover the
// browser draws above all page content:
//
//   - a control's tooltip is drawn above the open menu, not under it;
//   - Tab past the last control closes the menu, so it does not cover the
//     control that receives focus next;
//   - Shift+Tab back past Menu closes it too, and so does a Tab from
//     outside it, but a focus move the page makes itself (the row the
//     poll restores) leaves it open;
//   - widening the window past 480px closes it, so the controls go back
//     into the bar instead of over the heading, and takes its tooltip;
//   - narrowing the window moves focus from a control it hides to Menu;
//   - the logo keeps its 12px clear space above and below in the bar.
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

	read := func(t *testing.T, what, expr string) string {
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
		if read(t, "read the menu", isOpen) == "true" {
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
		if read(t, "read the menu", isOpen) != "true" {
			t.Fatal("Enter on Menu did not open the menu")
		}
	}

	err := chromedp.Do(ctx,
		chromedp.EmulateViewport(400, 800),
		chromedp.Navigate("http://"+addr+"/"),
		chromedp.WaitVisible(chromedp.CSS(`#jobs tbody button.job-name`)),
	)
	if err != nil {
		t.Fatalf("load the UI at 400px: %v", err)
	}
	// Focus events fire as for a user in a focused window, and the pointer
	// stays outside the page: a mouseover must not do the app's work.
	if _, err = chromedp.Call(ctx, emulation.SetFocusEmulationEnabled, emulation.SetFocusEmulationEnabledParams{Enabled: true}); err != nil {
		t.Fatalf("emulate a focused window: %v", err)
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
		got := read(t, "hit-test the tooltip", `(() => { const tip = document.getElementById('custom-tooltip');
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
			if read(t, "read the focus", `String(document.getElementById('navControls').contains(document.activeElement))`) == "false" &&
				read(t, "read the focus", `document.activeElement.id`) != "navMenuBtn" {
				break
			}
			if err := chromedp.Do(ctx, chromedp.KeyEvent("\t")); err != nil {
				t.Fatalf("press Tab: %v", err)
			}
		}
		if read(t, "read the focus", `String(document.getElementById('navControls').contains(document.activeElement) || document.activeElement.id === 'navMenuBtn')`) == "true" {
			t.Fatal("focus is still in the menu or on Menu after six Tabs")
		}
		if read(t, "read the menu", isOpen) != "false" {
			t.Error("the menu stays open after focus left it, over the control that has focus")
		}
	})

	t.Run("Shift+Tab back past Menu closes the menu", func(t *testing.T) {
		openMenu(t)
		err := chromedp.Do(ctx,
			chromedp.Focus(chromedp.CSS(`#timezoneSelect`)),
			chromedp.KeyEvent("\t", chromedp.KeyModifiers(chromedp.ModifierShift)),
			chromedp.KeyEvent("\t", chromedp.KeyModifiers(chromedp.ModifierShift)),
		)
		if err != nil {
			t.Fatalf("press Shift+Tab twice: %v", err)
		}
		if got := read(t, "read the focus", `document.activeElement.id || document.activeElement.tagName`); got == "navMenuBtn" || got == "timezoneSelect" {
			t.Fatalf("focus is still at %q after two Shift+Tabs", got)
		}
		if read(t, "read the menu", isOpen) != "false" {
			t.Error("the menu stays open after focus left it backwards")
		}
	})

	t.Run("widening the window closes the menu", func(t *testing.T) {
		openMenu(t)
		// The theme button's tooltip is up when the window widens.
		err := chromedp.Do(ctx,
			chromedp.Focus(chromedp.CSS(`#timezoneSelect`)),
			chromedp.KeyEvent("\t"),
			chromedp.WaitVisible(chromedp.CSS(`#custom-tooltip.visible`)),
		)
		if err != nil {
			t.Fatalf("show the theme button's tooltip: %v", err)
		}
		if err = chromedp.Do(ctx, chromedp.EmulateViewport(700, 800), chromedp.Sleep(200*time.Millisecond)); err != nil {
			t.Fatalf("widen the window: %v", err)
		}
		if read(t, "read the menu", isOpen) != "false" {
			t.Error("the menu stays open at 700px, drawn over the heading")
		}
		got := read(t, "read the bar", `(() => { const r = document.getElementById('themeBtn').getBoundingClientRect();
			const b = document.querySelector('nav').getBoundingClientRect();
			return String(r.width > 0 && r.top >= b.top && r.bottom <= b.bottom); })()`)
		if got != "true" {
			t.Error("at 700px the theme button is not in the navigation bar")
		}
		if read(t, "read the tooltip", `String(document.getElementById('custom-tooltip').hidden)`) != "true" {
			t.Error("the menu's tooltip stays where the menu was")
		}
	})

	t.Run("a focus move the page makes leaves the menu open", func(t *testing.T) {
		if err := chromedp.Do(ctx, chromedp.EmulateViewport(400, 800), chromedp.Sleep(200*time.Millisecond)); err != nil {
			t.Fatalf("narrow the window: %v", err)
		}
		// As in Safari, where a click on Menu does not focus it: focus sits
		// in the table while the menu opens, and the poll's rebuild moves it.
		read(t, "open the menu as Safari does", `(() => { document.querySelector('#jobs tbody button.job-name').focus();
			document.getElementById('navControls').showPopover(); return ''; })()`)
		read(t, "move focus as the poll does", `(() => { const b = document.querySelector('#jobs tbody button.job-name');
			b.blur(); focusQuietly(b); return ''; })()`)
		if read(t, "read the menu", isOpen) != "true" {
			t.Error("the menu closed on a focus move the page made")
		}
		// The user's own Tab from there goes on to what the menu covers.
		if err := chromedp.Do(ctx, chromedp.KeyEvent("\t")); err != nil {
			t.Fatalf("press Tab: %v", err)
		}
		if read(t, "read the menu", isOpen) != "false" {
			t.Error("the menu stays open over the control the user tabbed to")
			read(t, "close the menu", `(document.getElementById('navControls').hidePopover(), '')`)
		}
	})

	t.Run("narrowing the window moves focus from a hidden control to Menu", func(t *testing.T) {
		err := chromedp.Do(ctx,
			chromedp.EmulateViewport(700, 800),
			chromedp.Sleep(200*time.Millisecond),
			chromedp.Focus(chromedp.CSS(`#themeBtn`)),
			chromedp.EmulateViewport(400, 800),
			chromedp.Sleep(200*time.Millisecond),
		)
		if err != nil {
			t.Fatalf("narrow the window: %v", err)
		}
		if got := read(t, "read the focus", `document.activeElement.id || document.activeElement.tagName`); got != "navMenuBtn" {
			t.Errorf("focus after narrowing = %q, want navMenuBtn", got)
		}
	})

	t.Run("the logo keeps 12px clear space above and below", func(t *testing.T) {
		// Lufox logo rule: clear space of half the logo height on every side.
		// Measured to the bar's edge and to anything in the bar under it, in
		// both densities, with the tab row wrapped (900px) and the Menu (400px).
		const measure = `(() => {
		  const logo = [...document.querySelectorAll('.brand-logo')].find(e => e.offsetParent !== null);
		  const nav = document.querySelector('.app-nav').getBoundingClientRect();
		  const l = logo.getBoundingClientRect();
		  let below = nav.bottom;
		  for (const e of document.querySelectorAll('.app-nav *')) {
		    if (e.contains(logo) || e.offsetParent === null) continue;
		    const r = e.getBoundingClientRect();
		    if (r.width && r.height && r.top >= l.bottom - 0.5 && r.left < l.right && r.right > l.left) below = Math.min(below, r.top);
		  }
		  return [l.top - nav.top, below - l.bottom].map(v => v.toFixed(1)).join(' ');
		})()`
		was := read(t, "read the density", `String(document.body.classList.contains('compact'))`)
		defer read(t, "restore the density", `(document.body.classList.toggle('compact', `+was+`), '')`)
		for _, width := range []int64{900, 400} {
			for _, compact := range []string{"false", "true"} {
				if err := chromedp.Do(ctx, chromedp.EmulateViewport(width, 800), chromedp.Sleep(200*time.Millisecond)); err != nil {
					t.Fatalf("resize to %dpx: %v", width, err)
				}
				read(t, "set the density", `(document.body.classList.toggle('compact', `+compact+`), '')`)
				var above, below float64
				got := read(t, "measure the logo", measure)
				if _, err := fmt.Sscanf(got, "%f %f", &above, &below); err != nil {
					t.Fatalf("parse %q: %v", got, err)
				}
				if above < 11.5 || below < 11.5 {
					t.Errorf("at %dpx, compact %s: %.1fpx above and %.1fpx below the logo, want at least 12px", width, compact, above, below)
				}
			}
		}
	})
}
