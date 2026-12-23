// Copyright (c) 2025-2026 Lufox Digital GmbH
// SPDX-License-Identifier: MIT

package cli

import (
	"bytes"
	"context"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/netresearch/ofelia/core"
	"github.com/netresearch/ofelia/core/domain"
	"github.com/netresearch/ofelia/test"
)

// slackURL stands for a credential: no message may repeat it.
const slackURL = "https://hooks.slack.com/services/T0/B0/s3cr3t"

const guideURL = "https://github.com/lufox-digital/ofelia/blob/main/docs/CONFIGURATION.md#options-removed-in-v200"

// Every message links the migration guide, so the section it names must exist
// and name the option.
func TestRemovedOptions_Documented(t *testing.T) {
	t.Parallel()
	raw, err := os.ReadFile(filepath.Join("..", "docs", "CONFIGURATION.md"))
	require.NoError(t, err)
	guide := strings.ReplaceAll(string(raw), "\r\n", "\n") // a Windows checkout has CRLF
	for _, o := range removedOptions {
		_, section, found := strings.Cut(guide, "\n## Options removed in "+o.removedIn+"\n")
		require.True(t, found, "no section for %s", o.removedIn)
		section, _, _ = strings.Cut(section, "\n## ")
		for _, name := range []string{o.name, o.flag, o.env} {
			assert.Contains(t, section, name)
		}
	}
}

// removedMessages returns the error-level messages about removed options.
func removedMessages(h *test.Handler) []string {
	var out []string
	for _, e := range h.GetMessages() {
		if e.Level == "ERROR" && strings.Contains(e.Message, "was removed in") {
			out = append(out, e.Message)
		}
	}
	return out
}

// requireMessage asserts that exactly one message contains every part.
func requireMessage(t *testing.T, messages []string, parts ...string) {
	t.Helper()
	found := 0
	for _, m := range messages {
		all := true
		for _, p := range parts {
			all = all && strings.Contains(m, p)
		}
		if all {
			found++
		}
	}
	require.Equal(t, 1, found, "want one message with %q in:\n%s", parts, strings.Join(messages, "\n"))
}

const configWithRemovedOptions = `
[global]
slack-webhook = ` + slackURL + `
Slack_Only_On_Error = true
slack-chanel = typo

[docker]
poll-interval = 0
no-poll = true

[job-exec "e"]
schedule = @hourly
container = c
command = true
slack-webhook = ` + slackURL + `

[job-run "r"]
schedule = @hourly
image = i
slack-webhook = ` + slackURL + `

[job-local "l"]
schedule = @hourly
command = true
slack-webhook = ` + slackURL + `

[job-service-run "s"]
schedule = @hourly
image = i
slack-webhook = ` + slackURL + `

[job-compose "c"]
schedule = @hourly
service = s
slack-only-on-error = true
`

// assertINIMessages checks the messages for configWithRemovedOptions. of is
// what follows the section name, such as " of /etc/ofelia/config.ini".
func assertINIMessages(t *testing.T, h *test.Handler, of string) {
	t.Helper()
	messages := removedMessages(h)
	require.Len(t, messages, 9)
	requireMessage(t, messages, "'slack-webhook' ([global]"+of+")", "removed in v2.0.0", "ignored", "preset = slack", "webhook-webhooks", guideURL)
	requireMessage(t, messages, "'slack-only-on-error' ([global]"+of+")", "removed in v2.0.0", "trigger = error")
	requireMessage(t, messages, "'poll-interval' ([docker]"+of+")", "removed in v2.0.0", "config-poll-interval", "polling-fallback", "docker-poll-interval", "If it was 0, delete it", "unless they are already set to something other than the default")
	requireMessage(t, messages, "'no-poll' ([docker]"+of+")", "removed in v2.0.0", "docker-poll-interval = 0", "polling-fallback = 0", "if it was false, delete it")
	for _, section := range []string{`[job-exec "e"]`, `[job-run "r"]`, `[job-local "l"]`, `[job-service-run "s"]`} {
		requireMessage(t, messages, "'slack-webhook' ("+section+of+")")
	}
	requireMessage(t, messages, `'slack-only-on-error' ([job-compose "c"]`+of+")")

	assert.True(t, h.HasWarning("Unknown configuration key 'slack-chanel'"), "a typo stays a typo warning")
	for _, e := range h.GetMessages() {
		assert.NotContains(t, e.Message, "s3cr3t", "the webhook URL is a credential")
		if strings.Contains(e.Message, "Unknown configuration key") {
			assert.Contains(t, e.Message, "slack-chanel", "a removed option is not reported as a typo as well")
		}
	}
}

