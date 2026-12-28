// Copyright (c) 2026 Lufox Digital GmbH
// SPDX-License-Identifier: MIT

package cli

import (
	"errors"
	"fmt"
	"io/fs"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/netresearch/ofelia/core"
	"github.com/netresearch/ofelia/core/persist"
	"github.com/netresearch/ofelia/test"
)

const onlyLocalJob = "[job-local \"greet\"]\nschedule = @hourly\ncommand = echo hello\n"

// errNoSocket has the error of the Docker client for a missing socket in its
// chain. TestPing_MissingSocketIsErrNotExist in core/adapters/docker holds the
// real client to that.
var errNoSocket = fmt.Errorf("pinging docker: %w", fs.ErrNotExist)

// dockerFailsWith makes the connection to Docker fail with err.
func dockerFailsWith(t *testing.T, err error) {
	t.Helper()
	t.Setenv("DOCKER_HOST", "")
	orig := newSDKDockerProvider
	newSDKDockerProvider = func() (core.DockerProvider, error) { return nil, err }
	t.Cleanup(func() { newSDKDockerProvider = orig })
}

// startFromINI parses body and starts it as the daemon does.
func startFromINI(t *testing.T, body string) (*Config, *test.Handler, error) {
	t.Helper()
	logger, logs := test.NewTestLoggerWithHandler()
	c, err := BuildFromString(body, logger)
	require.NoError(t, err)
	err = c.InitializeApp()
	if c.dockerHandler != nil {
		t.Cleanup(func() { _ = c.dockerHandler.Shutdown(t.Context()) })
	}
	return c, logs, err
}

// A file with only local jobs needs no Docker (#1049).
func TestInitializeApp_OnlyLocalJobsWithoutDocker(t *testing.T) {
	dockerFailsWith(t, errNoSocket)

	c, logs, err := startFromINI(t, onlyLocalJob)

	require.NoError(t, err)
	assert.NotNil(t, c.sh.GetAnyJob("greet"), "the local job is not scheduled")
	assert.Nil(t, c.dockerProvider())
	assert.True(t, logs.HasWarning("starting without Docker"), "no warning says that label jobs are not loaded")

	// The web API and the state file refuse a job that needs Docker.
	for _, kind := range []persist.JobType{persist.JobTypeRun, persist.JobTypeExec, persist.JobTypeCompose} {
		_, err := c.BuildAPIJob("api-"+string(kind), persist.Job{
			Type: kind, Schedule: "@hourly", Command: "true", Image: "alpine", Container: "box", Service: "app", File: "compose.yml",
		})
		require.Error(t, err, "a %s job was built", kind)
	}
	_, err = c.BuildAPIJob("api-local", persist.Job{Type: persist.JobTypeLocal, Schedule: "@hourly", Command: "true"})
	require.NoError(t, err)
}

