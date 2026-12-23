// Copyright (c) 2026 Lufox Digital GmbH
// SPDX-License-Identifier: MIT

package cli

import (
	"bytes"
	"fmt"
	"log/slog"
	"net/http"
	"os"
	"reflect"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/netresearch/ofelia/core"
	"github.com/netresearch/ofelia/core/domain"
	"github.com/netresearch/ofelia/middlewares"
)

// jobSections has a job section of every kind that names no middleware
// setting.
var jobSections = map[string]string{
	jobExec:       "[job-exec \"job\"]\nschedule = @hourly\ncontainer = c1\ncommand = true\n",
	jobRun:        "[job-run \"job\"]\nschedule = @hourly\nimage = alpine\n",
	jobServiceRun: "[job-service-run \"job\"]\nschedule = @hourly\nimage = alpine\n",
	jobLocal:      "[job-local \"job\"]\nschedule = @hourly\ncommand = true\n",
	jobCompose:    "[job-compose \"job\"]\nschedule = @hourly\nservice = web\n",
}

// middlewareSetting is a key a job section can carry and a value for it.
type middlewareSetting struct {
	key, value string
	// config is the type of the middleware settings the key belongs to and
	// field its field there.
	config reflect.Type
	field  string
	want   any
}

// middlewareSettings lists every key of the mail, save and overlap settings.
// It reads them from the structs, so a new setting is tested without a change
// here.
func middlewareSettings(t *testing.T) []middlewareSetting {
	t.Helper()
	var settings []middlewareSetting
	for _, config := range []reflect.Type{
		reflect.TypeFor[middlewares.MailConfig](),
		reflect.TypeFor[middlewares.SaveConfig](),
		reflect.TypeFor[middlewares.OverlapConfig](),
	} {
		for field := range config.Fields() {
			key := field.Tag.Get("mapstructure")
			if !field.IsExported() || key == "-" {
				continue
			}
			s := middlewareSetting{key: key, config: config, field: field.Name}
			kind := field.Type
			if kind.Kind() == reflect.Pointer {
				kind = kind.Elem()
			}
			switch {
			case kind == reflect.TypeFor[time.Duration]():
				s.value, s.want = "5h", 5*time.Hour
			case kind.Kind() == reflect.String:
				s.value, s.want = "0700", "0700"
			case kind.Kind() == reflect.Int:
				s.value, s.want = "2525", 2525
			case kind.Kind() == reflect.Bool:
				s.value, s.want = "true", true
			default:
				t.Fatalf("no value for %s of type %s", key, kind)
			}
			settings = append(settings, s)
		}
	}
	return settings
}

// attached returns the value the middleware of job uses for s, or nil if the
// job has no such middleware.
func (s middlewareSetting) attached(job core.Job) any {
	for _, m := range job.Middlewares() {
		config := reflect.ValueOf(m).Elem().FieldByName(s.config.Name())
		if !config.IsValid() {
			continue
		}
		v := config.FieldByName(s.field)
		if v.Kind() == reflect.Pointer {
			if v.IsNil() {
				return nil
			}
			v = v.Elem()
		}
		if v.Kind() == reflect.String {
			return v.String()
		}
		return v.Interface()
	}
	return nil
}

// A reload applies every middleware setting of a job when it is set, and when
// it is removed again. The job stays the registered one, so it keeps its
// history, and it keeps its pause.
func TestReload_AppliesEveryMiddlewareSettingOfAJob(t *testing.T) {
	for kind, section := range jobSections {
		t.Run(kind, func(t *testing.T) {
			// Mail and save need a target to be attached at all.
			base := section + "email-to = a@example.com\nsave-folder = /srv/a\n"
			cfg, reload := bootConfig(t, base)
			job := cfg.sh.GetAnyJob("job")
			require.NotNil(t, job)
			require.NoError(t, cfg.sh.DisableJob("job"))

			for _, s := range middlewareSettings(t) {
				before := s.attached(job)
				require.NotEqual(t, s.want, before, s.key)
				changed := base + s.key + " = " + s.value + "\n"
				switch s.key {
				case "email-to", "save-folder":
					changed = section
					for line := range strings.Lines(strings.TrimPrefix(base, section)) {
						if strings.HasPrefix(line, s.key) {
							line = s.key + " = " + s.value + "\n"
						}
						changed += line
					}
				}
				reload(changed)
				assert.Equal(t, s.want, s.attached(cfg.sh.GetAnyJob("job")), "%s is set", s.key)
				reload(base)
				assert.Equal(t, before, s.attached(cfg.sh.GetAnyJob("job")), "%s is removed", s.key)
			}
			assert.Same(t, job, cfg.sh.GetAnyJob("job"), "the job was replaced")
			assert.True(t, cfg.sh.IsJobDisabled("job"), "the job lost its pause")
			assert.Empty(t, cfg.sh.GetRemovedJobs())
		})
	}
}

