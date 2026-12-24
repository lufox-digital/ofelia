// Copyright (c) 2026 Lufox Digital GmbH
// SPDX-License-Identifier: MIT

package core

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	cerrdefs "github.com/containerd/errdefs"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/netresearch/ofelia/core/domain"
)

// attemptProvider is a Docker provider whose containers, execs and services
// end with exit code 1 until the attempt number succeedAt. It records the
// calls that create and remove something. The runs of these tests do not
// overlap, so it needs no lock.
type attemptProvider struct {
	DockerProvider
	succeedAt  int
	attempts   int
	calls      []string
	waitErr    error
	createErr  error // returned after the daemon created the object
	startErr   error
	exit       int      // exit code of a failing attempt, 1 if zero
	events     []string // "die <exit code>" or "kill"
	removeErr  error
	connectErr error
}

func (p *attemptProvider) exitCode() int {
	if p.attempts >= p.succeedAt {
		return 0
	}
	if p.exit != 0 {
		return p.exit
	}
	return 1
}

func (p *attemptProvider) SubscribeEvents(_ context.Context, f domain.EventFilter) (<-chan domain.Event, <-chan error) {
	eventCh, errCh := make(chan domain.Event, len(p.events)), make(chan error, 1)
	p.calls = append(p.calls, "events "+strings.Split(f.Filters["label"][0], "=")[0])
	for _, e := range p.events {
		action, code, _ := strings.Cut(e, " ")
		if !slices.Contains(f.Filters["event"], action) {
			continue
		}
		eventCh <- domain.Event{Action: action, Actor: domain.EventActor{Attributes: map[string]string{"exitCode": code}}}
	}
	close(errCh)
	close(eventCh)
	return eventCh, errCh
}

func (p *attemptProvider) RunExec(_ context.Context, _ string, _ *domain.ExecConfig, stdout, _ io.Writer) (int, error) {
	p.attempts++
	fmt.Fprintf(stdout, "out%d", p.attempts)
	return p.exitCode(), p.waitErr
}

func (p *attemptProvider) EnsureImage(context.Context, string, bool) error { return nil }

func (p *attemptProvider) CreateContainer(context.Context, *domain.ContainerConfig, string) (string, error) {
	p.attempts++
	id := fmt.Sprintf("c%d", p.attempts)
	p.calls = append(p.calls, "create "+id)
	return id, p.createErr
}

func (p *attemptProvider) FindNetworkByName(context.Context, string) ([]domain.Network, error) {
	return []domain.Network{{ID: "n"}}, nil
}

func (p *attemptProvider) ConnectNetwork(context.Context, string, string) error { return p.connectErr }

func (p *attemptProvider) StartContainer(context.Context, string) error { return p.startErr }

func (p *attemptProvider) WaitContainer(context.Context, string) (int64, error) {
	return int64(p.exitCode()), p.waitErr
}

func (p *attemptProvider) CopyContainerLogs(_ context.Context, id string, stdout, _ io.Writer, _ ContainerLogsOptions) error {
	fmt.Fprint(stdout, "out"+strings.TrimPrefix(id, "c"))
	return nil
}

func (p *attemptProvider) RemoveContainer(_ context.Context, id string, _ bool) error {
	p.calls = append(p.calls, "remove "+id)
	return p.removeErr
}

func (p *attemptProvider) ListContainers(context.Context, domain.ListOptions) ([]domain.Container, error) {
	return nil, nil
}

func (p *attemptProvider) CreateService(context.Context, domain.ServiceSpec, domain.ServiceCreateOptions) (string, error) {
	p.attempts++
	id := fmt.Sprintf("s%d", p.attempts)
	p.calls = append(p.calls, "create "+id)
	return id, p.createErr
}

func (p *attemptProvider) InspectService(_ context.Context, id string) (*domain.Service, error) {
	return &domain.Service{ID: id}, nil
}

