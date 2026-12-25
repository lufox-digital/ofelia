// Copyright (c) 2026 Lufox Digital GmbH
// SPDX-License-Identifier: MIT

package cli

import (
	"context"
	"fmt"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/netresearch/ofelia/core"
	"github.com/netresearch/ofelia/core/domain"
	"github.com/netresearch/ofelia/core/persist"
	"github.com/netresearch/ofelia/middlewares"
	"github.com/netresearch/ofelia/test"
)

// failingCommand fails with the same error on every run and platform;
// succeedingCommand exists on Linux, macOS and Windows.
const (
	failingCommand    = "ofelia-test-no-such-command"
	succeedingCommand = "hostname"
)

// webhookReceiver counts the notifications it gets per URL path.
type webhookReceiver struct {
	url    string
	mu     sync.Mutex
	hits   map[string]int
	status int // answer; 0 is 200
}

func newWebhookReceiver(t *testing.T) *webhookReceiver {
	t.Helper()
	r := &webhookReceiver{hits: map[string]int{}}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		r.mu.Lock()
		defer r.mu.Unlock()
		r.hits[req.URL.Path]++
		if r.status != 0 {
			w.WriteHeader(r.status)
		}
	}))
	t.Cleanup(srv.Close)
	r.url = srv.URL
	return r
}

// answer sets the status code of the following answers.
func (r *webhookReceiver) answer(status int) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.status = status
}

// take returns the hits since the last call.
func (r *webhookReceiver) take() map[string]int {
	r.mu.Lock()
	defer r.mu.Unlock()
	hits := r.hits
	r.hits = map[string]int{}
	return hits
}

// section is a [webhook "name"] section that posts to /path.
func (r *webhookReceiver) section(name, path, trigger string) string {
	return fmt.Sprintf("[webhook %q]\nurl = %s/%s\ntrigger = %s\n", name, r.url, path, trigger)
}

// bootConfig starts a configuration like the daemon does, with a Docker
// provider that lists containers, and returns it with a function that
// rewrites the file and reloads it. A test that calls it is not parallel: it
// replaces newDockerHandler, and the webhook manager and the deduplicator
// write package variables.
func bootConfig(t *testing.T, body string, containers ...domain.Container) (*Config, func(string)) {
	t.Helper()
	orig := newDockerHandler
	origDedup := middlewares.DefaultNotificationDedup
	t.Cleanup(func() {
		newDockerHandler = orig
		middlewares.DefaultNotificationDedup = origDedup
		middlewares.SetGlobalSecurityConfig(nil)
	})
	newDockerHandler = func(ctx context.Context, notifier dockerContainersUpdate, logger *slog.Logger, _ *DockerConfig, _ core.DockerProvider) (*DockerHandler, error) {
		return &DockerHandler{
			ctx: ctx, cancel: func() {}, notifier: notifier, logger: logger,
			dockerProvider: &mockDockerProviderForHandler{containers: containers},
		}, nil
	}
	path := filepath.Join(t.TempDir(), "config.ini")
	require.NoError(t, os.WriteFile(path, []byte(body), 0o600))
	cfg, err := BuildFromFile(path, test.NewTestLogger())
	require.NoError(t, err)
	cfg.levelVar = &slog.LevelVar{}
	t.Cleanup(func() {
		if cfg.stopDedupCleanup != nil {
			cfg.stopDedupCleanup()
		}
	})
	require.NoError(t, cfg.InitializeApp())
	return cfg, func(next string) {
		t.Helper()
		require.NoError(t, os.WriteFile(path, []byte(next), 0o600))
		cfg.configModTime = time.Date(2020, 1, 1, 0, 0, 0, 0, time.UTC)
		require.NoError(t, cfg.iniConfigUpdate())
	}
}

// runRegistered runs the registered job once through its middleware chain.
func runRegistered(t *testing.T, cfg *Config, name string) {
	t.Helper()
	job := cfg.sh.GetAnyJob(name)
	require.NotNil(t, job, name)
	e, err := core.NewExecution()
	require.NoError(t, err)
	ctx := core.NewContext(cfg.sh, job, e)
	ctx.Start()
	_ = ctx.Next()
}

