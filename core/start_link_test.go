// Copyright (c) 2026 Lufox Digital GmbH
// SPDX-License-Identifier: MIT

package core

import (
	"context"
	"errors"
	"log/slog"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/netresearch/go-cron"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

var errLinkTest = errors.New("failed")

// linkWait bounds each wait for something that has to happen.
const linkWait = 30 * time.Second

// linkedJob describes a job of a test. It fails when fails is set.
type linkedJob struct {
	name                            string
	fails                           bool
	onSuccess, onFailure, dependsOn []string
}

// linkLog keeps the log with its attributes.
type linkLog struct {
	mu   sync.Mutex
	text strings.Builder
}

func (l *linkLog) Write(p []byte) (int, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.text.Write(p)
}

// lines returns the log lines that contain substr, without their time.
func (l *linkLog) lines(substr string) []string {
	l.mu.Lock()
	defer l.mu.Unlock()
	var found []string
	for line := range strings.Lines(l.text.String()) {
		if _, line, _ = strings.Cut(line, " "); strings.Contains(line, substr) {
			found = append(found, strings.TrimSpace(line))
		}
	}
	return found
}

type linkFixture struct {
	*Scheduler
	log  *linkLog
	jobs map[string]*attemptJob
}

func startLinked(t *testing.T, limit int, specs ...linkedJob) *linkFixture {
	t.Helper()
	log := &linkLog{}
	f := &linkFixture{Scheduler: NewScheduler(slog.New(slog.NewTextHandler(log, nil))), log: log, jobs: map[string]*attemptJob{}}
	if limit > 0 {
		f.SetMaxConcurrentJobs(limit)
	}
	for _, spec := range specs {
		j := newAttemptJob(0, func(*Context, int) error {
			if spec.fails {
				return errLinkTest
			}
			return nil
		})
		j.Name, j.OnSuccess, j.OnFailure, j.Dependencies = spec.name, spec.onSuccess, spec.onFailure, spec.dependsOn
		f.jobs[spec.name] = j
		require.NoError(t, f.AddJob(j))
	}
	require.NoError(t, f.Start())
	t.Cleanup(func() { _ = f.StopWithTimeout(5 * time.Second) })
	return f
}

// runs starts the named jobs one after the other by hand and returns how often
// each job ran once nothing more starts.
func (f *linkFixture) runs(t *testing.T, names ...string) map[string]int {
	t.Helper()
	for _, name := range names {
		require.NoError(t, f.RunJob(context.Background(), name))
		f.settle(t)
	}
	counts := map[string]int{}
	for name, j := range f.jobs {
		if n := int(j.attempts.Load()); n > 0 {
			counts[name] = n
		}
	}
	return counts
}

// settle waits until every run has ended and none is about to start.
func (f *linkFixture) settle(t *testing.T) {
	t.Helper()
	require.Eventually(t, f.idle, linkWait, time.Millisecond, "runs are still in progress")
}

// idle reports whether no run is in progress or about to start. A run hands over
// to the next one before it ends, through a chain of go-cron or an entry in
// starters, so the runs come first. A job that has started in the meantime makes
// the answer void.
func (f *linkFixture) idle() bool {
	started := func() (n int32) {
		for _, j := range f.jobs {
			n += j.attempts.Load()
		}
		return n
	}
	before := started()
	for _, e := range f.cron.Entries() {
		if f.cron.IsJobRunning(e.ID) {
			return false
		}
	}
	if len(f.cron.ActiveWorkflows()) > 0 {
		return false
	}
	f.linkMu.Lock()
	chains := len(f.chains)
	f.linkMu.Unlock()
	return chains == 0 && f.leftStarters() == 0 && before == started()
}

// leftStarters counts the runs that the scheduler started and that have not ended.
func (f *linkFixture) leftStarters() (n int) {
	f.starters.Range(func(any, any) bool { n++; return true })
	return n
}

// result returns the result of a job in the only active chain.
func (f *linkFixture) result(name string) cron.JobResult {
	if chains := f.cron.ActiveWorkflows(); len(chains) == 1 {
		return chains[0].Results[f.cron.EntryByName(name).ID]
	}
	return cron.ResultPending
}

// The job that names another one in on-success or on-failure decides alone.
func TestStartLinks_EachNamingJobStartsTheJob(t *testing.T) {
	t.Parallel()
	alert := []string{"alert"}
	tests := []struct {
		name string
		jobs []linkedJob
		run  []string
		want map[string]int
	}{
		{
			"an alert job shared by independent jobs",
			[]linkedJob{{name: "a", fails: true, onFailure: alert}, {name: "b", fails: true, onFailure: alert}, {name: "alert"}},
			[]string{"a", "b", "a"},
			map[string]int{"a": 2, "b": 1, "alert": 3},
		},
		{
			"a shared alert job with a follow-up of its own",
			[]linkedJob{{name: "a", fails: true, onFailure: alert}, {name: "b", fails: true, onFailure: alert}, {name: "alert", onSuccess: []string{"c"}}, {name: "c"}},
			[]string{"a", "b"},
			map[string]int{"a": 1, "b": 1, "alert": 2, "c": 2},
		},
		{
			"an alert job shared by the steps of a chain",
			[]linkedJob{{name: "a", onSuccess: []string{"b"}, onFailure: alert}, {name: "b", fails: true, onFailure: alert}, {name: "alert"}},
			[]string{"a"},
			map[string]int{"a": 1, "b": 1, "alert": 1},
		},
		{
			"a job in both lists of one job, after a success",
			[]linkedJob{{name: "a", onSuccess: []string{"d"}, onFailure: []string{"d"}}, {name: "d"}},
			[]string{"a"},
			map[string]int{"a": 1, "d": 1},
		},
		{
			"a job in both lists of one job, after a failure",
			[]linkedJob{{name: "a", fails: true, onSuccess: []string{"d"}, onFailure: []string{"d"}}, {name: "d"}},
			[]string{"a"},
			map[string]int{"a": 1, "d": 1},
		},
		{
			"a job twice in one list",
			[]linkedJob{{name: "a", onSuccess: []string{"d", "d"}}, {name: "d"}},
			[]string{"a"},
			map[string]int{"a": 1, "d": 1},
		},
		{
			"two branches name one job in on-success",
			[]linkedJob{{name: "a", onSuccess: []string{"b", "c"}}, {name: "b", onSuccess: []string{"d"}}, {name: "c", onSuccess: []string{"d"}}, {name: "d"}},
			[]string{"a"},
			map[string]int{"a": 1, "b": 1, "c": 1, "d": 2},
		},
		{
			"one of the two branches fails",
			[]linkedJob{{name: "a", onSuccess: []string{"b", "c"}}, {name: "b", onSuccess: []string{"d"}}, {name: "c", fails: true, onSuccess: []string{"d"}}, {name: "d"}},
			[]string{"a"},
			map[string]int{"a": 1, "b": 1, "c": 1, "d": 1},
		},
		{
			"depends-on joins two branches that on-success started",
			[]linkedJob{{name: "a", onSuccess: []string{"b", "c"}}, {name: "b"}, {name: "c"}, {name: "d", dependsOn: []string{"b", "c"}}},
			[]string{"a"},
			map[string]int{"a": 1, "b": 1, "c": 1, "d": 1},
		},
		{
			"depends-on joins two branches of depends-on",
			[]linkedJob{{name: "a"}, {name: "b", dependsOn: []string{"a"}}, {name: "c", dependsOn: []string{"a"}}, {name: "d", dependsOn: []string{"b", "c"}}},
			[]string{"a"},
			map[string]int{"a": 1, "b": 1, "c": 1, "d": 1},
		},
		{
			"another job that names a job does not take it out of the chain",
			[]linkedJob{
				{name: "a", onSuccess: []string{"b", "c"}},
				{name: "b"},
				{name: "c"},
				{name: "d", dependsOn: []string{"b", "c"}},
				{name: "z", onSuccess: []string{"b"}},
			},
			[]string{"a"},
			map[string]int{"a": 1, "b": 1, "c": 1, "d": 1},
		},
		{
			"depends-on over several levels",
			[]linkedJob{
				{name: "a"},
				{name: "b", dependsOn: []string{"a"}},
				{name: "c", dependsOn: []string{"a", "b"}},
				{name: "d", dependsOn: []string{"b", "c", "b"}},
				{name: "e", dependsOn: []string{"a", "d"}},
			},
			[]string{"a"},
			map[string]int{"a": 1, "b": 1, "c": 1, "d": 1, "e": 1},
		},
		{
			"depends-on and on-success name the same job",
			[]linkedJob{{name: "a", onSuccess: []string{"d"}}, {name: "d", dependsOn: []string{"a"}}},
			[]string{"a"},
			map[string]int{"a": 1, "d": 1},
		},
		{
			"on-success names a job that also waits for another one",
			[]linkedJob{{name: "a", onSuccess: []string{"d"}}, {name: "x"}, {name: "d", dependsOn: []string{"a", "x"}}},
			[]string{"a"},
			map[string]int{"a": 1, "d": 1},
		},
		{
			"on-failure names a job whose depends-on names a missing job",
			[]linkedJob{{name: "a", fails: true, onFailure: []string{"d"}}, {name: "x"}, {name: "d", dependsOn: []string{"x", "missing"}}},
			[]string{"x", "a"},
			map[string]int{"a": 1, "x": 1, "d": 1},
		},
		{
			"depends-on and on-success each start the job",
			[]linkedJob{{name: "a", onSuccess: []string{"d"}}, {name: "x"}, {name: "d", dependsOn: []string{"x"}}},
			[]string{"a", "x"},
			map[string]int{"a": 1, "x": 1, "d": 2},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			assert.Equal(t, tt.want, startLinked(t, 0, tt.jobs...).runs(t, tt.run...))
		})
	}
}

