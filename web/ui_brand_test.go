// Copyright (c) 2025-2026 Lufox Digital GmbH
// SPDX-License-Identifier: MIT

package web

import (
	"io/fs"
	"net/http"
	"net/http/httptest"
	"path"
	"regexp"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/netresearch/ofelia/static"
)

// emojiPattern matches emoji and pictographic symbols (misc symbols,
// dingbats, the supplemental pictograph planes and the emoji variation
// selector). Box-drawing characters and arrows in code comments are not
// in it.
var emojiPattern = regexp.MustCompile(`[\x{231A}-\x{23FF}\x{2600}-\x{27BF}\x{2B00}-\x{2BFF}\x{1F000}-\x{1FAFF}\x{FE0F}]`)

// TestUIPage_BrandMarkup pins the Lufox brand rules that live in the
// rendered page: the legal links in the footer, time-zone options that
// say what they are without emoji, the favicon, the logo kept on narrow
// screens and the controls that collapse behind the Menu button.
func TestUIPage_BrandMarkup(t *testing.T) {
	t.Setenv("OFELIA_UI_DEV_DIR", "")

	h, err := uiHandler()
	require.NoError(t, err)
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/", nil))
	require.Equal(t, http.StatusOK, rec.Code)
	body := rec.Body.String()

	for marker, why := range map[string]string{
		`<a href="https://www.lufox.de/impressum/" lang="de"`:                                             "the footer links the Impressum (Lufox rule 5)",
		`<a href="https://www.lufox.de/datenschutz/" lang="de"`:                                           "the footer links the privacy policy (Lufox rule 5)",
		`<option value="local">Browser time</option>`:                                                     "the option says it is a time zone without an emoji",
		`<option value="server">Server time</option>`:                                                     "the option says it is a time zone without an emoji",
		`<link rel="icon" href="favicon.svg" type="image/svg+xml">`:                                       "the Lufox head is the favicon",
		`<link rel="apple-touch-icon" href="apple-touch-icon.png">`:                                       "iOS gets an opaque icon",
		`<span class="brand-by">by</span>`:                                                                "narrow screens drop the word, not the logo",
		`<button id="navMenuBtn" class="nav-btn nav-menu-btn" type="button" popovertarget="navControls">`: "narrow screens open the controls from a menu",
		`<div class="nav-controls" id="navControls" popover>`:                                             "the controls are the menu's popover",
	} {
		require.Contains(t, body, marker, why)
	}
	require.Empty(t, emojiPattern.FindAllString(body, -1), "the page shows no emoji (Lufox voice rule)")
}

// TestUI_BrandSources guards the UI sources (app.js, styles.css and the
// templates; Pico is vendored and left out): no emoji, no stroke icons,
// no drop shadows, Plex Mono for code.
func TestUI_BrandSources(t *testing.T) {
	t.Parallel()

	sub, err := fs.Sub(static.UI, "ui")
	require.NoError(t, err)
	var checked int
	require.NoError(t, fs.WalkDir(sub, ".", func(p string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() || p == "pico.min.css" {
			return err
		}
		switch path.Ext(p) {
		case ".js", ".css", ".html":
		default:
			return nil
		}
		b, err := fs.ReadFile(sub, p)
		if err != nil {
			return err
		}
		checked++
		src := string(b)
		require.Empty(t, emojiPattern.FindAllString(src, -1), "%s: no emoji (Lufox voice rule)", p)
		require.NotContains(t, src, `stroke="currentColor"`, "%s: icons are filled Material Symbols, not stroke SVGs", p)
		return nil
	}))
	require.GreaterOrEqual(t, checked, 7, "app.js, styles.css and the templates were all read")

	cssRaw, err := static.UI.ReadFile("ui/styles.css")
	require.NoError(t, err)
	// A CRLF checkout must not fail the needles that span a line break.
	css := strings.ReplaceAll(string(cssRaw), "\r\n", "\n")
	for needle, why := range map[string]string{
		"--pico-box-shadow: none;":                                                                         "no drop shadows on Pico's cards, dialogs and dropdowns",
		"--pico-card-box-shadow: none;":                                                                    "no drop shadows on dialogs",
		`--lx-font-mono: "IBM Plex Mono", ui-monospace, monospace;`:                                        "code is set in the brand's mono face",
		"--pico-font-family-monospace: var(--lx-font-mono);":                                               "Pico's code, kbd, pre and samp follow it",
		".mono { font-family: var(--lx-font-mono); }":                                                      "schedules, commands and config keys follow it",
		"td.mono { font-size: .8125em; }":                                                                  "table code text keeps its size under the named family",
		"letter-spacing: .02em;\n  white-space: nowrap; }":                                                 "nav button labels never break mid-word",
		".stat-card.alert .stat-value::after { forced-color-adjust: none; background-color: ButtonText; }": "the failing icon stays visible in forced colors",
		"dialog > article { border: var(--border-thin); }":                                                 "dialogs keep an edge without a shadow",
		"#navControls:not(:popover-open) { display: none; }":                                               "the closed menu stays hidden on narrow screens",
	} {
		require.Contains(t, css, needle, why)
	}
	require.NotContains(t, css, "--pico-font-family-emoji", "no emoji fallback in the text stack")
}

// TestUI_BrandAssetsServed fetches the brand files through the UI handler:
// a file can exist in the tree and still be missing from the embed.
func TestUI_BrandAssetsServed(t *testing.T) {
	t.Setenv("OFELIA_UI_DEV_DIR", "")

	h, err := uiHandler()
	require.NoError(t, err)
	for p, wantType := range map[string]string{
		"/favicon.svg":          "image/svg+xml",
		"/favicon-32.png":       "image/png",
		"/apple-touch-icon.png": "image/png",
		"/fonts/ibm-plex-mono-latin-400-normal.woff2":     "font/woff2",
		"/fonts/ibm-plex-mono-latin-ext-400-normal.woff2": "font/woff2",
		"/fonts/OFL-IBM-Plex-Mono.txt":                    "text/plain",
		"/LICENSE-Material-Symbols.txt":                   "text/plain",
	} {
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, p, nil))
		require.Equal(t, http.StatusOK, rec.Code, p)
		require.True(t, strings.HasPrefix(rec.Header().Get("Content-Type"), wantType), "%s: %s", p, rec.Header().Get("Content-Type"))
		require.NotZero(t, rec.Body.Len(), p)
	}
}
