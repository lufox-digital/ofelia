// Copyright (c) 2026 Lufox Digital GmbH
// SPDX-License-Identifier: MIT

package cli

import (
	"bytes"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"net/http/httptest"
	"sync"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/netresearch/ofelia/core"
	"github.com/netresearch/ofelia/core/domain"
	"github.com/netresearch/ofelia/core/persist"
	"github.com/netresearch/ofelia/test"
)

// A notification the receiver did not accept is not a notification: the next
// failure is reported although the cooldown runs.
func TestWebhookCooldown_FailedDeliveryIsNotCounted(t *testing.T) {
	r := newWebhookReceiver(t)
	cfg, _ := bootConfig(t, "[global]\nwebhook-webhooks = a\nnotification-cooldown = 1h\n"+
		r.section("a", "a", "error")+"retry-count = 1\nretry-delay = 1ms\n"+iniJob("fails", failingCommand))

	r.answer(http.StatusInternalServerError)
	runRegistered(t, cfg, "fails")
	require.Equal(t, map[string]int{"/a": 2}, r.take())

	r.answer(http.StatusOK)
	runRegistered(t, cfg, "fails")
	assert.Equal(t, map[string]int{"/a": 1}, r.take(), "the failure nobody received is sent again")
	runRegistered(t, cfg, "fails")
	assert.Empty(t, r.take(), "the received one is not")
}

// runWithResult hands the middlewares of the registered job a run that ended
// with result.
func runWithResult(t *testing.T, cfg *Config, name string, result error) {
	t.Helper()
	job := cfg.sh.GetAnyJob(name)
	require.NotNil(t, job, name)
	e, err := core.NewExecution()
	require.NoError(t, err)
	ctx := core.NewContext(cfg.sh, job, e)
	ctx.Start()
	ctx.Stop(result)
	_ = ctx.Next()
}

// A successful run ends the cooldown, also for a webhook that does not report
// successes; otherwise the last message of a job that fails again would be the
// success. A skipped run ends nothing.
func TestWebhookCooldown_EndsWithSuccess(t *testing.T) {
	r := newWebhookReceiver(t)
	cfg, _ := bootConfig(t, "[global]\nwebhook-webhooks = a, b\nnotification-cooldown = 1h\n"+
		r.section("a", "a", "error")+r.section("b", "b", "always")+
		iniJob("flaps", succeedingCommand)+iniJob("other", succeedingCommand))
	errRun := errors.New("exit 1")

	runWithResult(t, cfg, "other", errRun)
	runWithResult(t, cfg, "flaps", errRun)
	require.Equal(t, map[string]int{"/a": 2, "/b": 2}, r.take())

	runWithResult(t, cfg, "flaps", core.ErrSkippedExecution)
	r.take()
	runWithResult(t, cfg, "flaps", errRun)
	require.Empty(t, r.take(), "still the same failure after a skipped run")

	runWithResult(t, cfg, "flaps", nil)
	require.Equal(t, map[string]int{"/b": 1}, r.take())
	runWithResult(t, cfg, "flaps", errRun)
	assert.Equal(t, map[string]int{"/a": 1, "/b": 1}, r.take(), "a failure after a success")

	runWithResult(t, cfg, "other", errRun)
	assert.Empty(t, r.take(), "the success of one job does not end the cooldown of another")
}

// One webhook that cannot be built is logged and left out; the others stay.
func TestWebhookReload_InvalidWebhookKeepsTheOthers(t *testing.T) {
	r := newWebhookReceiver(t)
	job := iniJob("ini", failingCommand) + "webhooks = b\n"
	valid := r.section("a", "a", "error") + r.section("b", "b", "error")
	cfg, reload := bootConfig(t, "[global]\nwebhook-webhooks = a\n"+valid+job)
	addAPIJob(t, cfg, "api", failingCommand)
	var logged bytes.Buffer
	cfg.logger = slog.New(slog.NewTextHandler(&logged, &slog.HandlerOptions{Level: slog.LevelError}))

	reload("[global]\nwebhook-webhooks = broken, remote, missing, a\nwebhook-allow-remote-presets = true\n" +
		"webhook-trusted-preset-sources = *\n" + valid + job +
		"[webhook \"broken\"]\npreset = no-such-preset\n[webhook \"remote\"]\npreset = " + r.url + "/preset.yaml\n")
	runRegistered(t, cfg, "ini")
	runRegistered(t, cfg, "api")
	hits := r.take()
	assert.Equal(t, 2, hits["/a"])
	assert.Equal(t, 1, hits["/b"])
	for _, name := range []string{"broken", "remote", "missing"} {
		assert.Contains(t, logged.String(), "webhook="+name)
	}
	assert.NotContains(t, logged.String(), "webhook=a")
}