// A link that would close a circle is refused with an error, whichever keys the
// circle consists of. The other links work, so no run starts itself again.
func TestStartLinks_CircleIsRefused(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name    string
		jobs    []linkedJob
		refused string
		want    map[string]int
	}{
		{
			"all three keys",
			[]linkedJob{{name: "a", onSuccess: []string{"b"}}, {name: "c", fails: true, dependsOn: []string{"b"}, onFailure: []string{"a"}}, {name: "b"}},
			"c -> a",
			map[string]int{"a": 1, "b": 1, "c": 1},
		},
		{"itself", []linkedJob{{name: "a", onSuccess: []string{"a"}}}, "a -> a", map[string]int{"a": 1}},
		{
			"a job that several jobs name",
			[]linkedJob{{name: "a", onSuccess: []string{"b"}}, {name: "x", onSuccess: []string{"a", "b"}}, {name: "b", onSuccess: []string{"a"}}},
			"b -> a",
			map[string]int{"a": 1, "b": 1},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			f := startLinked(t, 0, tt.jobs...)
			assert.Equal(t, tt.want, f.runs(t, "a"))
			lines := f.log.lines("circular dependency detected")
			require.Len(t, lines, 1)
			assert.Contains(t, lines[0], "level=ERROR")
			assert.Contains(t, lines[0], "(edge: "+tt.refused+")")
		})
	}
}

