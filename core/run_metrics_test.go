// Copyright (c) 2026 Lufox Digital GmbH
// SPDX-License-Identifier: MIT

package core

import (
	"context"
	"errors"
	"log/slog"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// runRecorder records what the scheduler reports about runs.
type runRecorder struct {
	mockMetricsRecorder
	mu      sync.Mutex
	running int
	events  []string
	seconds float64
}

func (r *runRecorder) add(event string, running int) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.running += running
	r.events = append(r.events, event)
}

var _ JobRunRecorder = (*runRecorder)(nil)

func (r *runRecorder) RecordRetryDelay(float64) {}

func (r *runRecorder) RecordRunStart()   { r.add("start", 1) }
func (r *runRecorder) RecordRunSkipped() { r.add("skipped", -1) }
func (r *runRecorder) RecordRunEnd(seconds float64, failed, panicked bool) {
	event := "ok"
	switch {
	case failed && panicked:
		event = "panicked"
	case failed:
		event = "failed"
	}
	r.add(event, -1)
	r.mu.Lock()
	r.seconds += seconds
	r.mu.Unlock()
}

func (r *runRecorder) snapshot() (int, []string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.running, append([]string(nil), r.events...)
}

type funcJob struct {
	BareJob
	run func() error
}

func (j *funcJob) Run(*Context) error { return j.run() }

type skipMiddleware struct{}

func (skipMiddleware) ContinueOnStop() bool   { return false }
func (skipMiddleware) Run(ctx *Context) error { return ErrSkippedExecution }

// panicAfterMiddleware panics once the job itself has ended.
type panicAfterMiddleware struct{}

func (panicAfterMiddleware) ContinueOnStop() bool { return false }
func (panicAfterMiddleware) Run(ctx *Context) error {
	_ = ctx.Next()
	panic("middleware")
}

func TestScheduler_RecordsRunOutcome(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name       string
		run        func() error
		middleware Middleware
		want       string
	}{
		{"success", func() error { time.Sleep(5 * time.Millisecond); return nil }, nil, "ok"},
		{"failure", func() error { return errors.New("failed") }, nil, "failed"},
		{"panic", func() error { panic("job") }, nil, "panicked"},
		{"panic in a middleware after the job", func() error { return nil }, panicAfterMiddleware{}, "panicked"},
		{"skipped by a middleware", func() error { return nil }, skipMiddleware{}, "skipped"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			recorder := &runRecorder{}
			s := NewSchedulerWithOptions(slog.New(slog.DiscardHandler), recorder, 0)
			job := &funcJob{run: tt.run}
			job.Name, job.Schedule = "job", TriggeredSchedule
			if tt.middleware != nil {
				job.Use(tt.middleware)
			}
			require.NoError(t, s.AddJob(job))
			require.NoError(t, s.Start())
			require.NoError(t, s.RunJob(context.Background(), "job"))
			require.Eventually(t, func() bool { return recorder.jobCompleted.Load() == 1 }, 5*time.Second, time.Millisecond)
			s.StopAndWait()

			running, events := recorder.snapshot()
			assert.Equal(t, []string{"start", tt.want}, events)
			assert.Zero(t, running)
			if tt.want == "ok" {
				assert.GreaterOrEqual(t, recorder.seconds, 0.005)
			}
		})
	}
}

// A dispatch that the global job limit drops is no run, and go-cron reports it
// as started and completed all the same.
func TestScheduler_LimitSkipIsNoRun(t *testing.T) {
	t.Parallel()

	recorder := &runRecorder{}
	s := NewSchedulerWithOptions(slog.New(slog.DiscardHandler), recorder, 0)
	s.SetMaxConcurrentJobs(1)
	holder := newLimitHolderJob("holder")
	other := &funcJob{run: func() error { return nil }}
	other.Name, other.Schedule = "other", TriggeredSchedule
	require.NoError(t, s.AddJob(holder))
	require.NoError(t, s.AddJob(other))
	require.NoError(t, s.Start())
	require.NoError(t, s.RunJob(context.Background(), "holder"))
	<-holder.started
	require.NoError(t, s.cron.TriggerEntryByName("other"))
	require.Eventually(t, func() bool { return recorder.jobCompleted.Load() == 1 }, 5*time.Second, 5*time.Millisecond)

	running, events := recorder.snapshot()
	assert.Equal(t, 1, running)
	assert.Equal(t, []string{"start"}, events)

	close(holder.release)
	s.StopAndWait()
	running, events = recorder.snapshot()
	assert.Zero(t, running)
	assert.Equal(t, []string{"start", "ok"}, events)
}