// The webhooks of a job section are taken over by a reload. The job stays the
// registered one: it is not removed, and it keeps its pause.
func TestWebhookReload_TakesOverWebhooksOfAJob(t *testing.T) {
	r := newWebhookReceiver(t)
	base := r.section("a", "a", "error") + r.section("b", "b", "error") + iniJob("ini", failingCommand)
	cfg, reload := bootConfig(t, base)
	job := cfg.sh.GetAnyJob("ini")
	require.NoError(t, cfg.sh.DisableJob("ini"))

	for _, step := range []struct {
		setting string
		want    map[string]int
	}{
		{"", map[string]int{}},
		{"webhooks = a\n", map[string]int{"/a": 1}},
		{"webhooks = a, b\n", map[string]int{"/a": 1, "/b": 1}},
		{"webhooks = b\n", map[string]int{"/b": 1}},
		{"", map[string]int{}},
	} {
		reload(base + step.setting)
		runRegistered(t, cfg, "ini")
		assert.Equal(t, step.want, r.take(), "%q", step.setting)
	}
	assert.Same(t, job, cfg.sh.GetAnyJob("ini"))
	assert.True(t, cfg.sh.IsJobDisabled("ini"))
	assert.Empty(t, cfg.sh.GetRemovedJobs())
}

// daemonFor returns a daemon with a web server around a booted configuration.
func daemonFor(t *testing.T, cfg *Config) *DaemonCommand {
	t.Helper()
	c := newDaemonForPersistTest(t)
	c.config, c.scheduler = cfg, cfg.sh
	c.WebAddr = "127.0.0.1:0"
	c.shutdownManager = core.NewShutdownManager(c.Logger, time.Second)
	require.NoError(t, c.setupWebServer())
	return c
}

func request(c *DaemonCommand, method, path, body string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(method, path, bytes.NewBufferString(body))
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	c.webServer.HTTPServer().Handler.ServeHTTP(rec, req)
	return rec
}

// The web server encodes a job while a reload changes its webhooks; go test
// -race reports an unlocked access.
func TestWebhookReload_DoesNotRaceWithJobList(t *testing.T) {
	r := newWebhookReceiver(t)
	base := r.section("a", "a", "error") + iniJob("ini", failingCommand)
	cfg, reload := bootConfig(t, base)
	c := daemonFor(t, cfg)
	// Three requests per reload stay below the limit of 100 per minute, above
	// which a request does not reach the jobs.
	for i := range 20 {
		var wg sync.WaitGroup
		wg.Go(func() {
			for range 3 {
				assert.Equal(t, http.StatusOK, request(c, http.MethodGet, "/api/jobs", "").Code)
			}
		})
		if i%2 == 0 {
			reload(base + "webhooks = a\n")
		} else {
			reload(base)
		}
		wg.Wait()
	}
}

// A configured job that gets its name back carries the current webhooks, not
// the ones it had when an API job took the name.
func TestWebhookReload_JobRegisteredAgainHasCurrentWebhooks(t *testing.T) {
	r := newWebhookReceiver(t)
	job := iniJob("ini", failingCommand)
	cfg, reload := bootConfig(t, "[global]\nwebhook-webhooks = a\n"+r.section("a", "first", "error")+job)
	c := newDaemonForPersistTest(t)
	c.config, c.scheduler = cfg, cfg.sh
	api, err := cfg.BuildAPIJob("ini", persist.Job{Type: persist.JobTypeLocal, Schedule: "@hourly", Command: failingCommand})
	require.NoError(t, err)
	require.NoError(t, c.applyPersistedJob("ini", api))

	reload("[global]\nwebhook-webhooks = a\n" + r.section("a", "second", "error") + job)
	require.NoError(t, cfg.sh.RemoveJob(api))
	cfg.RegisterConfiguredJob("ini", false)
	runRegistered(t, cfg, "ini")
	assert.Equal(t, map[string]int{"/second": 1}, r.take())
}

