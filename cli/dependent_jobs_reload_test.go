// Copyright (c) 2026 Lufox Digital GmbH
// SPDX-License-Identifier: MIT

package cli

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/netresearch/ofelia/core"
	"github.com/netresearch/ofelia/core/domain"
	"github.com/netresearch/ofelia/test"
)

func skipWithoutUnixTools(t *testing.T) {
	t.Helper()
	if runtime.GOOS == "windows" {
		t.Skip("the jobs run Unix commands")
	}
}

// startScheduler starts the scheduler of c and stops it with the test.
func startScheduler(t *testing.T, c *Config) {
	t.Helper()
	require.NoError(t, c.sh.Start())
	t.Cleanup(func() { _ = c.sh.StopWithTimeout(5 * time.Second) })
}

func fileExists(p string) bool {
	_, err := os.Stat(p)
	return err == nil
}

// reloadFixture is a failing job whose on-failure job creates the file alert.
type reloadFixture struct {
	dir, ini string
	// shared adds a second job that names the on-failure job.
	shared bool
	config *Config
}

func (f *reloadFixture) alert() string { return filepath.Join(f.dir, "alert") }

// content renders the configuration. dir is a hashed setting of a local job,
// so another one makes a reload replace the job.
func (f *reloadFixture) content(parent, parentDir, alertDir string) string {
	other := ""
	if f.shared {
		other = "[job-local \"other\"]\nschedule = @triggered\ncommand = true\non-failure = alert\n"
	}
	return other + "[job-local \"parent\"]\nschedule = @triggered\ncommand = " + parent + "\ndir = " + parentDir +
		"\non-failure = alert\n[job-local \"alert\"]\nschedule = @triggered\ncommand = touch " + f.alert() +
		"\ndir = " + alertDir + "\n[job-local \"dependent\"]\nschedule = @triggered\ncommand = touch " +
		filepath.Join(f.dir, "dependent") + "\ndepends-on = parent\n"
}

func newReloadFixture(t *testing.T, parent string, shared bool) *reloadFixture {
	t.Helper()
	skipWithoutUnixTools(t)
	f := &reloadFixture{dir: t.TempDir(), shared: shared}
	f.ini = writeFile(t, f.dir, "ofelia.ini", f.content(parent, "/", "/"))
	f.config = prepareReload(t, f.ini)
	for name, j := range f.config.LocalJobs {
		require.NoError(t, f.config.assembleJob(name, j))
		require.NoError(t, f.config.sh.AddJob(j))
	}
	startScheduler(t, f.config)
	return f
}

func (f *reloadFixture) reload(t *testing.T, content string) {
	t.Helper()
	touchFile(t, f.ini, content, time.Minute)
	require.NoError(t, f.config.iniConfigUpdate())
}

// A reload that replaces a job, on either end of the link, keeps the links.
func TestReload_KeepsDependentJobs(t *testing.T) {
	t.Parallel()
	tests := []struct{ name, parent, parentDir, alertDir, want string }{
		{"the failing job changed", "false", "/tmp", "/", "alert"},
		{"the on-failure job changed", "false", "/", "/tmp", "alert"},
		{"both changed", "false", "/tmp", "/tmp", "alert"},
		{"the parent of a depends-on changed", "true", "/tmp", "/", "dependent"},
	}
	for i := range 2 * len(tests) {
		tt, shared := tests[i/2], i%2 == 1
		t.Run(fmt.Sprintf("%s, shared=%t", tt.name, shared), func(t *testing.T) {
			t.Parallel()
			f := newReloadFixture(t, "false", shared)
			old := f.config.sh.GetAnyJob("parent")
			f.reload(t, f.content(tt.parent, tt.parentDir, tt.alertDir))
			assert.Equal(t, tt.parentDir != "/", old != f.config.sh.GetAnyJob("parent"), "the job was replaced")

			require.NoError(t, f.config.sh.RunJob(context.Background(), "parent"))
			require.Eventually(t, func() bool { return fileExists(filepath.Join(f.dir, tt.want)) }, 5*time.Second, 10*time.Millisecond)
			assert.Equal(t, tt.want == "alert", fileExists(f.alert()))
		})
	}
}