func TestRemovedOptions_INI(t *testing.T) {
	t.Parallel()

	t.Run("file", func(t *testing.T) {
		t.Parallel()
		path := filepath.Join(t.TempDir(), "config.ini")
		require.NoError(t, os.WriteFile(path, []byte(configWithRemovedOptions), 0o600))
		logger, h := test.NewTestLoggerWithHandler()
		cfg, err := BuildFromFile(path, logger)
		require.NoError(t, err, "the jobs of the file must keep running")
		assert.Len(t, cfg.ExecJobs, 1)
		assertINIMessages(t, h, " of "+path)
	})

	t.Run("string", func(t *testing.T) {
		t.Parallel()
		logger, h := test.NewTestLoggerWithHandler()
		_, err := BuildFromString(configWithRemovedOptions, logger)
		require.NoError(t, err)
		assertINIMessages(t, h, "")
	})

	t.Run("validate", func(t *testing.T) {
		t.Parallel()
		path := filepath.Join(t.TempDir(), "config.ini")
		require.NoError(t, os.WriteFile(path, []byte("[global]\nslack-webhook = "+slackURL+"\n"), 0o600))
		logger, h := test.NewTestLoggerWithHandler()
		require.NoError(t, (&ValidateCommand{ConfigFile: path, Logger: logger, LevelVar: &slog.LevelVar{}}).Execute(nil),
			"a removed option is ignored like an unknown key, which validate accepts too")
		requireMessage(t, removedMessages(h), "'slack-webhook' ([global] of "+path+")")
	})

	t.Run("replacements only", func(t *testing.T) {
		t.Parallel()
		logger, h := test.NewTestLoggerWithHandler()
		cfg, err := BuildFromString(`
[global]
webhook-webhooks = slack
[webhook "slack"]
preset = slack
id = T0/B0
secret = s
trigger = always
[docker]
config-poll-interval = 30s
docker-poll-interval = 0
polling-fallback = 0
`, logger)
		require.NoError(t, err)
		assert.Empty(t, removedMessages(h))
		assert.False(t, h.HasWarning("Unknown configuration key"))
		assert.Zero(t, cfg.Docker.PollingFallback)
	})
}

// An edit of the config file that brings a removed option back is reported on
// the reload that reads it.
func TestRemovedOptions_INIReload(t *testing.T) {
	t.Parallel()
	path := filepath.Join(t.TempDir(), "config.ini")
	require.NoError(t, os.WriteFile(path, []byte("[global]\nlog-level = info\n"), 0o600))
	logger, h := test.NewTestLoggerWithHandler()
	cfg, err := BuildFromFile(path, logger)
	require.NoError(t, err)
	cfg.dockerHandler = &DockerHandler{}
	cfg.sh = core.NewScheduler(logger)
	require.Empty(t, removedMessages(h))

	require.NoError(t, os.WriteFile(path, []byte("[global]\nslack-webhook = "+slackURL+"\n"), 0o600))
	cfg.configModTime = cfg.configModTime.Add(-1)
	require.NoError(t, cfg.iniConfigUpdate())
	requireMessage(t, removedMessages(h), "'slack-webhook' ([global] of "+path+")")
}