func (p *attemptProvider) ListTasks(context.Context, domain.TaskListOptions) ([]domain.Task, error) {
	return []domain.Task{{Status: domain.TaskStatus{
		State:           domain.TaskStateComplete,
		ContainerStatus: &domain.ContainerStatus{ExitCode: p.exitCode()},
	}}}, nil
}

func (p *attemptProvider) RemoveService(_ context.Context, id string) error {
	p.calls = append(p.calls, "remove "+id)
	return p.removeErr
}

// countingScript writes a shell script that prints and counts its runs in a
// file and exits with 1 until run number 3.
func countingScript(t *testing.T) (script, counter string) {
	t.Helper()
	dir := t.TempDir()
	counter = filepath.Join(dir, "count")
	script = "echo run >> " + counter + "; n=$(wc -l < " + counter + "); printf out%d $n; [ $n -ge 3 ]"
	return script, counter
}

func runToEnd(t *testing.T, j Job) *Execution {
	t.Helper()
	s := NewScheduler(slog.New(slog.DiscardHandler))
	require.NoError(t, s.AddJob(j))
	require.NoError(t, s.Start())
	t.Cleanup(func() { _ = s.StopWithTimeout(5 * time.Second) })
	require.NoError(t, s.RunJob(context.Background(), j.GetName()))
	last := func() *Execution { return j.(interface{ GetLastRun() *Execution }).GetLastRun() }
	require.Eventually(t, func() bool { return last() != nil }, 10*time.Second, 5*time.Millisecond)
	return last()
}

func retryingBareJob() BareJob {
	return BareJob{Name: "job", Schedule: TriggeredSchedule, Command: "work", MaxRetries: 3, RetryDelayMs: 1}
}

func TestRetries_DockerJobKinds(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name  string
		job   func(p DockerProvider) Job
		out   string
		calls []string
	}{
		{"exec", func(p DockerProvider) Job {
			return &ExecJob{BareJob: retryingBareJob(), Provider: p, Container: "c"}
		}, "out3", nil},
		{"run", func(p DockerProvider) Job {
			return &RunJob{BareJob: retryingBareJob(), Provider: p, Image: "i", Delete: "true"}
		}, "out3", []string{"create c1", "remove c1", "create c2", "remove c2", "create c3", "remove c3"}},
		{"service", func(p DockerProvider) Job {
			return &RunServiceJob{BareJob: retryingBareJob(), Provider: p, Image: "i", Delete: "true"}
		}, "", []string{"create s1", "remove s1", "create s2", "remove s2", "create s3", "remove s3"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			p := &attemptProvider{succeedAt: 3}
			e := runToEnd(t, tt.job(p))
			assert.False(t, e.Failed, "%v", e.Error)
			assert.Equal(t, 3, p.attempts)
			assert.Equal(t, tt.out, e.GetStdout())
			assert.Equal(t, tt.calls, p.calls)
		})
	}
}

func TestRetries_LocalJob(t *testing.T) {
	t.Parallel()
	script, counter := countingScript(t)
	j := &LocalJob{BareJob: retryingBareJob()}
	j.Command = `sh -c "` + script + `"`
	e := runToEnd(t, j)
	assert.False(t, e.Failed, "%v", e.Error)
	assert.Equal(t, "out3", e.GetStdout())
	assertRuns(t, counter, 3)
}

func assertRuns(t *testing.T, counter string, want int) {
	t.Helper()
	data, err := os.ReadFile(counter)
	require.NoError(t, err)
	assert.Equal(t, want, strings.Count(string(data), "\n"))
}

func TestRetries_ComposeJob(t *testing.T) {
	script, counter := countingScript(t)
	installFakeDocker(t, script)
	p := &attemptProvider{events: []string{"die 1"}}
	j := newComposeCancelJob(p)
	j.BareJob = retryingBareJob()
	e := runToEnd(t, j)
	assert.False(t, e.Failed, "%v", e.Error)
	assert.Equal(t, "out3", e.GetStdout())
	assertRuns(t, counter, 3)
	assert.Equal(t, []string{"events ofelia.attempt", "events ofelia.attempt"}, p.calls)
}