// In every other case the daemon does not start: jobs would be missing, and
// only Docker knows the jobs of container labels.
func TestInitializeApp_DockerStaysRequired(t *testing.T) {
	composeFile := filepath.Join(t.TempDir(), "compose.yml")
	require.NoError(t, os.WriteFile(composeFile, []byte("services: {}\n"), 0o600))

	for name, tt := range map[string]struct {
		body       string
		err        error
		dockerHost string
	}{
		"no job in the file":          {body: "[global]\n", err: errNoSocket},
		"job-exec":                    {body: onlyLocalJob + "[job-exec \"e\"]\nschedule = @hourly\ncontainer = box\ncommand = true\n", err: errNoSocket},
		"job-run":                     {body: onlyLocalJob + "[job-run \"r\"]\nschedule = @hourly\nimage = alpine\n", err: errNoSocket},
		"job-service-run":             {body: onlyLocalJob + "[job-service-run \"s\"]\nschedule = @hourly\nimage = alpine\n", err: errNoSocket},
		"job-compose":                 {body: onlyLocalJob + "[job-compose \"c\"]\nschedule = @hourly\nservice = app\n", err: errNoSocket},
		"compose-project":             {body: onlyLocalJob + "[compose-project \"p\"]\nfile = " + composeFile + "\n", err: errNoSocket},
		"rejected project":            {body: onlyLocalJob + "[compose-project \"p\"]\nfile = " + composeFile + ".missing\n", err: errNoSocket},
		"DOCKER_HOST is set":          {body: onlyLocalJob, err: errNoSocket, dockerHost: "unix:///run/other.sock"},
		"Docker is waited for":        {body: "[docker]\nstartup-retry-count = 1\nstartup-retry-interval = 0\n" + onlyLocalJob, err: errNoSocket},
		"container filter":            {body: "[docker]\nfilters = label=a=b\n" + onlyLocalJob, err: errNoSocket},
		"stopped containers":          {body: "[docker]\ninclude-stopped = true\n" + onlyLocalJob, err: errNoSocket},
		"containers are polled":       {body: "[docker]\ndocker-poll-interval = 1m\n" + onlyLocalJob, err: errNoSocket},
		"host jobs in labels allowed": {body: "[global]\nallow-host-jobs-from-labels = true\n" + onlyLocalJob, err: errNoSocket},
		"label scope":                 {body: "[global]\njob-exec-label-scope = container\n" + onlyLocalJob, err: errNoSocket},
		"socket without access":       {body: onlyLocalJob, err: fs.ErrPermission},
		"Docker does not answer":      {body: onlyLocalJob, err: errors.New("connection refused")},
	} {
		t.Run(name, func(t *testing.T) {
			dockerFailsWith(t, tt.err)
			t.Setenv("DOCKER_HOST", tt.dockerHost)

			_, _, err := startFromINI(t, tt.body)

			require.ErrorIs(t, err, tt.err)
		})
	}
}

// A state file with a job that needs Docker keeps Docker required, and stays as
// it is. A daemon that starts removes the schedule record of a job that is gone.
func TestDaemonBoot_StateFileNeedsDocker(t *testing.T) {
	dir := t.TempDir()
	ini, state := filepath.Join(dir, "ofelia.ini"), filepath.Join(dir, "state.json")
	require.NoError(t, os.WriteFile(ini, []byte(onlyLocalJob), 0o600))

	for kind, wantErr := range map[persist.JobType]bool{
		persist.JobTypeLocal: false, "": false, persist.JobTypeRun: true, persist.JobTypeExec: true, persist.JobTypeCompose: true,
	} {
		t.Run(string(kind), func(t *testing.T) {
			dockerFailsWith(t, errNoSocket)
			content := fmt.Sprintf(`{"version":1,"schedules":{"gone":{"revision":"r","activated":"2026-01-01T00:00:00Z","cursor":"2026-01-01T00:00:00Z"}},"jobs":{"api":{"type":%q,"schedule":"@hourly","command":"true","image":"alpine","container":"box","service":"app"}}}`, kind)
			require.NoError(t, os.WriteFile(state, []byte(content), 0o600))
			logger, _ := test.NewTestLoggerWithHandler()
			cmd := &DaemonCommand{ConfigFile: ini, StateFile: state, Logger: logger}

			err := cmd.boot()
			t.Cleanup(cmd.healthChecker.Stop)
			t.Cleanup(func() { _ = cmd.dockerHandler.Shutdown(t.Context()) })

			if !wantErr {
				require.NoError(t, err)
				assert.NotNil(t, cmd.scheduler.GetAnyJob("api"))
				return
			}
			require.ErrorIs(t, err, errNoSocket)
			require.ErrorContains(t, err, `job "api" of the state file needs Docker`)
			after, readErr := os.ReadFile(state)
			require.NoError(t, readErr)
			assert.JSONEq(t, content, string(after))
		})
	}
}