// The run of a named job needs a slot of the job limit, which the run that
// starts it has given back by then.
func TestStartLinks_WithOneSlot(t *testing.T) {
	t.Parallel()
	alert := []string{"alert"}
	f := startLinked(t, 1, linkedJob{name: "a", fails: true, onFailure: alert}, linkedJob{name: "b", fails: true, onFailure: alert}, linkedJob{name: "alert"})
	assert.Equal(t, map[string]int{"a": 3, "alert": 3}, f.runs(t, "a", "a", "a"))
	assert.Empty(t, f.log.lines("was skipped"))
}

// A start that the job limit refuses is a skipped run in the history, and the
// log names the job behind it, whether go-cron or Ofelia started the run.
func TestStartLinks_RefusedStartIsVisible(t *testing.T) {
	t.Parallel()
	for name, shared := range map[string]bool{"started by go-cron": false, "started by Ofelia": true} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			other := linkedJob{name: "other"}
			if shared {
				other.onFailure = []string{"alert", "report"}
			}
			f := startLinked(t, 1, linkedJob{name: "a", fails: true, onFailure: []string{"alert", "report"}}, other,
				linkedJob{name: "alert"}, linkedJob{name: "report"})
			release := make(chan struct{})
			block := func(*Context, int) error { <-release; return nil }
			f.jobs["alert"].run, f.jobs["report"].run = block, block

			require.NoError(t, f.RunJob(context.Background(), "a"))
			require.Eventually(t, func() bool { return len(f.log.lines("was skipped")) == 1 }, linkWait, time.Millisecond)
			close(release)
			ran, skipped := "alert", "report"
			if f.jobs["alert"].GetLastRun() != nil && f.jobs["alert"].GetLastRun().Skipped {
				ran, skipped = skipped, ran
			}
			assert.Equal(t, []string{`level=WARN msg="a run that another job started was skipped" job=` + skipped + " started-by=a"},
				f.log.lines("was skipped"))
			require.Len(t, f.jobs[skipped].GetHistory(), 1)
			assert.True(t, f.jobs[skipped].GetHistory()[0].Skipped)
			require.Eventually(t, func() bool { return f.jobs[ran].GetLastRun() != nil }, linkWait, time.Millisecond)
			require.Eventually(t, func() bool { return f.leftStarters() == 0 }, linkWait, time.Millisecond, "the name of the starting job is dropped after the run")
		})
	}
}