// A reload that keeps failing is tried again on every poll. It names a removed
// option once, and again only after the file loaded without it.
func TestRemovedOptions_FailingReloadReportsOnce(t *testing.T) {
	t.Parallel()
	path := filepath.Join(t.TempDir(), "config.ini")
	good := "[global]\nlog-level = info\n"
	// Strict validation refuses the schedule after the keys were read.
	broken := "[global]\nenable-strict-validation = true\nslack-webhook = " + slackURL + "\nslack-only-on-error = true\n" +
		"[job-local \"l\"]\nschedule = nonsense\ncommand = true\n"
	require.NoError(t, os.WriteFile(path, []byte(good), 0o600))
	logger, h := test.NewTestLoggerWithHandler()
	cfg, err := BuildFromFile(path, logger)
	require.NoError(t, err)
	cfg.dockerHandler = &DockerHandler{}
	cfg.sh = core.NewScheduler(logger)
	load := func(body string) error {
		t.Helper()
		require.NoError(t, os.WriteFile(path, []byte(body), 0o600))
		cfg.configModTime = time.Time{}
		return cfg.iniConfigUpdate()
	}

	require.Error(t, load(broken))
	require.Error(t, load(broken))
	messages := removedMessages(h)
	require.Len(t, messages, 2, "one message per option")
	requireMessage(t, messages, "'slack-webhook' ([global] of "+path+")")
	requireMessage(t, messages, "'slack-only-on-error' ([global] of "+path+")")

	require.NoError(t, load(good))
	require.Error(t, load(broken))
	assert.Len(t, removedMessages(h), 4, "the options are back after a load without them")
}

// A file that does not load at boot still names its removed options, and the
// polls that try it again do not repeat them.
func TestRemovedOptions_FailingBootReportsOnce(t *testing.T) {
	// Not parallel: replaces newDockerHandler.
	stubContainers(t)
	path := filepath.Join(t.TempDir(), "config.ini")
	require.NoError(t, os.WriteFile(path, []byte("[global]\nenable-strict-validation = true\nslack-webhook = "+slackURL+
		"\n[job-local \"l\"]\nschedule = nonsense\ncommand = true\n"), 0o600))
	logger, h := test.NewTestLoggerWithHandler()
	cmd := &DaemonCommand{ConfigFile: path, Logger: logger, LevelVar: &slog.LevelVar{}}
	require.NoError(t, cmd.boot())
	requireMessage(t, removedMessages(h), "'slack-webhook' ([global] of "+path+")")
	require.Error(t, cmd.config.iniConfigUpdate())
	assert.Len(t, removedMessages(h), 1)
}

func TestRemovedOptions_Labels(t *testing.T) {
	t.Parallel()
	service := DockerContainerInfo{
		Name:  "ofelia",
		State: domain.ContainerState{Running: true},
		Labels: map[string]string{
			"ofelia.enabled":             "true",
			"ofelia.service":             "true",
			"ofelia.slack-webhook":       slackURL,
			"ofelia.slack-only-on-error": "true",
			"ofelia.poll-interval":       "30s",
			"ofelia.no-poll":             "true",
		},
	}
	worker := DockerContainerInfo{
		Name:  "worker",
		State: domain.ContainerState{Running: true},
		Labels: map[string]string{
			"ofelia.enabled":                       "true",
			"ofelia.job-exec.backup.schedule":      "@hourly",
			"ofelia.job-exec.backup.command":       "true",
			"ofelia.job-exec.backup.slack-webhook": slackURL,
		},
	}

	logger, h := test.NewTestLoggerWithHandler()
	cfg := NewConfig(logger)
	cfg.dockerHandler = &DockerHandler{}
	cfg.sh = core.NewScheduler(logger)

	cfg.dockerContainersUpdate([]DockerContainerInfo{service, worker})
	messages := removedMessages(h)
	require.Len(t, messages, 5)
	requireMessage(t, messages, `label "ofelia.slack-webhook" on container "ofelia"`, "removed in v2.0.0", "preset = slack")
	requireMessage(t, messages, `label "ofelia.slack-only-on-error" on container "ofelia"`, "trigger = error")
	requireMessage(t, messages, `label "ofelia.poll-interval" on container "ofelia"`, "config-poll-interval")
	requireMessage(t, messages, `label "ofelia.no-poll" on container "ofelia"`, "polling-fallback = 0")
	requireMessage(t, messages, `label "ofelia.job-exec.backup.slack-webhook" on container "worker"`, "preset = slack")
	assert.False(t, h.HasWarning("SECURITY"), "a removed key is not reported as settable in the config file")
	for _, e := range h.GetMessages() {
		assert.NotContains(t, e.Message, "s3cr3t", "the webhook URL is a credential")
	}
	assert.Contains(t, cfg.ExecJobs, "worker.backup", "the job keeps running")

	// Containers are read again on every event and poll.
	cfg.dockerContainersUpdate([]DockerContainerInfo{service, worker})
	assert.Len(t, removedMessages(h), 5, "an unchanged label is reported once")

	second := worker
	second.Name = "worker2"
	cfg.dockerContainersUpdate([]DockerContainerInfo{service, worker, second})
	messages = removedMessages(h)
	require.Len(t, messages, 6, "a new container is reported")
	assert.Contains(t, messages[5], `"worker2"`)

	cfg.dockerContainersUpdate([]DockerContainerInfo{service})
	cfg.dockerContainersUpdate([]DockerContainerInfo{service, worker, second})
	assert.Len(t, removedMessages(h), 6, "a restarted container is not reported again")
}

