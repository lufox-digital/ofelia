// Copyright (c) 2025-2026 Lufox Digital GmbH
// SPDX-License-Identifier: MIT

package core

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"math"
	"time"

	"github.com/netresearch/ofelia/core/domain"
)

// RetryConfig contains retry configuration for a job
type RetryConfig struct {
	MaxRetries       int
	RetryDelayMs     int
	RetryExponential bool
	RetryMaxDelayMs  int
}

// RetryableJob interface for jobs that support retries
type RetryableJob interface {
	Job
	GetRetryConfig() RetryConfig
}

// GetRetryConfig returns the retry configuration for the job
func (j *BareJob) GetRetryConfig() RetryConfig {
	return RetryConfig{
		MaxRetries:       j.MaxRetries,
		RetryDelayMs:     j.RetryDelayMs,
		RetryExponential: j.RetryExponential != nil && *j.RetryExponential,
		RetryMaxDelayMs:  j.RetryMaxDelayMs,
	}
}

// validateRetry refuses negative delays. Zero takes the default.
func (j *BareJob) validateRetry() error {
	if j.RetryDelayMs < 0 {
		return fmt.Errorf("%w: %d", ErrRetryDelayNegative, j.RetryDelayMs)
	}
	if j.RetryMaxDelayMs < 0 {
		return fmt.Errorf("%w: %d", ErrRetryMaxDelayNegative, j.RetryMaxDelayMs)
	}
	return nil
}

// MetricsRecorder interface for recording retry and monitoring metrics
type MetricsRecorder interface {
	// RecordJobRetry records a retry that ended; retry counts from 1, so the
	// first run of the job is never reported.
	RecordJobRetry(jobName string, retry int, success bool)
	RecordContainerEvent()
	RecordContainerMonitorFallback()
	RecordContainerMonitorMethod(usingEvents bool)
	RecordContainerWaitDuration(seconds float64)
	RecordDockerOperation(operation string)
	RecordDockerError(operation string)
	// Job scheduling metrics (from go-cron ObservabilityHooks)
	RecordJobStart(jobName string)
	RecordJobComplete(jobName string, durationSeconds float64, panicked bool)
	RecordJobScheduled(jobName string)
	// Workflow completion metrics (from go-cron ObservabilityHooks)
	RecordWorkflowComplete(rootJobName, status string)
	RecordWorkflowJobResult(jobName, result string)
}

// RetryExecutor wraps job execution with retry logic
type RetryExecutor struct {
	logger  *slog.Logger
	metrics MetricsRecorder
}

// NewRetryExecutor creates a new retry executor
func NewRetryExecutor(logger *slog.Logger) *RetryExecutor {
	return &RetryExecutor{
		logger: logger,
	}
}

// SetMetricsRecorder sets the metrics recorder for the retry executor
func (re *RetryExecutor) SetMetricsRecorder(metrics MetricsRecorder) {
	re.metrics = metrics
}