// A reload without a change leaves the job and its middlewares alone. The
// mail subject is parsed when the middleware is built and the deduplicator is
// added by the daemon; neither is a change of the file.
func TestReload_UnchangedMiddlewareSettingsKeepTheChain(t *testing.T) {
	for kind, section := range jobSections {
		t.Run(kind, func(t *testing.T) {
			body := "[global]\nnotification-cooldown = 1h\nsmtp-host = smtp.example.com\nmail-only-on-error = true\n" + section +
				"email-to = a@example.com\nemail-subject = {{.Job.GetName}}\nmail-output-in-body = 5\n" +
				"save-folder = /srv/a\nsave-only-on-error = true\nno-overlap = true\n"
			cfg, reload := bootConfig(t, body)
			job := cfg.sh.GetAnyJob("job")
			require.NotNil(t, job)
			chain := job.Middlewares()
			require.Len(t, chain, 3)

			reload(body)
			assert.Same(t, job, cfg.sh.GetAnyJob("job"))
			after := job.Middlewares()
			require.Len(t, after, len(chain))
			for i := range chain {
				assert.Same(t, chain[i], after[i], "%T was built again", chain[i])
			}
		})
	}
}

// A job inherits an empty setting from [global], also when [global] changes.
func TestReload_ChangedGlobalMailSettingReachesTheJob(t *testing.T) {
	job := jobSections[jobLocal] + "email-to = a@example.com\n"
	cfg, reload := bootConfig(t, "[global]\nsmtp-host = old.example.com\n"+job)
	host := middlewareSetting{config: reflect.TypeFor[middlewares.MailConfig](), field: "SMTPHost"}
	require.Equal(t, "old.example.com", host.attached(cfg.sh.GetAnyJob("job")))
	registered := cfg.sh.GetAnyJob("job")

	reload("[global]\nsmtp-host = new.example.com\n" + job)
	assert.Equal(t, "new.example.com", host.attached(cfg.sh.GetAnyJob("job")))
	reload(job)
	assert.Empty(t, host.attached(cfg.sh.GetAnyJob("job")))
	assert.Same(t, registered, cfg.sh.GetAnyJob("job"))
}

// The jobs of a Compose project that a reload rejects are kept, and follow the
// changes of [global] like every other job, while it is rejected and after it
// loads again.
func TestReload_GlobalMailSettingReachesTheKeptJobsOfARejectedProject(t *testing.T) {
	composePath := writeFile(t, t.TempDir(), "compose.yaml", shopCompose)
	body := func(global string) string {
		return "[global]\nemail-to = a@example.com\n" + global + "[compose-project \"shop\"]\nfile = " + composePath + "\n"
	}
	writeCompose := func(content string) {
		require.NoError(t, os.WriteFile(composePath, []byte(content), 0o600))
	}
	cfg, reload := bootConfig(t, body("smtp-host = old.example.com\n"))
	job := cfg.sh.GetAnyJob("shop.backup")
	require.NotNil(t, job)
	require.NoError(t, cfg.sh.DisableJob("shop.backup"))
	host := middlewareSetting{config: reflect.TypeFor[middlewares.MailConfig](), field: "SMTPHost"}
	port := middlewareSetting{config: reflect.TypeFor[middlewares.MailConfig](), field: "SMTPPort"}
	folder := middlewareSetting{config: reflect.TypeFor[middlewares.SaveConfig](), field: "SaveFolder"}
	overlap := middlewareSetting{config: reflect.TypeFor[middlewares.OverlapConfig](), field: "NoOverlap"}
	require.Equal(t, true, overlap.attached(job), "concurrency: forbid")

	changed := body("smtp-host = new.example.com\nsmtp-port = 2525\nsave-folder = /srv/a\n")
	for _, step := range []struct{ name, compose string }{
		{"rejected", "jobs: ["}, {"loads again", shopCompose},
	} {
		writeCompose(step.compose)
		reload(changed)
		require.Equal(t, step.name == "rejected", cfg.composeRejected["shop"], step.name)
		assert.Equal(t, 2525, port.attached(job), step.name)
		assert.Equal(t, "new.example.com", host.attached(job), step.name)
		assert.Equal(t, "/srv/a", folder.attached(job), step.name)
		assert.Equal(t, true, overlap.attached(job), step.name)

		chain := job.Middlewares()
		reload(changed)
		require.Len(t, job.Middlewares(), len(chain), step.name)
		for i := range chain {
			assert.Same(t, chain[i], job.Middlewares()[i], "%s: %T was built again", step.name, chain[i])
		}
	}
	assert.Same(t, job, cfg.sh.GetAnyJob("shop.backup"), "the job was replaced")
	assert.True(t, cfg.sh.IsJobDisabled("shop.backup"), "the job lost its pause")
}