// A job that a reload adds is linked as well, a run-on-startup job before its
// first run.
func TestReload_LinksAddedJobs(t *testing.T) {
	t.Parallel()
	f := newReloadFixture(t, "true", false)
	added := filepath.Join(f.dir, "added")
	f.reload(t, f.content("true", "/", "/")+"[job-local \"new\"]\nschedule = @triggered\nrun-on-startup = true\n"+
		"command = false\non-failure = new-alert\n[job-local \"new-alert\"]\nschedule = @triggered\ncommand = touch "+added+"\n")
	// Jobs are added in no fixed order, so the first run may come before the
	// alert job exists; a later run is linked in any case.
	require.NoError(t, f.config.sh.RunJob(context.Background(), "new"))
	require.Eventually(t, func() bool { return fileExists(added) }, 5*time.Second, 10*time.Millisecond)
}

// A reload that replaces or removes a running job cancels the run, which starts
// no dependent job.
func TestReload_CanceledRunStartsNoDependentJob(t *testing.T) {
	t.Parallel()
	for i := range 4 {
		remove, shared := i/2 == 1, i%2 == 1
		f := newReloadFixture(t, "sleep 30", shared)
		parent := f.config.sh.GetAnyJob("parent")
		require.NoError(t, f.config.sh.RunJob(context.Background(), "parent"))
		require.Eventually(t, func() bool { return parent.Running() == 1 }, 5*time.Second, time.Millisecond)

		if remove {
			f.reload(t, "[job-local \"alert\"]\nschedule = @triggered\ndir = /\ncommand = touch "+f.alert()+"\n")
		} else {
			f.reload(t, f.content("sleep 30", "/tmp", "/"))
		}
		last := parent.(interface{ GetLastRun() *core.Execution })
		require.Eventually(t, func() bool { return last.GetLastRun() != nil }, 5*time.Second, time.Millisecond)
		assert.True(t, last.GetLastRun().Failed)
		require.Never(t, func() bool { return fileExists(f.alert()) }, 300*time.Millisecond, 20*time.Millisecond)
	}
}

// The same holds for jobs from container labels.
func TestLabelReload_KeepsDependentJobs(t *testing.T) {
	t.Parallel()
	skipWithoutUnixTools(t)
	alert := filepath.Join(t.TempDir(), "alert")
	cfg := NewConfig(test.NewTestLogger())
	cfg.Global.AllowHostJobsFromLabels = true
	cfg.dockerHandler = &DockerHandler{}
	cfg.sh = core.NewScheduler(test.NewTestLogger())
	cfg.buildSchedulerMiddlewares(cfg.sh)
	containers := func(dir string) []DockerContainerInfo {
		return []DockerContainerInfo{{
			Name:  "ofelia",
			State: domain.ContainerState{Running: true},
			Labels: map[string]string{
				requiredLabel: "true",
				serviceLabel:  "true",
				labelPrefix + ".job-local.parent.schedule":   "@triggered",
				labelPrefix + ".job-local.parent.command":    "false",
				labelPrefix + ".job-local.parent.dir":        dir,
				labelPrefix + ".job-local.parent.on-failure": "alert",
				labelPrefix + ".job-local.alert.schedule":    "@triggered",
				labelPrefix + ".job-local.alert.command":     "touch " + alert,
			},
		}}
	}
	cfg.dockerContainersUpdate(containers("/"))
	startScheduler(t, cfg)
	old := cfg.sh.GetAnyJob("parent")
	cfg.dockerContainersUpdate(containers("/tmp"))
	require.NotSame(t, old, cfg.sh.GetAnyJob("parent"), "the job was replaced")

	require.NoError(t, cfg.sh.RunJob(context.Background(), "parent"))
	require.Eventually(t, func() bool { return fileExists(alert) }, 5*time.Second, 10*time.Millisecond)
}