// Two jobs that fail at the same moment each start the alert job.
func TestStartLinks_AtTheSameMoment(t *testing.T) {
	t.Parallel()
	const parents = 5
	specs := append(make([]linkedJob, 0, 1+parents), linkedJob{name: "alert"})
	for i := range parents {
		specs = append(specs, linkedJob{name: string(rune('a' + i)), fails: true, onFailure: []string{"alert"}})
	}
	f := startLinked(t, 2*parents, specs...)
	var ready sync.WaitGroup
	ready.Add(parents)
	for _, spec := range specs[1:] {
		f.jobs[spec.name].run = func(*Context, int) error { ready.Done(); ready.Wait(); return errLinkTest }
	}
	for _, spec := range specs[1:] {
		require.NoError(t, f.RunJob(context.Background(), spec.name))
	}
	f.settle(t)
	assert.EqualValues(t, parents, f.jobs["alert"].attempts.Load())
	assert.Empty(t, f.log.lines("was skipped"))
}

// One line per job points to depends-on for a job that is to run once after
// several others.
func TestStartLinks_WarnsAboutJoinByOnSuccess(t *testing.T) {
	t.Parallel()
	d := []string{"d"}
	f := startLinked(t, 0, linkedJob{name: "b", onSuccess: d}, linkedJob{name: "c", onSuccess: d}, linkedJob{name: "d"},
		linkedJob{name: "e", onFailure: []string{"alert"}}, linkedJob{name: "x", onFailure: []string{"alert"}, onSuccess: []string{"y"}},
		linkedJob{name: "alert"}, linkedJob{name: "y"})
	want := []string{`level=WARN msg="several jobs name this job in on-success: it runs after each of them; ` +
		`to run it once after all of them, name them in its depends-on" job=d named-by="[b c]"`}
	assert.Equal(t, want, f.log.lines("in on-success"))

	added := newAttemptJob(0, func(*Context, int) error { return nil })
	added.Name = "added"
	require.NoError(t, f.AddJob(added))
	assert.Equal(t, want, f.log.lines("in on-success"), "a job that is added later repeats no warning")
}