// The exit code of the CLI does not tell a failed command from a lost
// connection. Only the event of the container's end does.
func TestRetries_ComposeRunNeedsTheEndOfTheContainer(t *testing.T) {
	for name, events := range map[string][]string{
		"no event": nil, "exit code 0": {"die 0"}, "unreadable exit code": {"die"},
		// The cleanup after a lost connection, or a person, stopped it.
		"stopped": {"kill", "die 143"}, "killed after the grace period": {"kill", "kill", "die 137"},
	} {
		t.Run(name, func(t *testing.T) {
			script, counter := countingScript(t)
			installFakeDocker(t, script)
			j := newComposeCancelJob(&attemptProvider{events: events})
			j.BareJob = retryingBareJob()
			e := runToEnd(t, j)
			require.EqualError(t, e.Error, "job run: compose run: exit status 1")
			assertRuns(t, counter, 1)
		})
	}
}

// Each attempt has a label of its own, so the end of an earlier attempt is not
// taken for the end of this one. Without retries the command has no such label.
func TestComposeJob_AttemptLabel(t *testing.T) {
	installFakeDocker(t, "echo \"$@\"")
	outputs := map[string]bool{}
	for _, retries := range []int{0, 1, 1} {
		j := newComposeCancelJob(&attemptProvider{})
		j.BareJob = retryingBareJob()
		j.MaxRetries = retries
		e := runToEnd(t, j)
		require.False(t, e.Failed, "%v", e.Error)
		_, label, found := strings.Cut(e.GetStdout(), "ofelia.attempt=")
		assert.Equal(t, retries > 0, found)
		label, _, _ = strings.Cut(label, " ")
		assert.False(t, outputs[label], "%q is used twice", label)
		outputs[label] = true
	}
}

// Ofelia does not know whether the work of these runs has ended, or knows that
// it succeeded, so repeating it could run it twice.
func TestRetries_NotWhenWorkMayContinueOrSucceeded(t *testing.T) {
	t.Parallel()
	lost := errors.New("connection lost")
	keep := func(p DockerProvider) Job {
		noName := ""
		return &RunJob{BareJob: retryingBareJob(), Provider: p, Image: "i", Delete: "false", ContainerName: &noName}
	}
	execJob := func(p DockerProvider) Job { return &ExecJob{BareJob: retryingBareJob(), Provider: p, Container: "c"} }
	run := func(p DockerProvider) Job {
		return &RunJob{BareJob: retryingBareJob(), Provider: p, Image: "i", Delete: "true"}
	}
	service := func(p DockerProvider) Job {
		return &RunServiceJob{BareJob: retryingBareJob(), Provider: p, Image: "i", Delete: "true"}
	}
	tests := []struct {
		name     string
		job      func(DockerProvider) Job
		provider *attemptProvider
		want     string
	}{
		{"run: the create request broke", keep, &attemptProvider{succeedAt: 9, createErr: lost}, "job run: creating container: connection lost"},
		{"run: the start request broke", keep, &attemptProvider{succeedAt: 9, startErr: lost}, "job run: starting container: connection lost"},
		{"run: the start request broke, container removed", run, &attemptProvider{succeedAt: 9, startErr: lost}, "job run: starting container: connection lost"},
		{"run: unknown exit code", run, &attemptProvider{succeedAt: 9, exit: -1}, "job run: unexpected error"},
		{"exec: unknown exit code", execJob, &attemptProvider{succeedAt: 9, exit: -1}, "job run: unexpected error"},
		{"service: the create request broke", service, &attemptProvider{succeedAt: 9, createErr: lost}, "job run: create service: connection lost"},
		{"service: the create request timed out", service, &attemptProvider{succeedAt: 9, createErr: domain.ErrTimeout}, "job run: create service: operation timed out"},
		{"run: the wait broke", run, &attemptProvider{succeedAt: 9, waitErr: lost}, "job run: waiting for container: connection lost"},
		{"run: the container was not removed", run, &attemptProvider{succeedAt: 9, removeErr: lost}, "job run: non-zero exit code: 1"},
		{"service: only the removal failed", service, &attemptProvider{removeErr: lost}, "job run: remove service s1: connection lost"},
		{"service: the service was not removed", service, &attemptProvider{succeedAt: 9, removeErr: lost}, "job run: non-zero exit code: 1"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			e := runToEnd(t, tt.job(tt.provider))
			assert.Equal(t, 1, tt.provider.attempts)
			assert.EqualError(t, e.Error, tt.want, "the text of the error is unchanged")
		})
	}
}