// stubContainers replaces the Docker handler with one that lists containers.
func stubContainers(t *testing.T, containers ...domain.Container) {
	t.Helper()
	orig := newDockerHandler
	t.Cleanup(func() { newDockerHandler = orig })
	newDockerHandler = func(ctx context.Context, notifier dockerContainersUpdate, logger *slog.Logger, _ *DockerConfig, _ core.DockerProvider) (*DockerHandler, error) {
		return &DockerHandler{
			ctx: ctx, cancel: func() {}, notifier: notifier, logger: logger,
			dockerProvider: &mockDockerProviderForHandler{containers: containers},
		}, nil
	}
}

func TestRemovedOptions_LabelsAtBoot(t *testing.T) {
	// Not parallel: replaces the package variable newDockerHandler.
	stubContainers(t, domain.Container{
		Name:  "ofelia",
		State: domain.ContainerState{Running: true},
		Labels: map[string]string{
			"ofelia.enabled": "true", "ofelia.service": "true", "ofelia.slack-webhook": slackURL,
		},
	})
	logger, h := test.NewTestLoggerWithHandler()
	cfg := NewConfig(logger)
	require.NoError(t, cfg.InitializeApp())
	requireMessage(t, removedMessages(h), "'slack-webhook'", `on container "ofelia"`)
}

func TestRemovedOptions_Environment(t *testing.T) {
	// Not parallel: sets environment variables and newDockerHandler.
	stubContainers(t)
	t.Setenv("OFELIA_POLL_INTERVAL", "30s")
	t.Setenv("OFELIA_DOCKER_NO_POLL", "true")
	logger, h := test.NewTestLoggerWithHandler()
	cmd := &DaemonCommand{ConfigFile: filepath.Join(t.TempDir(), "none.ini"), Logger: logger, LevelVar: &slog.LevelVar{}}
	require.NoError(t, cmd.boot())
	messages := removedMessages(h)
	require.Len(t, messages, 2)
	requireMessage(t, messages, "environment variable OFELIA_POLL_INTERVAL", "removed in v2.0.0", "config-poll-interval")
	requireMessage(t, messages, "environment variable OFELIA_DOCKER_NO_POLL", "removed in v2.0.0", "polling-fallback = 0")
}