// ExecuteWithRetry calls runFunc and, while it fails and job has retries left,
// calls it again after the configured delay. The error it returns is the one of
// the last attempt. A failure that repeatable refuses ends the loop at once, and
// the end of ctx's context ends the wait.
func (re *RetryExecutor) ExecuteWithRetry(job Job, ctx *Context, runFunc func(*Context) error) error {
	retryableJob, ok := job.(RetryableJob)
	if !ok {
		return runFunc(ctx)
	}
	config := retryableJob.GetRetryConfig()
	if config.MaxRetries <= 0 {
		return runFunc(ctx)
	}

	name, attempts := job.GetName(), config.MaxRetries+1
	for retry := 0; ; retry++ {
		err := runFunc(ctx)
		if retry > 0 && re.metrics != nil {
			re.metrics.RecordJobRetry(name, retry, err == nil)
		}

		switch {
		case err == nil:
			if retry > 0 {
				re.logger.Info(fmt.Sprintf("Job %s succeeded after %d retries", name, retry))
			}
			return nil
		case !repeatable(ctx.RunContext(), err):
			re.logger.Warn("Job failed and is not retried: it was canceled or skipped, or it is not certain that it failed and has ended",
				"job", name, "attempt", retry+1, "maxAttempts", attempts, "error", err)
			return err
		case retry >= config.MaxRetries:
			re.logger.Error(fmt.Sprintf("Job %s failed after %d attempts: %v", name, attempts, err))
			return fmt.Errorf("job failed after %d attempts: %w", attempts, err)
		}

		delay := re.calculateDelay(config, retry)
		re.logger.Warn("Job failed, retrying",
			"job", name, "attempt", retry+1, "maxAttempts", attempts, "error", err, "backoff", delay)
		re.logOutput(name, ctx.Execution, retry+1)

		if waitErr := re.wait(ctx.RunContext(), delay); waitErr != nil {
			return fmt.Errorf("job %q retry interrupted: %w; last attempt: %w", name, waitErr, err)
		}
		ctx.Execution.resetOutput()
	}
}

// repeatable reports whether a run that failed with err may be repeated: it was
// neither canceled nor skipped, did not reach its max-runtime, and its work has
// ended without success.
func repeatable(runCtx context.Context, err error) bool {
	return runCtx.Err() == nil &&
		!errors.Is(err, ErrSkippedExecution) &&
		!errors.Is(err, ErrMaxTimeRunning) &&
		!errors.Is(err, ErrComposeTerminationUnconfirmed) &&
		!errors.Is(err, ErrUnexpected) && // no exit code
		!domain.IsUnrepeatable(err)
}

// wait blocks for delay, or until runCtx ends and then returns its cause.
func (re *RetryExecutor) wait(runCtx context.Context, delay time.Duration) error {
	start := time.Now()
	timer := time.NewTimer(delay)
	defer timer.Stop()
	select {
	case <-timer.C:
	case <-runCtx.Done():
	}
	if runCtx.Err() != nil {
		cause := context.Cause(runCtx)
		if errors.Is(cause, context.DeadlineExceeded) {
			return ErrMaxTimeRunning // the bound of the run, see runContext
		}
		return cause //nolint:wrapcheck // the caller wraps it
	}
	if r, ok := re.metrics.(JobRunRecorder); ok {
		r.RecordRetryDelay(time.Since(start).Seconds())
	}
	return nil
}

// logOutput logs what a failed attempt wrote; the execution keeps only the
// output of the last attempt.
func (re *RetryExecutor) logOutput(name string, e *Execution, attempt int) {
	if e.OutputStream != nil && e.OutputStream.TotalWritten() > 0 {
		re.logger.Info(fmt.Sprintf(logPrefix, name, e.ID, fmt.Sprintf("Attempt %d StdOut: %s", attempt, e.OutputStream)))
	}
	if e.ErrorStream != nil && e.ErrorStream.TotalWritten() > 0 {
		re.logger.Info(fmt.Sprintf(logPrefix, name, e.ID, fmt.Sprintf("Attempt %d StdErr: %s", attempt, e.ErrorStream)))
	}
}

// calculateDelay returns the wait before the retry that follows the given number
// of retries. With exponential backoff it doubles each time, up to the maximum.
func (re *RetryExecutor) calculateDelay(config RetryConfig, retries int) time.Duration {
	delayMs := float64(config.RetryDelayMs)
	if config.RetryExponential {
		// Compared as floats: the doubled value soon exceeds an int.
		delayMs = min(delayMs*math.Pow(2, float64(retries)), float64(config.RetryMaxDelayMs))
	}
	return time.Duration(delayMs) * time.Millisecond
}

// RetryStats tracks retry statistics for a job
type RetryStats struct {
	JobName       string
	TotalAttempts int
	SuccessAfter  int // Number of retries before success (0 if first attempt succeeded)
	Failed        bool
	LastError     error
}
