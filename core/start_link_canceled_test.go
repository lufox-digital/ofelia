// Copyright (c) 2026 Lufox Digital GmbH
// SPDX-License-Identifier: MIT

package core

import (
	"context"
	"sync"
	"testing"

	"github.com/netresearch/go-cron"
	"github.com/stretchr/testify/assert"
)

// canceledUnderLock is the context of a run that is canceled while the caller
// waits for mu: only a look at it with mu held sees that.
type canceledUnderLock struct {
	context.Context //nolint:containedctx // it is a context
	mu              *sync.Mutex
}

func (c canceledUnderLock) Err() error {
	if c.mu.TryLock() {
		c.mu.Unlock()
		return nil
	}
	return context.Canceled
}

// A run whose job a reload replaces at its very end does not start what the new
// job of the same name names.
func TestStartLinks_CanceledRunStartsNothing(t *testing.T) {
	t.Parallel()
	f := startLinked(t, 0, linkedJob{name: "a", onSuccess: []string{"b"}}, linkedJob{name: "b"})
	w := &jobWrapper{s: f.Scheduler, j: f.jobs["a"]}

	w.startNamedJobs(canceledUnderLock{context.Background(), &f.linkMu}, cron.ResultSuccess)
	f.settle(t)
	assert.Zero(t, f.jobs["b"].attempts.Load(), "runs of b after the canceled run")

	w.startNamedJobs(context.Background(), cron.ResultSuccess)
	f.settle(t)
	assert.EqualValues(t, 1, f.jobs["b"].attempts.Load(), "runs of b after the run that was not canceled")
}