func TestRemovedOptions_Doctor(t *testing.T) {
	t.Setenv("OFELIA_POLL_INTERVAL", "30s")
	path := filepath.Join(t.TempDir(), "config.ini")
	require.NoError(t, os.WriteFile(path, []byte("[job-local \"l\"]\nschedule = @hourly\ncommand = true\nslack-webhook = "+slackURL+"\n"), 0o600))
	report := &DoctorReport{Healthy: true}
	(&DoctorCommand{ConfigFile: path, Logger: test.NewTestLogger()}).checkConfiguration(report)

	assert.False(t, report.Healthy, "the job sends no Slack message")
	var got []CheckResult
	for _, c := range report.Checks {
		if c.Name == "Removed Option" {
			got = append(got, c)
		}
	}
	require.Len(t, got, 2)
	for i, want := range []struct{ message, hint string }{
		{"'poll-interval' (environment variable OFELIA_POLL_INTERVAL) was removed in v2.0.0", "config-poll-interval"},
		{"'slack-webhook' ([job-local \"l\"] of " + path + ") was removed in v2.0.0", "preset = slack"},
	} {
		assert.Equal(t, statusFail, got[i].Status)
		assert.Contains(t, got[i].Message, want.message)
		require.Len(t, got[i].Hints, 2)
		assert.Contains(t, got[i].Hints[0], want.hint)
		assert.Contains(t, got[i].Hints[1], guideURL)
	}
}

// Without a config file the environment is the only place to check.
func TestRemovedOptions_DoctorWithoutConfigFile(t *testing.T) {
	t.Setenv("OFELIA_DOCKER_NO_POLL", "true")
	report := &DoctorReport{Healthy: true}
	(&DoctorCommand{ConfigFile: filepath.Join(t.TempDir(), "none.ini"), Logger: test.NewTestLogger()}).checkConfiguration(report)
	var messages []string
	for _, c := range report.Checks {
		if c.Name == "Removed Option" {
			messages = append(messages, c.Message)
		}
	}
	requireMessage(t, messages, "'no-poll' (environment variable OFELIA_DOCKER_NO_POLL) was removed in v2.0.0")
}

func TestRemovedFlagError(t *testing.T) {
	t.Parallel()
	for _, flag := range []string{"docker-poll-interval", "docker-no-poll"} {
		require.ErrorIs(t, RemovedFlagError(flag), ErrRemovedFlag, flag)
	}
	for _, flag := range []string{"", "docker-events", "slack-webhook"} {
		require.NoError(t, RemovedFlagError(flag), flag)
	}
}

// No version wrote notification settings into the state file. A file that was
// edited to hold one stops the daemon with the name of the field.
func TestRemovedOptions_StateFile(t *testing.T) {
	t.Parallel()
	for _, field := range []string{"slack-webhook", "slack-only-on-error", "poll-interval", "no-poll"} {
		t.Run(field, func(t *testing.T) {
			t.Parallel()
			path := filepath.Join(t.TempDir(), "state.json")
			require.NoError(t, os.WriteFile(path, []byte(
				`{"version":1,"jobs":{"x":{"type":"local","schedule":"@hourly","command":"true","`+field+`":"v"}}}`), 0o600))
			c := newDaemonForPersistTest(t)
			c.StateFile = path
			err := c.initPersistStore()
			require.Error(t, err)
			assert.Contains(t, err.Error(), path)
			assert.Contains(t, err.Error(), `unknown field "`+field+`"`)
		})
	}
}

// Docker events are handled while the boot still reads the labels, so both can
// report removed labels at once; go test -race reports an unlocked access.
func TestRemovedLabels_ReportedOnceByConcurrentReads(t *testing.T) {
	t.Parallel()
	for range 20 {
		var logged bytes.Buffer
		cfg := NewConfig(slog.New(slog.NewTextHandler(&logged, nil)))
		uses := []removedOptionUse{{option: removedOptions[0], where: "label a"}, {option: removedOptions[1], where: "label b"}}
		var wg sync.WaitGroup
		for range 4 {
			wg.Go(func() { cfg.reportRemovedLabels(uses) })
		}
		wg.Wait()
		require.Equal(t, len(uses), strings.Count(logged.String(), "was removed in"))
	}
}
