// Copyright (c) 2025-2026 Lufox Digital GmbH
// SPDX-License-Identifier: MIT

package web

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/netresearch/ofelia/static"
)

// TestUIPage_FeedbackMarkup pins the server-rendered parts of the UI's
// feedback: the connection banner's live region, the field error slots of
// the job form and the delete confirmation dialog.
func TestUIPage_FeedbackMarkup(t *testing.T) {
	t.Setenv("OFELIA_UI_DEV_DIR", "")

	h, err := uiHandler()
	require.NoError(t, err)
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/", nil))
	require.Equal(t, http.StatusOK, rec.Code)
	body := rec.Body.String()

	for marker, why := range map[string]string{
		`<output class="conn-region" aria-live="polite"><span id="connBanner" class="conn-banner" hidden></span></output>`: "a failed refresh is shown and announced; the live region exists at load",
		`<p class="field-error" id="jobNameError" hidden></p>`:                                                             "a refused name is shown at the field",
		`<p class="field-error" id="jobScheduleError" hidden></p>`:                                                         "a refused schedule is shown at the field",
		`<input id="jobName" required maxlength="256"`:                                                                     "a name the server refuses for its length cannot be typed, and cannot fill the screen in a toast",
		`aria-describedby="jobNameHint"`:                                                                                   "the name hint is read with the field",
		`aria-describedby="jobScheduleHint"`:                                                                               "the schedule hint is read with the field",
		`<dialog id="confirmDialog" aria-labelledby="confirmTitle" aria-describedby="confirmText">`:                        "the delete confirmation needs a name and a description",
		`<p id="removedEmpty" class="empty" hidden>`:                                                                       "no \"No removed jobs\" before the first dashboard response has said so",
		`<div id="removedTableWrap" class="overflow-auto" hidden>`:                                                         "the empty Removed tab shows no table header",
	} {
		require.Contains(t, body, marker, why)
	}
	require.NotContains(t, body, "Use lowercase with hyphens",
		"the hint stated a rule the server never enforced")
	for _, f := range []string{"jobName", "jobSchedule"} {
		require.Less(t, strings.Index(body, `id="`+f+`Error"`), strings.Index(body, `id="`+f+`Hint"`),
			"the field error of %s sits between the input and its hint", f)
	}
}

// TestUI_FeedbackInvariants is a text-level guard on app.js in the style of
// TestUI_AccessibilityInvariants; the browser behavior is covered by
// e2e/web_ui_feedback_test.go.
func TestUI_FeedbackInvariants(t *testing.T) {
	t.Parallel()

	appJS, err := static.UI.ReadFile("ui/app.js")
	require.NoError(t, err)
	ui := string(appJS)

	for needle, why := range map[string]string{
		"resp.headers.get('X-Error-Field')":                 "a 400 naming a field is shown at that field, not only in a toast",
		"connection.failed(":                                "a failed refresh feeds the connection banner",
		"adoptedSeq = seq; connection.ok(); return;":        "an identical payload is a success too and clears the banner",
		"await confirmDialog(confirmMsg(name))":             "delete asks in the page's own dialog, not window.confirm",
		"document.getElementById('confirmCancel').focus();": "Cancel has focus, so Enter alone never deletes",
		"tr.classList.add('just-saved')":                    "the created or updated row is marked",
		"const done = editing ? 'updated' : 'created';":     "a save is worded by the request it confirms",
		"`Job \"${name}\" ${done}.`":                        "a successful save is confirmed",
		"durationPaths.has(k)":                              "durations are shown as Go durations, not nanoseconds",
		"job.className = 'stat-job';":                       "the next job's name keeps its case under the upper-case label",
	} {
		require.Contains(t, ui, needle, why)
	}
	require.NotContains(t, ui, "globalThis.confirm(", "window.confirm is unstyled and its OK button has focus")
}