// A run finds its on-failure job by name when it ends, so a job that a reload
// replaced in the meantime starts.
func TestReload_ReplacedOnFailureJobStartsAfterARunInProgress(t *testing.T) {
	t.Parallel()
	for _, shared := range []bool{false, true} {
		f := newReloadFixture(t, "false", shared)
		wait := filepath.Join(f.dir, "end")
		parent := "sh -c \"while [ ! -e " + wait + " ]; do sleep 0.05; done; false\""
		f.reload(t, f.content(parent, "/", "/"))
		running := f.config.sh.GetAnyJob("parent")
		require.NoError(t, f.config.sh.RunJob(context.Background(), "parent"))
		require.Eventually(t, func() bool { return running.Running() == 1 }, 5*time.Second, time.Millisecond)

		old := f.config.sh.GetAnyJob("alert")
		touchFile(t, f.ini, f.content(parent, "/", "/tmp"), 2*time.Minute)
		require.NoError(t, f.config.iniConfigUpdate())
		require.NotSame(t, old, f.config.sh.GetAnyJob("alert"), "the job was replaced")
		require.NoError(t, os.WriteFile(wait, nil, 0o600))
		require.Eventually(t, func() bool { return fileExists(f.alert()) }, 5*time.Second, 10*time.Millisecond, "shared=%t", shared)
	}
}

// Two jobs that fail together start a no-overlap job twice. The second start is
// a skipped run in the history, and the log names a job behind it.
func TestSharedOnFailureJob_WithNoOverlap(t *testing.T) {
	t.Parallel()
	skipWithoutUnixTools(t)
	logger, handler := test.NewTestLoggerWithHandler()
	release := filepath.Join(t.TempDir(), "release")
	c, err := BuildFromString("[job-local \"a\"]\nschedule = @triggered\ncommand = false\non-failure = alert\n"+
		"[job-local \"b\"]\nschedule = @triggered\ncommand = false\non-failure = alert\n"+
		"[job-local \"alert\"]\nschedule = @triggered\nno-overlap = true\n"+
		"command = sh -c \"while [ ! -e "+release+" ]; do sleep 0.05; done\"\n", logger)
	require.NoError(t, err)
	c.dockerHandler = &DockerHandler{}
	c.sh = core.NewScheduler(logger)
	c.buildSchedulerMiddlewares(c.sh)
	c.registerAllJobs()
	startScheduler(t, c)
	t.Cleanup(func() { _ = os.WriteFile(release, nil, 0o600) })

	alert := c.LocalJobs["alert"]
	require.NoError(t, c.sh.RunJob(context.Background(), "a"))
	require.Eventually(t, func() bool { return alert.Running() == 1 }, 30*time.Second, time.Millisecond)
	require.NoError(t, c.sh.RunJob(context.Background(), "b"))
	require.Eventually(t, func() bool { return handler.HasWarning("a run that another job started was skipped") }, 30*time.Second, time.Millisecond)
	require.Len(t, alert.GetHistory(), 1)
	assert.True(t, alert.GetHistory()[0].Skipped)

	require.NoError(t, os.WriteFile(release, nil, 0o600))
	require.Eventually(t, func() bool { return len(alert.GetHistory()) == 2 }, 30*time.Second, time.Millisecond)
	assert.False(t, alert.GetHistory()[1].Skipped)
}

// A job that a reload adds and that names an on-failure job which another job
// names already takes nothing away from that other job.
func TestReload_OnFailureJobSharedLater(t *testing.T) {
	t.Parallel()
	f := newReloadFixture(t, "false", false)
	f.shared = true
	f.reload(t, f.content("false", "/", "/"))
	require.NotNil(t, f.config.sh.GetAnyJob("other"))
	require.NoError(t, f.config.sh.RunJob(context.Background(), "parent"))
	require.Eventually(t, func() bool { return fileExists(f.alert()) }, 5*time.Second, 10*time.Millisecond)
}

