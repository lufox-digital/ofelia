// Copyright (c) 2026 Lufox Digital GmbH
// SPDX-License-Identifier: MIT

package core

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/netresearch/ofelia/core/domain"
	"github.com/netresearch/ofelia/test"
)

// attemptJob calls run with the number of the attempt, from 1.
type attemptJob struct {
	BareJob
	attempts atomic.Int32
	run      func(ctx *Context, attempt int) error
}

func (j *attemptJob) Run(ctx *Context) error { return j.run(ctx, int(j.attempts.Add(1))) }

func newAttemptJob(retries int, run func(ctx *Context, attempt int) error) *attemptJob {
	j := &attemptJob{run: run}
	j.Name, j.Schedule = "job", TriggeredSchedule
	j.MaxRetries, j.RetryDelayMs = retries, 1
	return j
}

// retryRecorder records runs and retries.
type retryRecorder struct {
	runRecorder
	retryMu sync.Mutex
	retries []string
	delays  []float64
}

func (r *retryRecorder) RecordJobRetry(_ string, retry int, success bool) {
	r.retryMu.Lock()
	defer r.retryMu.Unlock()
	r.retries = append(r.retries, fmt.Sprint(retry, success))
}

func (r *retryRecorder) RecordRetryDelay(seconds float64) {
	r.retryMu.Lock()
	defer r.retryMu.Unlock()
	r.delays = append(r.delays, seconds)
}

// reportMiddleware sees a run as mail, webhook and save do: once, after Next.
type reportMiddleware struct {
	mu      sync.Mutex
	reports []string
}

func (m *reportMiddleware) ContinueOnStop() bool { return true }

func (m *reportMiddleware) Run(ctx *Context) error {
	err := ctx.Next()
	ctx.Stop(err)
	m.mu.Lock()
	defer m.mu.Unlock()
	m.reports = append(m.reports, fmt.Sprintf("failed=%t out=%q err=%v",
		ctx.Execution.Failed, ctx.Execution.GetStdout(), ctx.Execution.Error))
	return err
}

func (m *reportMiddleware) seen() []string {
	m.mu.Lock()
	defer m.mu.Unlock()
	return append([]string(nil), m.reports...)
}

// runOnce triggers j on a new scheduler and returns once the run has ended.
func runOnce(t *testing.T, j *attemptJob, recorder MetricsRecorder) *Scheduler {
	t.Helper()
	s := NewSchedulerWithOptions(slog.New(slog.DiscardHandler), recorder, 0)
	require.NoError(t, s.AddJob(j))
	require.NoError(t, s.Start())
	t.Cleanup(func() { _ = s.StopWithTimeout(5 * time.Second) })
	require.NoError(t, s.RunJob(context.Background(), j.Name))
	require.Eventually(t, func() bool { return j.GetLastRun() != nil }, 5*time.Second, time.Millisecond)
	return s
}

func writeAttempt(ctx *Context, attempt int) {
	fmt.Fprintf(ctx.Execution.OutputStream, "out%d", attempt)
}

func TestScheduler_RetriesFailedJob(t *testing.T) {
	t.Parallel()
	recorder, report := &retryRecorder{}, &reportMiddleware{}
	ids := map[string]bool{}
	j := newAttemptJob(3, func(ctx *Context, attempt int) error {
		ids[ctx.Execution.ID] = true
		writeAttempt(ctx, attempt)
		if attempt < 3 {
			return fmt.Errorf("attempt %d", attempt)
		}
		return nil
	})
	j.RetryDelayMs = 20
	j.Use(report)
	runOnce(t, j, recorder)

	assert.EqualValues(t, 3, j.attempts.Load())
	assert.Len(t, ids, 1, "one execution covers the run and its retries")
	assert.Equal(t, []string{`failed=false out="out3" err=<nil>`}, report.seen(), "one report, of the final result")
	require.Len(t, j.GetHistory(), 1)
	assert.Equal(t, "out3", j.GetLastRun().GetStdout())

	require.Eventually(t, func() bool { running, e := recorder.snapshot(); return running == 0 && len(e) == 2 },
		5*time.Second, time.Millisecond)
	_, events := recorder.snapshot()
	assert.Equal(t, []string{"start", "ok"}, events)
	recorder.retryMu.Lock()
	defer recorder.retryMu.Unlock()
	assert.Equal(t, []string{"1 false", "2 true"}, recorder.retries)
	require.Len(t, recorder.delays, 2)
	for _, d := range recorder.delays {
		assert.GreaterOrEqual(t, d, 0.02, "the recorded delay is the time waited")
		assert.Less(t, d, 2.0)
	}
}

func TestScheduler_RetriesExhausted(t *testing.T) {
	t.Parallel()
	report := &reportMiddleware{}
	last := errors.New("last")
	j := newAttemptJob(2, func(ctx *Context, attempt int) error {
		writeAttempt(ctx, attempt)
		if attempt == 3 {
			return last
		}
		return errors.New("earlier")
	})
	j.Use(report)
	runOnce(t, j, nil)

	assert.EqualValues(t, 3, j.attempts.Load())
	require.ErrorIs(t, j.GetLastRun().Error, last)
	assert.Equal(t, []string{`failed=true out="out3" err=job run: job failed after 3 attempts: last`}, report.seen())
}

