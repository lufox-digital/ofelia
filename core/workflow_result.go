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

type workflowResultKey struct{}

// reportWorkflowResult is the outermost wrapper of every job. It tells go-cron
// how a run that belongs to a workflow ended, which decides the dependent jobs
// that start: a run is skipped until setWorkflowResult says otherwise, so a
// run that a guard refused starts none of them.
func reportWorkflowResult(j cron.Job) cron.Job {
	return cron.FuncJobWithContext(func(ctx context.Context) {
		if cron.WorkflowExecutionID(ctx) == "" {
			cron.RunJob(ctx, j)
			return
		}
		result := cron.ResultSkipped
		cron.RunJob(context.WithValue(ctx, workflowResultKey{}, &result), j)
		switch result {
		case cron.ResultFailure:
			panic(errWorkflowRunFailed)
		case cron.ResultSkipped:
			markWorkflowRunSkipped(ctx)
		case cron.ResultSuccess, cron.ResultPending, cron.ResultCanceled:
		}
	})
}

// setWorkflowResult records the result of the run that ctx belongs to. Outside
// a workflow it does nothing.
func setWorkflowResult(ctx context.Context, result cron.JobResult) {
	if r, ok := ctx.Value(workflowResultKey{}).(*cron.JobResult); ok {
		*r = result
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