// A container label that closes a circle with links of the INI file loses its
// own link, whatever the names are: at the start, while Ofelia runs and after a
// reload.
func TestCircle_LabelLosesItsOwnLink(t *testing.T) {
	t.Parallel()
	skipWithoutUnixTools(t)
	for i := range 6 {
		label, parent := "a-label", "z-parent"
		if i%2 == 1 {
			label, parent = "z-label", "a-parent"
		}
		when := []string{"start", "runtime", "reload"}[i/2]
		t.Run(when+" "+label, func(t *testing.T) {
			t.Parallel()
			f := &reloadFixture{dir: t.TempDir()}
			content := func(dir string) string {
				return "[global]\nallow-host-jobs-from-labels = true\n[job-local \"" + parent + "\"]\nschedule = @triggered\ncommand = false\ndir = " +
					dir + "\non-failure = m-alert\n[job-local \"m-alert\"]\nschedule = @triggered\ncommand = touch " + f.alert() + "\n"
			}
			f.ini = writeFile(t, f.dir, "ofelia.ini", content("/"))
			f.config = prepareReload(t, f.ini)
			f.config.registerAllJobs()
			labels := func() {
				f.config.dockerContainersUpdate([]DockerContainerInfo{{
					Name: "other", State: domain.ContainerState{Running: true}, Labels: map[string]string{
						requiredLabel: "true",
						serviceLabel:  "true",
						labelPrefix + ".job-local." + label + ".schedule":   "@triggered",
						labelPrefix + ".job-local." + label + ".command":    "true",
						labelPrefix + ".job-local." + label + ".depends-on": "m-alert",
						labelPrefix + ".job-local." + label + ".on-success": parent,
					},
				}})
				require.Len(t, f.config.LocalJobs, 3)
			}
			if when == "start" {
				labels()
			}
			startScheduler(t, f.config)
			if when != "start" {
				labels()
			}
			if when == "reload" {
				old := f.config.sh.GetAnyJob(parent)
				f.reload(t, content("/tmp"))
				require.NotSame(t, old, f.config.sh.GetAnyJob(parent), "the job was replaced")
			}
			require.NoError(t, f.config.sh.RunJob(context.Background(), parent))
			require.Eventually(t, func() bool { return fileExists(f.alert()) }, 3*time.Second, 10*time.Millisecond)
		})
	}
}

// A container label that names a job of the INI file adds starts of that job. It
// does not take the job out of a chain that another job waits for.
func TestLabelLink_KeepsTheChainOfTheINIFile(t *testing.T) {
	t.Parallel()
	skipWithoutUnixTools(t)
	f := &reloadFixture{dir: t.TempDir()}
	job := func(name, rest string) string {
		return "[job-local \"" + name + "\"]\nschedule = @triggered\ncommand = touch " + filepath.Join(f.dir, name) + "\n" + rest
	}
	f.ini = writeFile(t, f.dir, "ofelia.ini", "[global]\nallow-host-jobs-from-labels = true\n"+
		job("first", "on-success = b\non-success = c\n")+job("b", "")+job("c", "")+job("last", "depends-on = b\ndepends-on = c\n"))
	f.config = prepareReload(t, f.ini)
	f.config.registerAllJobs()
	startScheduler(t, f.config)
	f.config.dockerContainersUpdate([]DockerContainerInfo{{
		Name: "other", State: domain.ContainerState{Running: true}, Labels: map[string]string{
			requiredLabel: "true",
			serviceLabel:  "true",
			labelPrefix + ".job-local.a-label.schedule":   "@triggered",
			labelPrefix + ".job-local.a-label.command":    "true",
			labelPrefix + ".job-local.a-label.on-success": "b",
		},
	}})
	require.Len(t, f.config.LocalJobs, 5)
	require.NoError(t, f.config.sh.RunJob(context.Background(), "first"))
	require.Eventually(t, func() bool { return fileExists(filepath.Join(f.dir, "last")) }, 3*time.Second, 10*time.Millisecond)
}