// A disabled or missing job is not started, and the log says so.
func TestStartLinks_JobThatCannotStart(t *testing.T) {
	t.Parallel()
	names := []string{"disabled", "missing"}
	f := startLinked(t, 0, linkedJob{name: "a", fails: true, onFailure: names}, linkedJob{name: "b", onFailure: names}, linkedJob{name: "disabled"})
	require.Len(t, f.log.lines(`dependency target \"missing\" not found`), 1, "at the start")
	require.NoError(t, f.DisableJob("disabled"))
	assert.Equal(t, map[string]int{"a": 1}, f.runs(t, "a"))
	for _, name := range names {
		assert.Len(t, f.log.lines("a named job was not started\" job="+name+" started-by=a"), 1, name)
	}
}

// hookedClock calls hook on the first Now after arm.
type hookedClock struct {
	Clock
	armed atomic.Bool
	hook  func()
}

func (c *hookedClock) Now() time.Time {
	if c.armed.CompareAndSwap(true, false) {
		c.hook()
	}
	return c.Clock.Now()
}

// chainOfTwo starts root, which starts first and second at the same time. Both
// name alert in on-success, and first holds its link in go-cron. A run of first
// or second ends with the error from its channel, or without one when it is closed.
func chainOfTwo(t *testing.T, more ...linkedJob) (f *linkFixture, first, second chan error) {
	t.Helper()
	f = startLinked(t, 0, append([]linkedJob{
		{name: "root", onSuccess: []string{"first", "second"}},
		{name: "alert"},
		{name: "first", onSuccess: []string{"alert", "report"}},
		{name: "second", onSuccess: []string{"alert"}},
		{name: "report"},
	}, more...)...)
	wait := func(name string) chan error {
		end := make(chan error)
		f.jobs[name].run = func(ctx *Context, _ int) error {
			select {
			case err := <-end:
				return err
			case <-ctx.RunContext().Done():
				return ctx.RunContext().Err()
			}
		}
		return end
	}
	first, second = wait("first"), wait("second")
	for _, spec := range more {
		if spec.dependsOn != nil {
			wait(spec.name) // a branch that runs until the test ends
		}
	}
	require.NoError(t, f.RunJob(context.Background(), "root"))
	require.Eventually(t, func() bool {
		return f.jobs["first"].attempts.Load() == 1 && f.jobs["second"].attempts.Load() == 1
	}, linkWait, time.Millisecond)
	return f, first, second
}

// The link that go-cron holds for alert moves to second in the middle of a
// chain. Each of the two still starts alert once.
func TestStartLinks_LinkMovesInTheMiddleOfAChain(t *testing.T) {
	t.Parallel()
	for name, removeFirst := range map[string]bool{"to a later job": true, "to an added job": false} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			f, first, second := chainOfTwo(t)
			close(first)
			require.Eventually(t, func() bool { return f.jobs["alert"].attempts.Load() == 1 }, linkWait, time.Millisecond)
			if removeFirst {
				require.NoError(t, f.RemoveJob(f.jobs["first"]))
			} else {
				require.NoError(t, f.AddJob(&BareJob{Name: "a", Schedule: TriggeredSchedule, OnSuccess: []string{"alert"}}))
			}
			close(second)
			f.settle(t)
			assert.EqualValues(t, 2, f.jobs["alert"].attempts.Load())
		})
	}
}