// Without Docker, the config file is still watched, and a job that needs
// Docker is refused with the reason.
func TestWithoutDocker_ConfigFileIsWatched(t *testing.T) {
	dockerFailsWith(t, errNoSocket)
	path := filepath.Join(t.TempDir(), "ofelia.ini")
	head := "[docker]\nconfig-poll-interval = 20ms\n"
	require.NoError(t, os.WriteFile(path, []byte(head+onlyLocalJob), 0o600))
	logger, logs := test.NewTestLoggerWithHandler()
	c, err := BuildFromFile(path, logger)
	require.NoError(t, err)
	require.NoError(t, c.InitializeApp())
	t.Cleanup(func() { _ = c.dockerHandler.Shutdown(t.Context()) })

	added := "[job-local \"second\"]\nschedule = @hourly\ncommand = true\n" +
		"[job-exec \"e\"]\nschedule = @hourly\ncontainer = box\ncommand = true\n"
	require.NoError(t, os.WriteFile(path, []byte(head+onlyLocalJob+added), 0o600))
	later := time.Now().Add(time.Minute)
	require.NoError(t, os.Chtimes(path, later, later))

	require.Eventually(t, func() bool { return c.sh.GetAnyJob("second") != nil }, 5*time.Second, 10*time.Millisecond,
		"the changed file was not loaded")
	require.Eventually(t, func() bool { return logs.HasError(errNeedsDocker.Error()) }, 5*time.Second, 10*time.Millisecond)
	assert.Nil(t, c.sh.GetAnyJob("e"))
}

// The daemon counts as ready without Docker, or an orchestrator would restart
// it forever.
func TestDaemonBoot_ReadyWithoutDocker(t *testing.T) {
	dockerFailsWith(t, errNoSocket)
	path := filepath.Join(t.TempDir(), "ofelia.ini")
	require.NoError(t, os.WriteFile(path, []byte(onlyLocalJob), 0o600))
	logger, _ := test.NewTestLoggerWithHandler()
	cmd := &DaemonCommand{ConfigFile: path, Logger: logger, EnableWeb: true, WebAddr: "127.0.0.1:0"}

	require.NoError(t, cmd.boot())
	t.Cleanup(cmd.healthChecker.Stop)
	t.Cleanup(func() { _ = cmd.dockerHandler.Shutdown(t.Context()) })

	require.Eventually(t, func() bool { return len(cmd.healthChecker.GetHealth().Checks) == 3 }, 5*time.Second, 10*time.Millisecond)
	rec := httptest.NewRecorder()
	cmd.healthChecker.ReadinessHandler()(rec, httptest.NewRequest(http.MethodGet, "/ready", nil))
	assert.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
	assert.Contains(t, cmd.healthChecker.GetHealth().Checks["docker"].Message, "without Docker")
}

// With Docker, the config file is watched as well.
func TestNewDockerHandler_WatchesConfigFile(t *testing.T) {
	t.Parallel()
	path := filepath.Join(t.TempDir(), "ofelia.ini")
	require.NoError(t, os.WriteFile(path, []byte(onlyLocalJob), 0o600))
	c, err := BuildFromFile(path, test.NewTestLogger())
	require.NoError(t, err)
	c.sh = core.NewScheduler(test.NewTestLogger())
	c.registerAllJobs()

	h, err := NewDockerHandler(t.Context(), c, test.NewTestLogger(),
		&DockerConfig{ConfigPollInterval: 20 * time.Millisecond}, &mockDockerProviderForHandler{})
	require.NoError(t, err)
	t.Cleanup(func() { _ = h.Shutdown(t.Context()) })
	require.NoError(t, os.WriteFile(path, []byte(onlyLocalJob+"[job-local \"second\"]\nschedule = @hourly\ncommand = true\n"), 0o600))
	later := time.Now().Add(time.Minute)
	require.NoError(t, os.Chtimes(path, later, later))

	require.Eventually(t, func() bool { return c.sh.GetAnyJob("second") != nil }, 5*time.Second, 10*time.Millisecond)
}
