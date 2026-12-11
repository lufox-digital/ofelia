// Copyright (c) 2025-2026 Lufox Digital GmbH
// SPDX-License-Identifier: MIT

package web_test

import (
	"errors"
	"net/http"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/netresearch/ofelia/core"
	webpkg "github.com/netresearch/ofelia/web"
)

// A create or update the caller's input made fail answers 400 with a
// message about that input and names the field in X-Error-Field, so the
// web form can mark the field. The schedule from the review ("every
// tuesday") used to produce only "failed to create job".
func TestJobInputErrors_NameTheFieldAndTheReason(t *testing.T) {
	t.Parallel()
	cases := map[string]struct {
		path, body, field, contains string
	}{
		"create, unparsable schedule": {
			"/api/jobs/create",
			`{"name":"web-a","type":"local","schedule":"every tuesday","command":"echo hi"}`,
			"schedule", "invalid schedule: ",
		},
		"create, name taken": {
			"/api/jobs/create",
			`{"name":"existing","type":"local","schedule":"@hourly","command":"echo hi"}`,
			"name", "a job with this name already exists",
		},
		"create, empty name": {
			"/api/jobs/create",
			`{"name":"","type":"local","schedule":"@hourly","command":"echo hi"}`,
			"name", "job name must not be empty",
		},
		"update of an existing job, unparsable schedule": {
			"/api/jobs/update",
			`{"name":"existing","type":"local","schedule":"every tuesday","command":"echo hi"}`,
			"schedule", "invalid schedule: ",
		},
		"update creating a job, unparsable schedule": {
			"/api/jobs/update",
			`{"name":"web-new","type":"local","schedule":"every tuesday","command":"echo hi"}`,
			"schedule", "invalid schedule: ",
		},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			sched := core.NewScheduler(stubDiscardLogger())
			srv := withJobBuilder(webpkg.NewServer("", sched, nil, nil))
			resp := postJSON(t, srv, "/api/jobs/create",
				`{"name":"existing","type":"local","schedule":"@daily","command":"echo hi"}`)
			require.Equal(t, http.StatusCreated, resp.Code)

			resp = postJSON(t, srv, tc.path, tc.body)
			assert.Equal(t, http.StatusBadRequest, resp.Code)
			assert.Equal(t, tc.field, resp.Header().Get("X-Error-Field"))
			assert.Contains(t, resp.Body.String(), tc.contains)
			assert.True(t, strings.HasPrefix(resp.Header().Get("Content-Type"), "text/plain"),
				"errors stay plain text (docs/API.md)")
		})
	}
}

// An unparsable schedule names the input the parser rejected, so the
// message tells the user what to fix.
func TestJobInputErrors_ScheduleMessageQuotesTheParser(t *testing.T) {
	t.Parallel()
	sched := core.NewScheduler(stubDiscardLogger())
	srv := withJobBuilder(webpkg.NewServer("", sched, nil, nil))
	resp := postJSON(t, srv, "/api/jobs/create",
		`{"name":"web-a","type":"local","schedule":"every tuesday","command":"echo hi"}`)
	require.Equal(t, http.StatusBadRequest, resp.Code)
	assert.NotEqual(t, "invalid schedule: \n", resp.Body.String(), "the parser's message must follow the prefix")
	t.Logf("message: %q", resp.Body.String())
}

// A rejected request records no refusal, so it neither touches a refusal the
// health check reports for a configured job of that name nor shows one to a
// health check that runs while the request is answered.
func TestJobInputErrors_LeaveRefusalsAlone(t *testing.T) {
	t.Parallel()
	sched := core.NewScheduler(stubDiscardLogger())
	srv := withJobBuilder(webpkg.NewServer("", sched, nil, nil))
	sched.RecordRefusal("web-a", errors.New("configured job refused"))

	resp := postJSON(t, srv, "/api/jobs/create",
		`{"name":"web-a","type":"local","schedule":"every tuesday","command":"echo hi"}`)
	require.Equal(t, http.StatusBadRequest, resp.Code)
	assert.Equal(t, map[string]string{"web-a": "configured job refused"}, sched.GetUnschedulableJobs())

	resp = postJSON(t, srv, "/api/jobs/create",
		`{"name":"web-b","type":"local","schedule":"every tuesday","command":"echo hi"}`)
	require.Equal(t, http.StatusBadRequest, resp.Code)
	assert.NotContains(t, sched.GetUnschedulableJobs(), "web-b")
}
