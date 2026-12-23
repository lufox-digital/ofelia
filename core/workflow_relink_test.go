// Copyright (c) 2026 Lufox Digital GmbH
// SPDX-License-Identifier: MIT

package core

import (
	"context"
	"fmt"
	"math/rand/v2"
	"slices"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// A job whose depends-on names a missing job does not start after its other
// parents alone. It does once the missing job is there.
func TestWorkflow_MissingDependency(t *testing.T) {
	t.Parallel()
	f := newWorkflow(t, 0, func(*Context, int) error { return nil })
	require.NoError(t, f.RemoveJob(f.after))
	f.after.Dependencies = []string{"parent", "on-success"}
	require.NoError(t, f.AddJob(f.after))

	run := func(want int32) {
		t.Helper()
		before := f.parent.attempts.Load()
		require.NoError(t, f.RunJob(context.Background(), "parent"))
		require.Eventually(t, func() bool { return f.parent.attempts.Load() == before+1 }, 5*time.Second, time.Millisecond)
		require.Eventually(t, func() bool { return len(f.cron.ActiveWorkflows()) == 0 }, 5*time.Second, time.Millisecond)
		assert.Equal(t, want, f.after.attempts.Load())
	}
	run(1)
	require.NoError(t, f.RemoveJob(f.onSuccess))
	run(1)
	f.parent.OnSuccess = []string{"on-success"}
	require.NoError(t, f.AddJob(f.onSuccess))
	run(2)
}

func TestStart_MissingDependency(t *testing.T) {
	t.Parallel()
	ok := func(*Context, int) error { return nil }
	s := NewScheduler(newDiscardLogger())
	x, d := newAttemptJob(0, ok), newAttemptJob(0, ok)
	x.Name, d.Name, d.Dependencies = "x", "d", []string{"x", "missing"}
	require.NoError(t, s.AddJob(x))
	require.NoError(t, s.AddJob(d))
	require.NoError(t, s.Start())
	t.Cleanup(func() { _ = s.StopWithTimeout(5 * time.Second) })
	assert.Empty(t, s.cron.DependenciesByName("d"))
}

// The removal of a running parent does not start a job that waits for it and
// whose other parent has succeeded in the same chain.
func TestWorkflow_RemovalOfARunningParent(t *testing.T) {
	t.Parallel()
	for range 20 {
		ok := func(*Context, int) error { return nil }
		started := make(chan struct{})
		s := NewScheduler(newDiscardLogger())
		root, quick, slow, last := newAttemptJob(0, ok), newAttemptJob(0, ok), newAttemptJob(0, func(ctx *Context, _ int) error {
			close(started)
			<-ctx.RunContext().Done()
			return ctx.RunContext().Err()
		}), newAttemptJob(0, ok)
		root.Name, quick.Name, slow.Name, last.Name = "root", "quick", "slow", "last"
		quick.Dependencies, slow.Dependencies, last.Dependencies = []string{"root"}, []string{"root"}, []string{"quick", "slow"}
		for _, j := range []*attemptJob{root, quick, slow, last} {
			require.NoError(t, s.AddJob(j))
		}
		require.NoError(t, s.Start())
		require.NoError(t, s.RunJob(context.Background(), "root"))
		<-started
		require.Eventually(t, func() bool { return quick.GetLastRun() != nil }, 5*time.Second, time.Millisecond)
		// No link of last is left when go-cron ends the run of slow.
		s.linkMu.Lock()
		s.unlink("slow")
		assert.Equal(t, []string{"root -> quick OnSuccess"}, edgesOf(s))
		s.linkMu.Unlock()
		require.NoError(t, s.RemoveJob(slow))
		require.Eventually(t, func() bool { return len(s.cron.ActiveWorkflows()) == 0 }, 5*time.Second, time.Millisecond)
		require.NoError(t, s.StopWithTimeout(5*time.Second))
		assert.Zero(t, last.attempts.Load())
	}
}

// edgesOf returns the links that go-cron holds between the jobs of s.
func edgesOf(s *Scheduler) []string {
	var edges []string
	for _, e := range s.cron.Entries() {
		for _, d := range s.cron.Dependencies(e.ID) {
			edges = append(edges, fmt.Sprintf("%s -> %s %s", s.cron.Entry(d.ParentID).Name, e.Name, d.Condition))
		}
	}
	slices.Sort(edges)
	return edges
}

// sourcedJob is a job with a source, as the jobs of the cli package are.
type sourcedJob struct {
	*BareJob
	source JobSource
}

func (j sourcedJob) GetJobSource() JobSource { return j.source }

// The links after any number of reloads are those of a fresh start with the
// same jobs, circles and missing jobs included. A reload replaces a changed job
// by removing and adding it.
func TestRelink_ReloadsEqualAFreshStart(t *testing.T) {
	t.Parallel()
	const cases, reloads, names = 300, 6, 7
	rng := rand.New(rand.NewPCG(1070, 1))
	pick := func() []string {
		picked := make([]string, 0, 2)
		for range rng.IntN(3) {
			picked = append(picked, string(rune('a'+rng.IntN(names))))
		}
		return picked
	}
	newJob := func(name string) Job {
		return sourcedJob{
			&BareJob{Name: name, Schedule: TriggeredSchedule, Dependencies: pick(), OnSuccess: pick(), OnFailure: pick()},
			[]JobSource{JobSourceINI, "", JobSourceLabel}[rng.IntN(3)],
		}
	}
	start := func(jobs map[string]Job) *Scheduler {
		s := NewScheduler(newDiscardLogger())
		for _, j := range jobs { // in random order, as the configuration is a map
			require.NoError(t, s.AddJob(j))
		}
		require.NoError(t, s.Start())
		return s
	}
	differ := 0
	for i := range cases {
		jobs := map[string]Job{}
		for range names - 2 {
			name := string(rune('a' + rng.IntN(names)))
			jobs[name] = newJob(name)
		}
		s := start(jobs)
		for range reloads {
			name := string(rune('a' + rng.IntN(names)))
			if old := jobs[name]; old != nil {
				require.NoError(t, s.RemoveJob(old))
				delete(jobs, name)
			}
			if rng.IntN(4) > 0 {
				jobs[name] = newJob(name)
				require.NoError(t, s.AddJob(jobs[name]))
			}
		}
		fresh := start(jobs)
		if want, got := edgesOf(fresh), edgesOf(s); !slices.Equal(want, got) || !slices.Equal(fresh.starts, s.starts) {
			if differ++; differ == 1 {
				t.Logf("case %d: after reloads %q, after a fresh start %q", i, got, want)
			}
		}
		require.NoError(t, s.StopWithTimeout(5*time.Second))
		require.NoError(t, fresh.StopWithTimeout(5*time.Second))
	}
	assert.Zero(t, differ, "of %d cases", cases)
}

// A job whose depends-on would close a circle waits for a job that never
// starts it, so its other parents do not start it either.
func TestResolveLinks_RefusedDependency(t *testing.T) {
	t.Parallel()
	job := func(name string, dependsOn ...string) Job { return &BareJob{Name: name, Dependencies: dependsOn} }
	for _, circle := range [][]Job{
		{job("a", "b", "x"), job("b", "a"), job("x")},
		{job("a", "c", "x"), job("b", "a"), job("c", "b"), job("x")},
		{job("a", "a", "x"), job("x")},
	} {
		links, errs := resolveLinks(circle, newDiscardLogger())
		require.Len(t, errs, 1)
		require.ErrorIs(t, errs[0], ErrCircularDependency)
		for _, link := range links {
			assert.NotEqual(t, "a", link.child, "%v", link)
		}
	}
}

// Removal by tag and UpdateJob change the links, too.
func TestRelink_OtherChangesOfTheJobs(t *testing.T) {
	t.Parallel()
	s := NewScheduler(newDiscardLogger())
	parent := func(target string) *BareJob {
		return &BareJob{Name: "parent", Schedule: TriggeredSchedule, OnSuccess: []string{target}}
	}
	require.NoError(t, s.AddJobWithTags(parent("x"), "tag"))
	require.NoError(t, s.AddJob(&BareJob{Name: "x", Schedule: TriggeredSchedule}))
	require.NoError(t, s.AddJob(&BareJob{Name: "y", Schedule: TriggeredSchedule}))
	require.NoError(t, s.Start())
	t.Cleanup(func() { _ = s.StopWithTimeout(5 * time.Second) })
	require.Equal(t, 1, s.RemoveJobsByTag("tag"))
	require.NoError(t, s.AddJob(parent("x")))
	assert.Equal(t, []string{"parent -> x OnSuccess"}, edgesOf(s))
	require.NoError(t, s.UpdateJob("parent", TriggeredSchedule, parent("y")))
	assert.Equal(t, []string{"parent -> y OnSuccess"}, edgesOf(s))
}

// A change of depends-on adds the new link before it removes the old one, so at
// no time could the end of x alone start d.
func TestRelink_NoGapBetweenOldAndNewLinks(t *testing.T) {
	t.Parallel()
	s := NewScheduler(newDiscardLogger())
	d := func(parent string) *BareJob {
		return &BareJob{Name: "d", Schedule: TriggeredSchedule, Dependencies: []string{"x", parent}}
	}
	for _, name := range []string{"x", "a", "b"} {
		require.NoError(t, s.AddJob(&BareJob{Name: name, Schedule: TriggeredSchedule}))
	}
	require.NoError(t, s.AddJob(d("a")))
	require.NoError(t, s.Start())
	t.Cleanup(func() { _ = s.StopWithTimeout(5 * time.Second) })

	done := make(chan error, 1)
	go func() {
		var err error
		for i := 0; i < 2000 && err == nil; i++ {
			err = s.UpdateJob("d", TriggeredSchedule, d([]string{"b", "a"}[i%2]))
		}
		done <- err
	}()
	gaps, looks := 0, 0
	for running := true; running; looks++ {
		select {
		case err := <-done:
			require.NoError(t, err)
			running = false
		default:
			if len(s.cron.DependenciesByName("d")) < 2 {
				gaps++
			}
		}
	}
	assert.Zero(t, gaps, "of %d looks", looks)
}
