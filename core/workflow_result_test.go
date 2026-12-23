// Copyright (c) 2026 Lufox Digital GmbH
// SPDX-License-Identifier: MIT

package core

import (
	"context"
	"errors"
	"log/slog"
	"maps"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// workflowRecorder keeps the results of the last workflow and counts the
// dispatches that the go-cron hook reports as panicked.
type workflowRecorder struct {
	mockMetricsRecorder
	resultMu sync.Mutex
	status   string
	results  map[string]string
	panicked int
}

func (r *workflowRecorder) RecordJobComplete(_ string, _ float64, panicked bool) {
	r.resultMu.Lock()
	defer r.resultMu.Unlock()
	if panicked {
		r.panicked++
	}
}

func (r *workflowRecorder) RecordWorkflowComplete(_, status string) {
	r.resultMu.Lock()
	defer r.resultMu.Unlock()
	r.status, r.results = status, map[string]string{}
}

func (r *workflowRecorder) RecordWorkflowJobResult(name, result string) {
	r.resultMu.Lock()
	defer r.resultMu.Unlock()
	r.results[name] = result
}

func (r *workflowRecorder) snapshot() (string, map[string]string, int) {
	r.resultMu.Lock()
	defer r.resultMu.Unlock()
	return r.status, maps.Clone(r.results), r.panicked
}

type workflowFixture struct {
	*Scheduler
	recorder                    *workflowRecorder
	parent                      *attemptJob
	onSuccess, onFailure, after *attemptJob
}

// newWorkflow starts a scheduler with a parent that names one job in
// on-success and one in on-failure, and a job that depends on the parent.
func newWorkflow(t *testing.T, retries int, run func(ctx *Context, attempt int) error) *workflowFixture {
	t.Helper()
	ok := func(*Context, int) error { return nil }
	f := &workflowFixture{
		recorder: &workflowRecorder{}, parent: newAttemptJob(retries, run),
		onSuccess: newAttemptJob(0, ok), onFailure: newAttemptJob(0, ok), after: newAttemptJob(0, ok),
	}
	f.parent.Name, f.onSuccess.Name, f.onFailure.Name, f.after.Name = "parent", "on-success", "on-failure", "after"
	f.parent.OnSuccess, f.parent.OnFailure = []string{"on-success"}, []string{"on-failure"}
	f.after.Dependencies = []string{"parent"}
	f.Scheduler = NewSchedulerWithOptions(slog.New(slog.DiscardHandler), f.recorder, 0)
	for _, j := range []*attemptJob{f.parent, f.onSuccess, f.onFailure, f.after} {
		require.NoError(t, f.AddJob(j))
	}
	require.NoError(t, BuildWorkflowDependencies(f.cron, f.Jobs, f.Logger))
	require.NoError(t, f.Start())
	t.Cleanup(func() { _ = f.StopWithTimeout(5 * time.Second) })
	return f
}

// wait returns the status and the job results of the finished workflow.
func (f *workflowFixture) wait(t *testing.T) (string, map[string]string) {
	t.Helper()
	require.Eventually(t, func() bool { _, r, _ := f.recorder.snapshot(); return len(r) == 4 }, 5*time.Second, time.Millisecond)
	status, results, _ := f.recorder.snapshot()
	return status, results
}

func TestWorkflow_ResultOfTheRunDecides(t *testing.T) {
	t.Parallel()
	failed := errors.New("failed")
	success := map[string]string{"parent": "Success", "on-success": "Success", "on-failure": "Skipped", "after": "Success"}
	failure := map[string]string{"parent": "Failure", "on-success": "Skipped", "on-failure": "Success", "after": "Skipped"}
	skipped := map[string]string{"parent": "Skipped", "on-success": "Skipped", "on-failure": "Skipped", "after": "Skipped"}
	tests := []struct {
		name    string
		retries int
		run     func(ctx *Context, attempt int) error
		status  string
		want    map[string]string
	}{
		{"success", 0, func(*Context, int) error { return nil }, "mixed", success},
		{"failure", 0, func(*Context, int) error { return failed }, "failure", failure},
		{"panic", 0, func(*Context, int) error { panic("job") }, "failure", failure},
		{"skipped", 0, func(*Context, int) error { return ErrSkippedExecution }, "skipped", skipped},
		{"max-runtime", 0, func(*Context, int) error { return ErrMaxTimeRunning }, "failure", failure},
		{"success after a retry", 2, func(_ *Context, attempt int) error {
			if attempt < 3 {
				return failed
			}
			return nil
		}, "mixed", success},
		{"retries exhausted", 2, func(*Context, int) error { return failed }, "failure", failure},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			f := newWorkflow(t, tt.retries, tt.run)
			require.NoError(t, f.RunJob(context.Background(), "parent"))
			status, results := f.wait(t)
			assert.Equal(t, tt.want, results)
			assert.Equal(t, tt.status, status)
			for _, j := range []*attemptJob{f.onSuccess, f.onFailure, f.after} {
				assert.Equal(t, tt.want[j.Name] == "Success", j.attempts.Load() == 1, j.Name)
			}
			_, _, panicked := f.recorder.snapshot()
			assert.Zero(t, panicked, "a failed job is no panic for the dispatch metrics")
		})
	}
}