// The same while the first run of alert is still in progress: second does not
// wait for its end.
func TestStartLinks_LinkMovesDuringTheStartedRun(t *testing.T) {
	t.Parallel()
	f, first, second := chainOfTwo(t)
	release := make(chan struct{})
	end := sync.OnceFunc(func() { close(release) })
	t.Cleanup(end)
	f.jobs["alert"].run = func(*Context, int) error { <-release; return nil }
	close(first)
	require.Eventually(t, func() bool { return f.jobs["alert"].attempts.Load() == 1 }, linkWait, time.Millisecond)
	require.NoError(t, f.RemoveJob(f.jobs["first"]))
	close(second)
	require.Eventually(t, func() bool { return f.jobs["alert"].attempts.Load() == 2 }, linkWait, time.Millisecond)
	end()
	f.settle(t)
	assert.EqualValues(t, 2, f.jobs["alert"].attempts.Load())
}

// The run of first did not start alert, so go-cron is done with alert in this
// chain when the link moves to second. second does not wait for the end of the
// chain to start alert.
func TestStartLinks_LinkMovesAfterASkip(t *testing.T) {
	t.Parallel()
	f, first, second := chainOfTwo(t, linkedJob{name: "slow", dependsOn: []string{"root"}})
	first <- errLinkTest
	require.Eventually(t, func() bool { return f.result("alert") == cron.ResultSkipped }, linkWait, time.Millisecond)
	require.NoError(t, f.RemoveJob(f.jobs["first"]))
	close(second)
	require.Eventually(t, func() bool { return f.jobs["alert"].attempts.Load() == 1 }, linkWait, time.Millisecond)
	assert.Len(t, f.cron.ActiveWorkflows(), 1, "slow still runs")
	require.NoError(t, f.RemoveJob(f.jobs["slow"]))
	f.settle(t)
	assert.EqualValues(t, 1, f.jobs["alert"].attempts.Load())
}

// The link moves to second after second has started alert itself and before
// go-cron handles the end of second: go-cron does not start alert again.
func TestStartLinks_LinkMovesToAnEndedRun(t *testing.T) {
	t.Parallel()
	f, _, second := chainOfTwo(t)
	clock := &hookedClock{Clock: GetDefaultClock(), hook: func() { assert.NoError(t, f.RemoveJob(f.jobs["first"])) }}
	f.SetClock(clock)
	clock.armed.Store(true)
	close(second)
	f.settle(t)
	assert.False(t, clock.armed.Load())
	assert.EqualValues(t, 1, f.jobs["alert"].attempts.Load())
	assert.Empty(t, f.log.lines("was skipped"))
}

// The link moves away from first after the scheduler left the start of alert to
// go-cron and before go-cron handles the end of first: alert starts at the end
// of the chain.
func TestStartLinks_LinkMovesAwayFromAnEndedRun(t *testing.T) {
	t.Parallel()
	f, first, second := chainOfTwo(t, linkedJob{name: "e", onSuccess: []string{"report"}})
	clock := &hookedClock{Clock: GetDefaultClock(), hook: func() {
		assert.NoError(t, f.AddJob(&BareJob{Name: "a", Schedule: TriggeredSchedule, OnSuccess: []string{"alert"}}))
	}}
	f.SetClock(clock)
	clock.armed.Store(true) // first starts report itself, as e holds the link of go-cron
	close(first)
	require.Eventually(t, func() bool { return f.result("first") == cron.ResultSuccess }, linkWait, time.Millisecond)
	assert.False(t, clock.armed.Load())
	close(second)
	require.Eventually(t, func() bool { return f.jobs["alert"].attempts.Load() == 2 }, linkWait, time.Millisecond)
	f.settle(t)
	assert.EqualValues(t, 2, f.jobs["alert"].attempts.Load())
	f.linkMu.Lock()
	defer f.linkMu.Unlock()
	assert.Empty(t, f.chains)
}