func TestScheduler_NotRetried(t *testing.T) {
	t.Parallel()
	plain := errors.New("failed")
	tests := []struct {
		name    string
		retries int
		err     error
	}{
		{"no retries configured", 0, plain},
		{"success", 2, nil},
		{"skipped", 2, ErrSkippedExecution},
		{"max-runtime reached", 2, fmt.Errorf("run: %w", ErrMaxTimeRunning)},
		{"compose termination unconfirmed", 2, fmt.Errorf("run: %w", ErrComposeTerminationUnconfirmed)},
		{"work may still be going on", 2, fmt.Errorf("run: %w", domain.Unrepeatable(plain))},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			recorder := &retryRecorder{}
			j := newAttemptJob(tt.retries, func(*Context, int) error { return tt.err })
			runOnce(t, j, recorder)

			assert.EqualValues(t, 1, j.attempts.Load())
			assert.Empty(t, recorder.retries)
			if tt.err == nil {
				assert.NoError(t, j.GetLastRun().Error)
			} else if !errors.Is(tt.err, ErrSkippedExecution) {
				assert.EqualError(t, j.GetLastRun().Error, "job run: "+tt.err.Error())
			}
		})
	}
}

// waitingJob fails its first attempt and then waits an hour for the retry.
func waitingJob() *attemptJob {
	j := newAttemptJob(1, func(ctx *Context, attempt int) error {
		writeAttempt(ctx, attempt)
		return errors.New("first attempt")
	})
	j.RetryDelayMs = int(time.Hour / time.Millisecond)
	return j
}

func TestScheduler_EndDuringRetryWait(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name string
		end  func(*Scheduler, Job)
	}{
		{"daemon stop", func(s *Scheduler, _ Job) { _ = s.StopWithTimeout(5 * time.Second) }},
		{"removal", func(s *Scheduler, j Job) { _ = s.RemoveJob(j) }},
		{"max-runtime", func(s *Scheduler, _ Job) { s.SetGlobalMaxRuntime(time.Millisecond) }},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			recorder, report := &retryRecorder{}, &reportMiddleware{}
			j := &inheritingJob{attemptJob: waitingJob()}
			j.Use(report)
			logger, handler := test.NewTestLoggerWithHandler()
			s := NewSchedulerWithOptions(logger, recorder, 0)
			require.NoError(t, s.AddJob(j))
			require.NoError(t, s.Start())
			t.Cleanup(func() { _ = s.StopWithTimeout(5 * time.Second) })
			require.NoError(t, s.RunJob(context.Background(), j.Name))
			require.Eventually(t, func() bool { return handler.HasWarning("Job failed, retrying") }, 30*time.Second, time.Millisecond)

			assert.EqualValues(t, 1, j.Running(), "the wait belongs to the run")
			running, _ := recorder.snapshot()
			assert.Equal(t, 1, running)

			start := time.Now()
			tt.end(s, j)
			require.Eventually(t, func() bool { return j.GetLastRun() != nil }, 5*time.Second, time.Millisecond)
			assert.Less(t, time.Since(start), 5*time.Second)

			assert.EqualValues(t, 1, j.attempts.Load())
			assert.Empty(t, recorder.delays)
			reports := report.seen()
			require.Len(t, reports, 1)
			assert.True(t, strings.HasPrefix(reports[0], `failed=true out="out1"`), reports[0])
			assert.Contains(t, reports[0], "retry interrupted")
			assert.Contains(t, reports[0], "last attempt: first attempt")
			if tt.name == "max-runtime" {
				require.ErrorIs(t, j.GetLastRun().Error, ErrMaxTimeRunning)
			}
		})
	}
}

// inheritingJob runs under the global max-runtime.
type inheritingJob struct{ *attemptJob }

func (*inheritingJob) GetMaxRuntime() time.Duration   { return 0 }
func (*inheritingJob) InheritsGlobalMaxRuntime() bool { return true }

// A run that is canceled while an attempt runs is not repeated.
func TestScheduler_CanceledAttemptIsNotRetried(t *testing.T) {
	t.Parallel()
	started := make(chan struct{})
	j := newAttemptJob(3, func(ctx *Context, _ int) error {
		close(started)
		<-ctx.RunContext().Done()
		return errors.New("interrupted")
	})
	s := NewScheduler(slog.New(slog.DiscardHandler))
	require.NoError(t, s.AddJob(j))
	require.NoError(t, s.Start())
	require.NoError(t, s.RunJob(context.Background(), j.Name))
	<-started
	require.NoError(t, s.StopWithTimeout(5*time.Second))
	assert.EqualValues(t, 1, j.attempts.Load())
	assert.EqualError(t, j.GetLastRun().Error, "job run: interrupted", "nothing was waiting for a retry")
}

func TestRetryDelay_NoOverflow(t *testing.T) {
	t.Parallel()
	re := NewRetryExecutor(slog.New(slog.DiscardHandler))
	config := RetryConfig{RetryDelayMs: 1000, RetryExponential: true, RetryMaxDelayMs: 60000}
	for _, retries := range []int{6, 54, 62, 64, 2000} {
		assert.Equal(t, time.Minute, re.calculateDelay(config, retries), retries)
	}
}

// A job's own max-runtime bounds the run with its waits.
func TestScheduler_DeadlineInRetryWait(t *testing.T) {
	t.Parallel()
	j := &ownBoundJob{attemptJob: waitingJob()}
	s := NewScheduler(slog.New(slog.DiscardHandler))
	require.NoError(t, s.AddJob(j))
	require.NoError(t, s.Start())
	t.Cleanup(func() { _ = s.StopWithTimeout(5 * time.Second) })
	require.NoError(t, s.RunJob(context.Background(), j.Name))
	require.Eventually(t, func() bool { return j.GetLastRun() != nil }, 5*time.Second, time.Millisecond)
	assert.EqualValues(t, 1, j.attempts.Load())
	require.ErrorIs(t, j.GetLastRun().Error, ErrMaxTimeRunning)
}

type ownBoundJob struct{ *attemptJob }

func (*ownBoundJob) GetMaxRuntime() time.Duration   { return 100 * time.Millisecond }
func (*ownBoundJob) InheritsGlobalMaxRuntime() bool { return true }
