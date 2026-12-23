// Copyright (c) 2026 Lufox Digital GmbH
// SPDX-License-Identifier: MIT

package cli

import (
	"context"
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
	config   *Config
}

func (f *reloadFixture) alert() string { return filepath.Join(f.dir, "alert") }

// content renders the configuration. dir is a hashed setting of a local job,
// so another one makes a reload replace the job.
func (f *reloadFixture) content(parent, parentDir, alertDir string) string {
	return "[job-local \"parent\"]\nschedule = @triggered\ncommand = " + parent + "\ndir = " + parentDir +
		"\non-failure = alert\n[job-local \"alert\"]\nschedule = @triggered\ncommand = touch " + f.alert() +
		"\ndir = " + alertDir + "\n[job-local \"dependent\"]\nschedule = @triggered\ncommand = touch " +
		filepath.Join(f.dir, "dependent") + "\ndepends-on = parent\n"
}

func newReloadFixture(t *testing.T, parent string) *reloadFixture {
	t.Helper()
	skipWithoutUnixTools(t)
	f := &reloadFixture{dir: t.TempDir()}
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
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			f := newReloadFixture(t, "false")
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
	f := newReloadFixture(t, "true")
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
	for _, remove := range []bool{false, true} {
		f := newReloadFixture(t, "sleep 30")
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
