// Copyright (c) 2026 Lufox Digital GmbH
// SPDX-License-Identifier: MIT

package core

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/netresearch/ofelia/test"
)

// The first run of a run-on-startup job that is added to a running scheduler
// starts its dependent jobs, too.
func TestAddJob_LinksBeforeTheFirstRun(t *testing.T) {
	t.Parallel()
	for range 20 {
		ok := func(*Context, int) error { return nil }
		s := NewScheduler(newDiscardLogger())
		child, parent := newAttemptJob(0, ok), newAttemptJob(0, ok)
		child.Name, parent.Name = "child", "parent"
		parent.OnSuccess, parent.RunOnStartup = []string{"child"}, true
		require.NoError(t, s.AddJob(child))
		require.NoError(t, s.Start())
		require.NoError(t, s.AddJob(parent))
		require.Eventually(t, func() bool { return child.attempts.Load() == 1 }, 5*time.Second, time.Millisecond)
		assert.EqualValues(t, 1, parent.attempts.Load())
		require.NoError(t, s.StopWithTimeout(5*time.Second))
	}
}

// A link that would close a circle is refused with a warning; the job runs.
func TestAddJob_WarnsAboutCircularDependency(t *testing.T) {
	t.Parallel()
	logger, handler := test.NewTestLoggerWithHandler()
	s := NewScheduler(logger)
	a := &BareJob{Name: "a", Schedule: TriggeredSchedule, OnSuccess: []string{"b"}}
	b := &BareJob{Name: "b", Schedule: TriggeredSchedule, OnSuccess: []string{"a"}}
	require.NoError(t, s.AddJob(a))
	require.NoError(t, s.Start())
	t.Cleanup(func() { _ = s.StopWithTimeout(5 * time.Second) })
	require.NoError(t, s.AddJob(b))
	assert.True(t, handler.HasWarning("is not linked"))
	assert.Len(t, s.cron.DependenciesByName("a"), 1)
}

// A named job that is not registered yet is linked when it is added, and its
// absence until then is no reason for a warning: a reload adds jobs in no fixed
// order.
func TestAddJob_LinksAJobThatIsAddedLater(t *testing.T) {
	t.Parallel()
	logger, handler := test.NewTestLoggerWithHandler()
	s := NewScheduler(logger)
	require.NoError(t, s.Start())
	t.Cleanup(func() { _ = s.StopWithTimeout(5 * time.Second) })
	require.NoError(t, s.AddJob(&BareJob{Name: "a", Schedule: TriggeredSchedule, OnFailure: []string{"b"}}))
	assert.False(t, handler.HasWarning("is not linked"))
	require.NoError(t, s.AddJob(&BareJob{Name: "b", Schedule: TriggeredSchedule}))
	assert.Len(t, s.cron.DependenciesByName("b"), 1)
}

// A job that names a missing one, or one that closes a circle, does not cost
// the other jobs their links.
func TestStart_LinksTheOtherJobsWhenOneLinkFails(t *testing.T) {
	t.Parallel()
	logger, handler := test.NewTestLoggerWithHandler()
	s := NewScheduler(logger)
	job := func(name string, onFailure ...string) *BareJob {
		return &BareJob{Name: name, Schedule: TriggeredSchedule, OnFailure: onFailure}
	}
	for _, j := range []Job{job("a", "missing"), job("b", "circle"), job("circle", "b"), job("c", "alert"), job("alert")} {
		require.NoError(t, s.AddJob(j))
	}
	require.NoError(t, s.Start())
	t.Cleanup(func() { _ = s.StopWithTimeout(5 * time.Second) })
	assert.Len(t, s.cron.DependenciesByName("alert"), 1)
	assert.True(t, handler.HasError(`"missing" not found`))
	assert.True(t, handler.HasError("circular dependency"))

	require.NoError(t, s.AddJob(job("missing")))
	assert.Len(t, s.cron.DependenciesByName("missing"), 1)
}