// addAPIJob registers a job the way the create handler of the web API does.
func addAPIJob(t *testing.T, cfg *Config, name, command string) {
	t.Helper()
	job, err := cfg.BuildAPIJob(name, persist.Job{Type: persist.JobTypeLocal, Schedule: "@hourly", Command: command})
	require.NoError(t, err)
	require.NoError(t, cfg.sh.AddJob(job))
}

func iniJob(name, command string) string {
	return fmt.Sprintf("[job-local %q]\nschedule = @hourly\ncommand = %s\n", name, command)
}

func TestWebhookParity_APIJobSendsGlobalWebhooks(t *testing.T) {
	r := newWebhookReceiver(t)
	cfg, _ := bootConfig(t, "[global]\nwebhook-webhooks = a, b\n"+
		r.section("a", "a", "error")+r.section("b", "b", "always")+r.section("other", "other", "always"))

	for i, def := range []persist.Job{
		{Type: persist.JobTypeRun, Schedule: "@hourly", Image: "alpine"},
		{Type: persist.JobTypeExec, Schedule: "@hourly", Container: "c1", Command: "true"},
		{Type: persist.JobTypeCompose, Schedule: "@hourly", Service: "svc"},
		{Type: persist.JobTypeLocal, Schedule: "@hourly", Command: succeedingCommand},
	} {
		job, err := cfg.BuildAPIJob(fmt.Sprintf("api-%d", i), def)
		require.NoError(t, err)
		assert.Equal(t, []string{"*middlewares.WebhookMiddleware"}, middlewareTypes(job), def.Type)
	}

	addAPIJob(t, cfg, "fails", failingCommand)
	runRegistered(t, cfg, "fails")
	assert.Equal(t, map[string]int{"/a": 1, "/b": 1}, r.take())

	addAPIJob(t, cfg, "succeeds", succeedingCommand)
	runRegistered(t, cfg, "succeeds")
	assert.Equal(t, map[string]int{"/b": 1}, r.take())
}

func TestWebhookParity_StateFileJobSendsGlobalWebhooks(t *testing.T) {
	r := newWebhookReceiver(t)
	cfg, _ := bootConfig(t, "[global]\nwebhook-webhooks = a\n"+r.section("a", "a", "error"))
	c := newDaemonForPersistTest(t)
	c.config, c.scheduler = cfg, cfg.sh
	c.StateFile = writePersistFile(t, persist.State{Jobs: map[string]*persist.Job{
		"restored": {Type: persist.JobTypeLocal, Schedule: "@hourly", Command: failingCommand},
	}})
	require.NoError(t, c.initPersistStore())

	runRegistered(t, cfg, "restored")
	assert.Equal(t, map[string]int{"/a": 1}, r.take())
}

// Every webhook reports the first failure; none reports the same failure of
// the same job again within the cooldown. Mail has a cooldown of its own, so
// it neither uses up nor waits for the one of a webhook.
func TestWebhookParity_CooldownSuppressesRepeatedErrors(t *testing.T) {
	r := newWebhookReceiver(t)
	sections := r.section("a", "a", "error") + r.section("b", "b", "always") + r.section("own", "own", "error") +
		iniJob("fails", failingCommand) + "webhooks = own\nemail-to = a@example.com\nsmtp-host = 127.0.0.1\nsmtp-port = 1\n" +
		iniJob("fails too", failingCommand) + iniJob("succeeds", succeedingCommand)

	t.Run("cooldown", func(t *testing.T) {
		cfg, _ := bootConfig(t, "[global]\nwebhook-webhooks = a, b\nnotification-cooldown = 1h\n"+sections)
		addAPIJob(t, cfg, "api", failingCommand)

		runRegistered(t, cfg, "fails")
		assert.Equal(t, map[string]int{"/a": 1, "/b": 1, "/own": 1}, r.take(), "the first failure reaches every webhook")
		runRegistered(t, cfg, "fails")
		assert.Empty(t, r.take(), "the same failure again")

		runRegistered(t, cfg, "fails too")
		assert.Equal(t, map[string]int{"/a": 1, "/b": 1}, r.take(), "another job has a cooldown of its own")

		runRegistered(t, cfg, "api")
		assert.Equal(t, map[string]int{"/a": 1, "/b": 1}, r.take())
		runRegistered(t, cfg, "api")
		assert.Empty(t, r.take())

		for range 2 {
			runRegistered(t, cfg, "succeeds")
			assert.Equal(t, map[string]int{"/b": 1}, r.take(), "a success is not suppressed")
		}
	})

	t.Run("no cooldown", func(t *testing.T) {
		cfg, _ := bootConfig(t, "[global]\nwebhook-webhooks = a, b\n"+sections)
		for range 2 {
			runRegistered(t, cfg, "fails")
			assert.Equal(t, map[string]int{"/a": 1, "/b": 1, "/own": 1}, r.take())
		}
	})
}