// A reload can replace the started job between the request and the start of its
// run. The log names the job behind the skipped run, and nothing is left over.
func TestStartLinks_StartedJobIsReplaced(t *testing.T) {
	t.Parallel()
	f := startLinked(t, 0, linkedJob{name: "a", fails: true, onFailure: []string{"alert"}}, linkedJob{name: "b", onFailure: []string{"alert"}},
		linkedJob{name: "c", fails: true, onFailure: []string{"alert"}}, linkedJob{name: "alert", onSuccess: []string{"next"}}, linkedJob{name: "next"})
	started, end := make(chan context.Context, 1), make(chan struct{})
	f.jobs["alert"].run = func(ctx *Context, _ int) error { started <- ctx.RunContext(); <-end; return nil }
	require.NoError(t, f.RunJob(context.Background(), "c"))
	ctx := <-started
	defer close(end)
	require.NoError(t, f.RemoveJob(f.jobs["alert"]))
	require.NoError(t, f.AddJob(&BareJob{Name: "alert", Schedule: TriggeredSchedule, OnSuccess: []string{"next"}}))

	late := &jobWrapper{s: f.Scheduler, j: f.jobs["alert"], retired: true}
	cron.RunJob(ctx, reportWorkflowResult(maxConcurrentSkipWrapper(cron.DiscardLogger, f.concurrencySem)(late)))
	assert.Equal(t, []string{`level=WARN msg="a run that another job started was skipped" job=alert started-by=c`}, f.log.lines("was skipped"))
	f.starters.Range(func(key, _ any) bool { t.Errorf("%v is left over", key); return true })
}

// While a reload replaces a parent, go-cron can have only one of the two links
// of d. The end of that parent does not start d; the run is a skipped one, and
// the log says why. A manual run and a start through on-success do not look at
// depends-on.
func TestDependsOn_NeedsEveryParentOfTheChain(t *testing.T) {
	t.Parallel()
	root := []string{"root"}
	f := startLinked(t, 0, linkedJob{name: "root"}, linkedJob{name: "a", dependsOn: root}, linkedJob{name: "b", dependsOn: root},
		linkedJob{name: "d", dependsOn: []string{"a", "b"}}, linkedJob{name: "x", onSuccess: []string{"d"}})
	release := make(chan struct{})
	endA := sync.OnceFunc(func() { close(release) })
	t.Cleanup(endA)
	f.jobs["a"].run = func(*Context, int) error { <-release; return nil }
	f.jobs["b"].run = func(*Context, int) error { return f.cron.RemoveDependencyByName("d", "a") }
	require.NoError(t, f.RunJob(context.Background(), "root"))
	require.Eventually(t, func() bool { return len(f.log.lines("was skipped")) == 1 }, linkWait, time.Millisecond, "the end of b starts d")
	endA()
	f.settle(t)
	assert.Zero(t, f.jobs["d"].attempts.Load())
	require.Len(t, f.jobs["d"].GetHistory(), 1)
	assert.True(t, f.jobs["d"].GetHistory()[0].Skipped)
	assert.Equal(t, []string{`level=WARN msg="skip: a job in depends-on has not succeeded in this chain of runs" job=d depends-on=a`}, f.log.lines("skip: "))
	assert.Len(t, f.log.lines("was skipped"), 1)

	assert.Equal(t, map[string]int{"root": 1, "a": 1, "b": 1, "x": 1, "d": 2}, f.runs(t, "d", "x"))
}

// A disabled job in depends-on is skipped in the chain, so it does not start the
// job that waits for it.
func TestDependsOn_DisabledParent(t *testing.T) {
	t.Parallel()
	f := startLinked(t, 0, linkedJob{name: "root"}, linkedJob{name: "a", dependsOn: []string{"root"}},
		linkedJob{name: "d", dependsOn: []string{"root", "a"}})
	require.NoError(t, f.DisableJob("a"))
	assert.Equal(t, map[string]int{"root": 1}, f.runs(t, "root"))
	require.NoError(t, f.EnableJob("a"))
	assert.Equal(t, map[string]int{"root": 2, "a": 1, "d": 1}, f.runs(t, "root"))
}
