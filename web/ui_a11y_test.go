// Copyright (c) 2025-2026 Lufox Digital GmbH
// SPDX-License-Identifier: MIT

package web

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/netresearch/ofelia/static"
)

// TestUIPage_AccessibilityMarkup pins the accessibility structure of the
// server-rendered page: landmarks and headings, the live regions toasts are
// announced through, the dialog name and the tablist's roving tabindex.
// Each marker names the WCAG problem that returns when it is dropped.
func TestUIPage_AccessibilityMarkup(t *testing.T) {
	t.Setenv("OFELIA_UI_DEV_DIR", "")

	h, err := uiHandler()
	require.NoError(t, err)
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/", nil))
	require.Equal(t, http.StatusOK, rec.Code)
	body := rec.Body.String()

	for marker, why := range map[string]string{
		`<h1>Ofelia</h1>`:                                                                                     "the page needs one h1 (heading navigation found only the form's h2)",
		`<h2 class="visually-hidden">Jobs</h2>`:                                                               "every tab panel has a heading",
		`<h2 class="visually-hidden">Removed jobs</h2>`:                                                       "every tab panel has a heading",
		`<h2 class="visually-hidden">Configuration</h2>`:                                                      "every tab panel has a heading",
		`<dialog id="historyModal" aria-labelledby="historyTitle">`:                                           "the history dialog needs an accessible name",
		`<h2 id="historyTitle">`:                                                                              "aria-labelledby must point at the dialog heading",
		`<output id="liveStatus" class="visually-hidden" aria-live="polite"`:                                  "toasts are announced through a live region present at load (WCAG 4.1.3)",
		`id="liveAlert" class="visually-hidden" role="alert"`:                                                 "error toasts are announced assertively",
		`<th scope="col"><span class="visually-hidden">Status</span></th>`:                                    "the status column header must not be empty",
		`aria-controls="tab-form" tabindex="-1"`:                                                              "inactive tabs leave the Tab order (roving tabindex)",
		`aria-controls="tab-config" tabindex="-1"`:                                                            "inactive tabs leave the Tab order (roving tabindex)",
		`<div id="tab-removed" class="tab-panel" role="tabpanel" aria-labelledby="btn-removed" tabindex="0">`: "a panel without focusable content takes focus itself, or Tab skips it",
		`<div id="tab-config" class="tab-panel" role="tabpanel" aria-labelledby="btn-config" tabindex="0">`:   "a panel without focusable content takes focus itself, or Tab skips it",
	} {
		require.Contains(t, body, marker, why)
	}
	require.NotContains(t, body, `aria-label="Toggle theme"`,
		"a fixed aria-label hides the visible word from the accessible name (WCAG 2.5.3); app.js sets \"Theme: <word>\"")
	require.NotContains(t, body, `<strong>Ofelia</strong>`, "the product name is the page's h1")
}

// TestUI_AccessibilityInvariants is a text-level guard on the embedded
// app.js and styles.css, in the style of ui_refresh_ordering_test.go: the
// repository has no JavaScript test harness, and the browser behavior is
// covered by the e2e suite. Each assertion names what silently regresses if
// a rewrite drops it.
func TestUI_AccessibilityInvariants(t *testing.T) {
	t.Parallel()

	appJS, err := static.UI.ReadFile("ui/app.js")
	require.NoError(t, err)
	ui := string(appJS)
	css, err := static.UI.ReadFile("ui/styles.css")
	require.NoError(t, err)
	styles := string(css)

	for snippet, why := range map[string]string{
		`aria-hidden="true" data-custom-tooltip=`:        "status dots are pictures; their word follows as hidden text (WCAG 1.1.1, 1.4.1)",
		`<span class="visually-hidden">${eTip}</span>`:   "the status word must reach assistive technology",
		`role="img" aria-label=`:                         "the run bars are one image named with their counts",
		`aria-expanded=`:                                 "the output toggle exposes its state",
		`captureJobsFocus(tbody)`:                        "focus in the jobs table must survive the poll's row rebuild (WCAG 2.4.3)",
		`restoreJobsFocus(tbody, focus)`:                 "focus in the jobs table must survive the poll's row rebuild (WCAG 2.4.3)",
		`focusJobName(closedJob, false)`:                 "closing the history dialog returns focus to the job, not <body>",
		`loginForm.password.select()`:                    "a failed sign-in puts focus back on the password",
		`document.getElementById('jobSchedule').focus()`: "editing a job moves focus into the form",
		`ArrowRight`: "the tablist answers arrow keys",
		`announce(kind === 'error' ? liveAlert : liveStatus, message)`: "every toast is announced",
		`el.hidden = true`: "the idle tooltip element leaves the accessibility tree",
	} {
		require.Contains(t, ui, snippet, why)
	}
	require.NotContains(t, ui, `'Disable', ICONS`, "the action is called Pause, like its state")

	for snippet, why := range map[string]string{
		`:where(a, button, input, select, textarea, summary, [tabindex]):focus-visible {`: "one visible focus ring for every control (WCAG 2.4.7)",
		`outline: 2px solid var(--lx-focus-ring); outline-offset: 3px;`:                   "the ring is the brand outline",
		`.disabled-text { color: inherit; }`:                                              "paused text keeps full contrast (no opacity)",
		`.job-name { padding: 0; color: var(--page-ink);`:                                 "job names are ink, not brand blue on stripes (4.14:1)",
	} {
		require.Contains(t, styles, snippet, why)
	}
	require.NotContains(t, styles, "opacity: .55", "the green run bars need full color (WCAG 1.4.11)")
	require.NotContains(t, styles, ".disabled-text { opacity", "paused text must not be faded")
}
