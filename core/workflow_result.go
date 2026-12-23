// Copyright (c) 2026 Lufox Digital GmbH
// SPDX-License-Identifier: MIT

package core

import (
	"context"
	"errors"
	"time"

	"github.com/netresearch/go-cron"
)

// errWorkflowRunFailed is what reportWorkflowResult panics with, because
// go-cron takes only a panic for the failure of a job.
var errWorkflowRunFailed = errors.New("the run of the workflow job failed")

// workflowRun is what a run tells reportWorkflowResult through the context.
type workflowRun struct {
	job    *jobWrapper
	result cron.JobResult
}

type workflowRunKey struct{}

// reportWorkflowResult is the outermost wrapper of every job. How a run ended
// decides the dependent jobs that start: a run is skipped until
// setWorkflowResult says otherwise, so a run that a guard refused starts none
// of them. The wrapper starts the jobs that go-cron does not start, once the run
// has given back its slot of the job limit, and tells go-cron the result of a run
// that belongs to a workflow.
func reportWorkflowResult(j cron.Job) cron.Job {
	return cron.FuncJobWithContext(func(ctx context.Context) {
		run := workflowRun{result: cron.ResultSkipped}
		cron.RunJob(context.WithValue(ctx, workflowRunKey{}, &run), j)
		if run.job != nil {
			run.job.logSkippedStart(ctx, run.result)
			if ctx.Err() != nil { // a canceled run starts no other job
				run.result = cron.ResultSkipped
			}
			run.job.startNamedJobs(ctx, run.result)
		}
		if cron.WorkflowExecutionID(ctx) == "" {
			return
		}
		switch run.result {
		case cron.ResultFailure:
			panic(errWorkflowRunFailed)
		case cron.ResultSkipped:
			markWorkflowRunSkipped(ctx)
		case cron.ResultSuccess, cron.ResultPending, cron.ResultCanceled:
		}
	})
}

// setWorkflowResult records the result of the run that ctx belongs to.
func setWorkflowResult(ctx context.Context, result cron.JobResult) {
	if run, ok := ctx.Value(workflowRunKey{}).(*workflowRun); ok {
		run.result = result
	}
}

// setWorkflowJob records the job of the run that ctx belongs to.
func setWorkflowJob(ctx context.Context, w *jobWrapper) {
	if run, ok := ctx.Value(workflowRunKey{}).(*workflowRun); ok {
		run.job = w
	}
}

// workflowResult maps the final state of a run, after all its retries.
func workflowResult(e *Execution) cron.JobResult {
	switch {
	case e.Failed:
		return cron.ResultFailure
	case e.Skipped:
		return cron.ResultSkipped
	default:
		return cron.ResultSuccess
	}
}

// skipWrapper skips every job, as its locker never grants the lock.
var skipWrapper = cron.SkipWhileLocked(refusingLocker{}, "skip", time.Second, cron.DiscardLogger)

// markWorkflowRunSkipped makes go-cron count the run as skipped. Only the
// wrappers of go-cron can set that mark.
func markWorkflowRunSkipped(ctx context.Context) {
	cron.RunJob(ctx, skipWrapper(cron.FuncJob(func() {})))
}

type refusingLocker struct{}

func (refusingLocker) TryLock(context.Context, string, time.Duration) (release func(), ok bool, err error) {
	return nil, false, nil
}