// A run that the global job limit drops did not happen, so nothing follows it.
func TestWorkflow_RunDroppedByTheJobLimit(t *testing.T) {
	t.Parallel()
	f := newWorkflow(t, 0, func(*Context, int) error { return nil })
	slots := f.concurrencySem.getChan()
	for range cap(slots) {
		slots <- struct{}{}
	}
	require.NoError(t, f.cron.TriggerEntryByName("parent"))
	_, results := f.wait(t)
	for range cap(slots) {
		<-slots
	}
	assert.Equal(t, map[string]string{"parent": "Skipped", "on-success": "Skipped", "on-failure": "Skipped", "after": "Skipped"}, results)
	assert.Zero(t, f.onSuccess.attempts.Load())
}

// A disabled job is not started by the end of another one.
func TestWorkflow_DisabledDependentJob(t *testing.T) {
	t.Parallel()
	f := newWorkflow(t, 0, func(*Context, int) error { return errors.New("failed") })
	require.NoError(t, f.DisableJob("on-failure"))
	require.NoError(t, f.RunJob(context.Background(), "parent"))
	_, results := f.wait(t)
	assert.Equal(t, "Skipped", results["on-failure"])
	assert.Zero(t, f.onFailure.attempts.Load())
}

// The end of the daemon or the removal of the job cancels the run. Neither
// starts the on-failure job. UpdateJob keeps the job in its workflow, and the
// canceled run is recorded as failed, so the on-failure job starts. A reload
// removes and adds a changed job instead.
func TestWorkflow_CanceledRun(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name      string
		cancel    func(t *testing.T, f *workflowFixture)
		onFailure int32
	}{
		{"daemon stop", func(t *testing.T, f *workflowFixture) {
			t.Helper()
			require.NoError(t, f.StopWithTimeout(5*time.Second))
		}, 0},
		{"removal", func(t *testing.T, f *workflowFixture) { t.Helper(); require.NoError(t, f.RemoveJob(f.parent)) }, 0},
		{"replacement", func(t *testing.T, f *workflowFixture) {
			t.Helper()
			next := newAttemptJob(0, func(*Context, int) error { return nil })
			next.Name, next.OnSuccess, next.OnFailure = "parent", f.parent.OnSuccess, f.parent.OnFailure
			require.NoError(t, f.UpdateJob("parent", TriggeredSchedule, next))
		}, 1},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			started := make(chan struct{})
			f := newWorkflow(t, 3, func(ctx *Context, _ int) error {
				close(started)
				<-ctx.RunContext().Done()
				return ctx.RunContext().Err()
			})
			require.NoError(t, f.RunJob(context.Background(), "parent"))
			<-started
			tt.cancel(t, f)
			f.wait(t)
			assert.Equal(t, tt.onFailure, f.onFailure.attempts.Load())
			assert.Zero(t, f.onSuccess.attempts.Load())
			assert.Zero(t, f.after.attempts.Load())
		})
	}
}