// Nothing tells whether the command of a compose exec job has ended: the CLI
// exits with 1 as well when it loses the connection to Docker.
func TestRetries_NotForComposeExec(t *testing.T) {
	script, counter := countingScript(t)
	installFakeDocker(t, script)
	j := newComposeCancelJob(&attemptProvider{})
	j.BareJob = retryingBareJob()
	j.Exec = true
	e := runToEnd(t, j)
	assert.True(t, e.Failed)
	assertRuns(t, counter, 1)
}

// A container that was created but not connected to its network is removed
// before the next attempt, which needs its name.
func TestRetries_RemoveContainerAfterFailedNetworkConnect(t *testing.T) {
	t.Parallel()
	p := &attemptProvider{succeedAt: 9, connectErr: errors.New("no address")}
	j := &RunJob{BareJob: retryingBareJob(), Provider: p, Image: "i", Network: "n", Delete: "true"}
	j.MaxRetries = 1
	e := runToEnd(t, j)
	require.ErrorIs(t, e.Error, p.connectErr)
	assert.Equal(t, []string{"create c1", "remove c1", "create c2", "remove c2"}, p.calls)
}

// Docker created or started nothing when it refused the request.
func TestRetries_AfterARefusedRequest(t *testing.T) {
	t.Parallel()
	refusals := map[string]error{
		"not found": &domain.ContainerNotFoundError{ID: "x"}, "conflict": domain.ErrConflict,
		"unauthorized": domain.ErrUnauthorized, "forbidden": domain.ErrForbidden,
		"invalid": cerrdefs.ErrInvalidArgument,
	}
	for name, refusal := range refusals {
		wrapped := fmt.Errorf("docker: %w", refusal)
		for kind, tt := range map[string]struct {
			job func(DockerProvider) Job
			p   *attemptProvider
		}{
			"run create": {func(p DockerProvider) Job {
				return &RunJob{BareJob: retryingBareJob(), Provider: p, Image: "i", Delete: "true"}
			}, &attemptProvider{createErr: wrapped}},
			"run start": {func(p DockerProvider) Job {
				return &RunJob{BareJob: retryingBareJob(), Provider: p, Image: "i", Delete: "true"}
			}, &attemptProvider{startErr: wrapped}},
			"service create": {func(p DockerProvider) Job {
				return &RunServiceJob{BareJob: retryingBareJob(), Provider: p, Image: "i", Delete: "true"}
			}, &attemptProvider{createErr: wrapped}},
		} {
			t.Run(kind+" "+name, func(t *testing.T) {
				t.Parallel()
				e := runToEnd(t, tt.job(tt.p))
				require.ErrorIs(t, e.Error, refusal)
				assert.Equal(t, 4, tt.p.attempts)
			})
		}
	}
}

// A container that something else has removed does not run any more, so a failed
// removal of it does not stop the retries.
func TestRetries_AfterTheContainerIsGone(t *testing.T) {
	t.Parallel()
	gone := fmt.Errorf("docker: %w", &domain.ContainerNotFoundError{ID: "x"})
	for name, p := range map[string]*attemptProvider{
		"before the start": {startErr: gone, removeErr: gone}, "after a failed run": {succeedAt: 9, removeErr: gone},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			e := runToEnd(t, &RunJob{BareJob: retryingBareJob(), Provider: p, Image: "i", Delete: "true"})
			assert.True(t, e.Failed)
			assert.Equal(t, 4, p.attempts)
		})
	}
}