// A reload that runs after an API or state file job was built and before it is
// registered does not leave the old webhook on it.
func TestWebhookReload_WhileAnAPIJobIsRegistered(t *testing.T) {
	r := newWebhookReceiver(t)
	global := "[global]\nwebhook-webhooks = a\n"
	cfg, reload := bootConfig(t, global+r.section("a", "p0", "error"))
	c := daemonFor(t, cfg)
	n := 0
	buildThenReload := func(name string, def persist.Job) (core.Job, error) {
		job, err := cfg.BuildAPIJob(name, def)
		n++
		reload(global + r.section("a", fmt.Sprintf("p%d", n), "error"))
		return job, err
	}
	c.webServer.SetJobBuilder(buildThenReload)
	body := fmt.Sprintf(`{"name":"api","schedule":"@hourly","command":%q}`, failingCommand)

	rec := request(c, http.MethodPost, "/api/jobs/create", body)
	require.Equal(t, http.StatusCreated, rec.Code, rec.Body.String())
	runRegistered(t, cfg, "api")
	assert.Equal(t, map[string]int{"/p1": 1}, r.take(), "create")

	rec = request(c, http.MethodPost, "/api/jobs/update", body)
	require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
	runRegistered(t, cfg, "api")
	assert.Equal(t, map[string]int{"/p2": 1}, r.take(), "update")

	restored, err := buildThenReload("restored", persist.Job{Type: persist.JobTypeLocal, Schedule: "@hourly", Command: failingCommand})
	require.NoError(t, err)
	require.NoError(t, c.applyPersistedJob("restored", restored))
	runRegistered(t, cfg, "restored")
	assert.Equal(t, map[string]int{"/p3": 1}, r.take(), "state file")
}

// A cooldown alone gives a job no notification middleware.
func TestNotificationCooldown_AttachesNothingByItself(t *testing.T) {
	cfg, _ := bootConfig(t, "[global]\nnotification-cooldown = 1h\n"+iniJob("ini", succeedingCommand))
	addAPIJob(t, cfg, "api", succeedingCommand)
	for _, name := range []string{"ini", "api"} {
		assert.Empty(t, cfg.sh.GetAnyJob(name).Middlewares(), name)
	}
}

// Globals from the labels of the service container survive an INI reload; a
// global that is removed from the file does not.
func TestWebhookReload_KeepsGlobalsFromLabels(t *testing.T) {
	r := newWebhookReceiver(t)
	service := func(labels map[string]string) []DockerContainerInfo {
		labels["ofelia.enabled"], labels["ofelia.service"] = "true", "true"
		return []DockerContainerInfo{{Name: "ofelia", State: domain.ContainerState{Running: true}, Labels: labels}}
	}
	selector := func() map[string]string {
		return map[string]string{
			"ofelia.webhook-webhooks": "a", "ofelia.webhook.a.url": r.url + "/a", "ofelia.notification-cooldown": "1h",
		}
	}
	job := iniJob("ini", failingCommand)
	booted := service(selector())[0]
	cfg, reload := bootConfig(t, "[global]\nsave-folder = /old\n"+job,
		domain.Container{Name: booted.Name, State: booted.State, Labels: booted.Labels})
	runRegistered(t, cfg, "ini")
	require.Equal(t, map[string]int{"/a": 1}, r.take())

	reload("[global]\nlog-level = error\n" + job + iniJob("new", failingCommand))
	runRegistered(t, cfg, "new")
	assert.Equal(t, map[string]int{"/a": 1}, r.take(), "after the boot labels")
	assert.Equal(t, time.Hour, cfg.Global.NotificationCooldown)
	assert.Empty(t, cfg.Global.SaveFolder, "removed from the file")

	cfg.dockerContainersUpdate(service(selector()))
	reload("[global]\n" + job + iniJob("newer", failingCommand))
	runRegistered(t, cfg, "newer")
	assert.Equal(t, map[string]int{"/a": 1}, r.take(), "after a container event")

	cfg.dockerContainersUpdate(service(map[string]string{}))
	reload(job + iniJob("newest", failingCommand))
	runRegistered(t, cfg, "newest")
	assert.Empty(t, r.take(), "the labels are gone")
	assert.Zero(t, cfg.Global.NotificationCooldown)
}

// Replacing the chain of a running job keeps the global middlewares that it
// takes from the scheduler.
func TestRebuildAllMiddlewares_KeepsSchedulerMiddlewares(t *testing.T) {
	job := iniJob("ini", succeedingCommand)
	cfg, reload := bootConfig(t, job)
	require.Empty(t, cfg.sh.GetAnyJob("ini").Middlewares())
	reload("[global]\nsave-folder = " + t.TempDir() + "\n" + job)
	assert.Equal(t, []string{"*middlewares.Save"}, middlewareTypes(cfg.sh.GetAnyJob("ini")))
}