// A cooldown from a label of the service container is read after the INI file
// and applies to webhooks as well.
func TestWebhookParity_CooldownFromLabel(t *testing.T) {
	r := newWebhookReceiver(t)
	labels := map[string]string{
		"ofelia.enabled": "true", "ofelia.service": "true",
		"ofelia.webhook-webhooks": "a", "ofelia.webhook.a.url": r.url + "/a", "ofelia.notification-cooldown": "1h",
	}
	cfg, _ := bootConfig(t, iniJob("fails", failingCommand),
		domain.Container{Name: "ofelia", State: domain.ContainerState{Running: true}, Labels: labels})
	runRegistered(t, cfg, "fails")
	runRegistered(t, cfg, "fails")
	assert.Equal(t, map[string]int{"/a": 1}, r.take())
}

// A cooldown label that appears while the daemon runs applies to the webhooks
// of jobs created afterwards, as it does to their mail.
func TestWebhookParity_CooldownFromLabelAtRuntime(t *testing.T) {
	r := newWebhookReceiver(t)
	cfg, _ := bootConfig(t, "[global]\nwebhook-webhooks = a\n"+r.section("a", "a", "error"))
	cfg.dockerContainersUpdate([]DockerContainerInfo{{
		Name: "ofelia", State: domain.ContainerState{Running: true},
		Labels: map[string]string{"ofelia.enabled": "true", "ofelia.service": "true", "ofelia.notification-cooldown": "1h"},
	}})
	addAPIJob(t, cfg, "api", failingCommand)
	runRegistered(t, cfg, "api")
	runRegistered(t, cfg, "api")
	assert.Equal(t, map[string]int{"/a": 1}, r.take())
}

// Attaching a webhook without a preset fills in the default preset. That must
// not make the webhook look changed on the next read of the same labels.
func TestWebhookParity_UnchangedLabelsKeepTheManager(t *testing.T) {
	r := newWebhookReceiver(t)
	labels := map[string]string{
		"ofelia.enabled": "true", "ofelia.service": "true",
		"ofelia.webhook-webhooks": "a", "ofelia.webhook.a.url": r.url + "/a",
	}
	running := domain.ContainerState{Running: true}
	cfg, _ := bootConfig(t, iniJob("ini", failingCommand), domain.Container{Name: "ofelia", State: running, Labels: labels})
	manager := cfg.WebhookConfigs.Manager
	require.NotNil(t, manager)
	cfg.dockerContainersUpdate([]DockerContainerInfo{{Name: "ofelia", State: running, Labels: labels}})
	assert.Same(t, manager, cfg.WebhookConfigs.Manager)
}

// The cooldown survives a reload: neither the webhooks nor the global mail
// setting that API jobs use lose the deduplicator.
func TestWebhookParity_CooldownSurvivesReload(t *testing.T) {
	r := newWebhookReceiver(t)
	base := "[global]\nwebhook-webhooks = a\nnotification-cooldown = 1h\n"
	rest := r.section("a", "a", "error") + iniJob("fails", failingCommand)
	cfg, reload := bootConfig(t, base+rest)
	addAPIJob(t, cfg, "api", failingCommand)
	dedup := cfg.notificationDedup
	for _, name := range []string{"fails", "api"} {
		runRegistered(t, cfg, name)
	}
	require.Equal(t, map[string]int{"/a": 2}, r.take())

	reload(base + "save-only-on-error = true\n" + rest)
	for _, name := range []string{"fails", "api"} {
		runRegistered(t, cfg, name)
	}
	assert.Empty(t, r.take())
	assert.Same(t, dedup, cfg.Global.MailConfig.Dedup)
}