// The labels of a container are read again on every container event and follow
// the same rules as the INI file.
func TestLabelReload_AppliesMiddlewareSettingsOfAJob(t *testing.T) {
	container := func(settings map[string]string) []DockerContainerInfo {
		labels := map[string]string{
			"ofelia.enabled":                 "true",
			"ofelia.job-exec.job.schedule":   "@hourly",
			"ofelia.job-exec.job.command":    "true",
			"ofelia.job-exec.job.email-to":   "a@example.com",
			"ofelia.job-exec.job.no-overlap": "false",
		}
		for key, value := range settings {
			labels["ofelia.job-exec.job."+key] = value
		}
		return []DockerContainerInfo{{Name: "app", State: domain.ContainerState{Running: true}, Labels: labels}}
	}
	booted := container(nil)[0]
	cfg, _ := bootConfig(t, "", domain.Container{Name: booted.Name, State: booted.State, Labels: booted.Labels})
	job := cfg.sh.GetAnyJob("app.job")
	require.NotNil(t, job)
	require.NoError(t, cfg.sh.DisableJob("app.job"))

	for _, s := range middlewareSettings(t) {
		if s.config == reflect.TypeFor[middlewares.SaveConfig]() && s.key != "save-folder" {
			continue // without a folder no save middleware is attached
		}
		before := s.attached(job)
		cfg.dockerContainersUpdate(container(map[string]string{s.key: s.value}))
		assert.Equal(t, s.want, s.attached(cfg.sh.GetAnyJob("app.job")), "%s is set", s.key)
		cfg.dockerContainersUpdate(container(nil))
		assert.Equal(t, before, s.attached(cfg.sh.GetAnyJob("app.job")), "%s is removed", s.key)
	}

	chain := job.Middlewares()
	cfg.dockerContainersUpdate(container(nil))
	require.Len(t, job.Middlewares(), len(chain))
	for i := range chain {
		assert.Same(t, chain[i], job.Middlewares()[i], "%T was built again", chain[i])
	}
	assert.Same(t, job, cfg.sh.GetAnyJob("app.job"), "the job was replaced")
	assert.True(t, cfg.sh.IsJobDisabled("app.job"), "the job lost its pause")
}

// A changed password is applied and appears neither in the log nor in the
// answers of the web API.
func TestReload_ChangedPasswordIsNotShown(t *testing.T) {
	base := jobSections[jobLocal] + "email-to = a@example.com\nsmtp-user = "
	cfg, reload := bootConfig(t, base+"user-one\nsmtp-password = secret-one\n")
	var logged bytes.Buffer
	cfg.logger = slog.New(slog.NewTextHandler(&logged, &slog.HandlerOptions{Level: slog.LevelDebug}))
	c := daemonFor(t, cfg)

	reload(base + "user-two\nsmtp-password = secret-two\n")
	password := middlewareSetting{config: reflect.TypeFor[middlewares.MailConfig](), field: "SMTPPassword"}
	require.Equal(t, "secret-two", password.attached(cfg.sh.GetAnyJob("job")))

	shown := logged.String()
	for _, path := range []string{"/api/jobs", "/api/config"} {
		rec := request(c, http.MethodGet, path, "")
		require.Equal(t, http.StatusOK, rec.Code, path)
		shown += rec.Body.String()
	}
	require.Contains(t, shown, "a@example.com", "the answers show the job")
	for _, secret := range []string{"secret-one", "secret-two", "user-one", "user-two"} {
		assert.NotContains(t, shown, secret)
	}
}

// The web server and a run that ends encode a job while a reload changes its
// settings; go test -race reports an unlocked access.
func TestReload_MiddlewareSettingsDoNotRaceWithReaders(t *testing.T) {
	base := "[global]\nsave-folder = " + t.TempDir() + "\n" + jobSections[jobLocal]
	cfg, reload := bootConfig(t, base)
	c := daemonFor(t, cfg)
	reloaded := make(chan struct{})
	var wg sync.WaitGroup
	wg.Go(func() {
		for {
			select {
			case <-reloaded:
				return
			default:
				runRegistered(t, cfg, "job")
			}
		}
	})
	for i := range 20 {
		assert.Equal(t, http.StatusOK, request(c, http.MethodGet, "/api/jobs", "").Code)
		reload(base + fmt.Sprintf("save-mode = 06%d0\nno-overlap = %t\nsmtp-port = %d\n", i%4, i%2 == 0, 25+i))
	}
	close(reloaded)
	wg.Wait()
}