// Expired entries leave the deduplicator without another failure, and one that
// is replaced leaves no routine behind: synctest fails if one still runs.
func TestInitNotificationDedup_CleansUpExpiredEntries(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		cfg := NewConfig(test.NewTestLogger())
		cfg.Global.NotificationCooldown = time.Minute
		cfg.initNotificationDedup()
		cfg.Global.NotificationCooldown = time.Hour
		cfg.initNotificationDedup()

		job := &LocalJobConfig{}
		job.Name = "fails"
		e, err := core.NewExecution()
		require.NoError(t, err)
		ctx := core.NewContext(core.NewScheduler(test.NewTestLogger()), job, e)
		ctx.Start()
		ctx.Stop(errors.New("exit 1"))
		require.True(t, cfg.notificationDedup.ShouldNotify(ctx))
		require.Equal(t, 1, cfg.notificationDedup.Len())

		time.Sleep(3 * time.Hour)
		synctest.Wait()
		assert.Zero(t, cfg.notificationDedup.Len())
		if cfg.stopDedupCleanup != nil {
			cfg.stopDedupCleanup()
		}
	})
}

// A mail that cannot be delivered does not start the cooldown, also with
// everything else a job with a cooldown carries: each failure is tried again.
func TestNotificationCooldown_UndeliveredMailIsTriedAgain(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	require.NoError(t, err)
	defer ln.Close()
	var attempts atomic.Int32
	go func() {
		for {
			conn, err := ln.Accept()
			if err != nil {
				return
			}
			attempts.Add(1)
			_ = conn.Close()
		}
	}()
	cfg, _ := bootConfig(t, "[global]\nnotification-cooldown = 1h\n"+iniJob("ini", failingCommand)+
		fmt.Sprintf("smtp-host = 127.0.0.1\nsmtp-port = %d\nemail-to = a@example.com\nemail-from = b@example.com\n",
			ln.Addr().(*net.TCPAddr).Port))
	for want := range int32(3) {
		runRegistered(t, cfg, "ini")
		assert.Equal(t, want+1, attempts.Load())
	}
}

// A run that ends while a reload changes the webhooks of its job writes the
// job to the save folder; go test -race reports an unlocked access.
func TestWebhookReload_DoesNotRaceWithSave(t *testing.T) {
	r := newWebhookReceiver(t)
	base := "[global]\nsave-folder = " + t.TempDir() + "\n" + r.section("a", "a", "skipped") + iniJob("ini", failingCommand)
	cfg, reload := bootConfig(t, base)
	reloaded := make(chan struct{})
	var wg sync.WaitGroup
	wg.Go(func() {
		for {
			select {
			case <-reloaded:
				return
			default:
				runRegistered(t, cfg, "ini")
			}
		}
	})
	for i := range 20 {
		if i%2 == 0 {
			reload(base + "webhooks = a\n")
		} else {
			reload(base)
		}
	}
	close(reloaded)
	wg.Wait()
}

// A webhook name without any webhook definition is reported like an unknown
// name among defined webhooks, at boot and on reload.
func TestWebhookNamedButNoneDefined_IsLogged(t *testing.T) {
	job := iniJob("ini", succeedingCommand)
	for name, body := range map[string]string{
		"job":    job + "webhooks = missing\n",
		"global": "[global]\nwebhook-webhooks = missing\n" + job,
	} {
		t.Run(name, func(t *testing.T) {
			var logged bytes.Buffer
			logger := slog.New(slog.NewTextHandler(&logged, &slog.HandlerOptions{Level: slog.LevelError}))
			requireLogged := func(when string) {
				t.Helper()
				assert.Contains(t, logged.String(), "webhook middleware attach failed", when)
				assert.Contains(t, logged.String(), "job=ini webhook=missing", when)
				logged.Reset()
			}

			cfg, reload := bootConfig(t, job)
			cfg.logger = logger
			reload(job)
			require.Empty(t, logged.String(), "nothing is named")
			reload(body)
			requireLogged("reload")

			booted, err := BuildFromString(body, logger)
			require.NoError(t, err)
			require.NoError(t, booted.InitializeApp())
			requireLogged("boot")
		})
	}
}