// A webhook that a reload adds or changes reaches the running jobs, whatever
// their source, also when the daemon started without any webhook.
func TestWebhookParity_ReloadAttachesWebhooks(t *testing.T) {
	r := newWebhookReceiver(t)
	job := iniJob("ini", failingCommand)
	label := domain.Container{Name: "shop", State: domain.ContainerState{Running: true}, Labels: map[string]string{
		"ofelia.enabled": "true", "ofelia.job-exec.label.schedule": "@hourly", "ofelia.job-exec.label.command": "true",
	}}
	cfg, reload := bootConfig(t, job, label)
	addAPIJob(t, cfg, "api", failingCommand)
	require.Nil(t, cfg.WebhookConfigs.Manager)
	require.NoError(t, cfg.sh.DisableJob("ini"))

	runAll := func() map[string]int {
		t.Helper()
		runRegistered(t, cfg, "ini")
		runRegistered(t, cfg, "api")
		return r.take()
	}
	assert.Empty(t, runAll())

	reload("[global]\nwebhook-webhooks = a\n" + r.section("a", "first", "error") + job)
	assert.Equal(t, map[string]int{"/first": 2}, runAll(), "the first webhook")
	assert.Equal(t, []string{"*middlewares.Webhook"}, middlewareTypes(cfg.sh.GetAnyJob("shop.label")))

	reload("[global]\nwebhook-webhooks = a\n" + r.section("a", "second", "error") + job)
	assert.Equal(t, map[string]int{"/second": 2}, runAll(), "a changed webhook")

	reload("[global]\nwebhook-webhooks = a, b\n" + r.section("a", "second", "error") + r.section("b", "b", "error") + job)
	assert.Equal(t, map[string]int{"/second": 2, "/b": 2}, runAll(), "one more webhook")

	reload("[global]\n" + r.section("a", "second", "error") + job)
	assert.Empty(t, runAll(), "no global webhook")
}

// A job section keeps its definition when only the webhook it names is added.
func TestWebhookParity_ReloadAttachesWebhookNamedByJob(t *testing.T) {
	r := newWebhookReceiver(t)
	job := iniJob("ini", failingCommand) + "webhooks = a\n"
	cfg, reload := bootConfig(t, job)
	runRegistered(t, cfg, "ini")
	require.Empty(t, r.take())

	reload(job + r.section("a", "a", "error"))
	runRegistered(t, cfg, "ini")
	assert.Equal(t, map[string]int{"/a": 1}, r.take())
}

// An INI webhook replaces a label webhook of its name, as at boot.
func TestWebhookParity_ReloadedINIWebhookWinsOverLabel(t *testing.T) {
	r := newWebhookReceiver(t)
	job := iniJob("ini", failingCommand)
	cfg, reload := bootConfig(t, job, domain.Container{
		Name: "ofelia", State: domain.ContainerState{Running: true},
		Labels: map[string]string{
			"ofelia.enabled": "true", "ofelia.service": "true",
			"ofelia.webhook-webhooks": "a", "ofelia.webhook.a.url": r.url + "/label",
		},
	})
	runRegistered(t, cfg, "ini")
	require.Equal(t, map[string]int{"/label": 1}, r.take())

	reload("[global]\nwebhook-webhooks = a\n" + r.section("a", "ini", "error") + job)
	runRegistered(t, cfg, "ini")
	assert.Equal(t, map[string]int{"/ini": 1}, r.take())
}

// A reload replaces the middlewares of a registered job in one step while a run
// reads them; go test -race reports an unlocked access.
func TestWebhookParity_ReloadDuringRunDoesNotRace(t *testing.T) {
	r := newWebhookReceiver(t)
	job := iniJob("ini", failingCommand)
	cfg, reload := bootConfig(t, "[global]\nwebhook-webhooks = a\n"+r.section("a", "a", "skipped")+job)
	addAPIJob(t, cfg, "api", failingCommand)
	jobs := []core.Job{cfg.sh.GetAnyJob("api"), cfg.sh.GetAnyJob("ini")}
	var wg sync.WaitGroup
	incomplete := make([]int, len(jobs))
	reloaded := make(chan struct{})
	for i, job := range jobs {
		wg.Go(func() {
			for {
				select {
				case <-reloaded:
					return
				default:
				}
				if len(job.Middlewares()) != 1 {
					incomplete[i]++
				}
			}
		})
	}
	for i := range 50 {
		reload("[global]\nwebhook-webhooks = a\n" + r.section("a", fmt.Sprintf("p%d", i), "skipped") + job)
	}
	close(reloaded)
	wg.Wait()
	assert.Equal(t, []int{0, 0}, incomplete, "runs that would have missed the webhook")
}
