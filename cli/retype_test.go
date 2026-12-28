// Copyright (c) 2026 Lufox Digital GmbH
// SPDX-License-Identifier: MIT

package cli

import (
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/netresearch/ofelia/core"
	"github.com/netresearch/ofelia/core/domain"
	"github.com/netresearch/ofelia/middlewares"
	"github.com/netresearch/ofelia/test"
)

// retypeSections has one valid definition of the job greet for each kind.
var retypeSections = map[string]string{
	jobExec:       "[job-exec \"greet\"]\nschedule = @hourly\ncontainer = box\ncommand = true\n",
	jobRun:        "[job-run \"greet\"]\nschedule = @hourly\nimage = alpine\ncommand = true\n",
	jobLocal:      "[job-local \"greet\"]\nschedule = @hourly\ncommand = true\n",
	jobServiceRun: "[job-service-run \"greet\"]\nschedule = @hourly\nimage = alpine\ncommand = true\n",
	jobCompose:    "[job-compose \"greet\"]\nschedule = @hourly\nservice = app\ncommand = true\n",
}

// kindOf returns the kind of the job as its config section names it.
func kindOf(j core.Job) string {
	switch j.(type) {
	case *ExecJobConfig:
		return jobExec
	case *RunJobConfig:
		return jobRun
	case *LocalJobConfig:
		return jobLocal
	case *RunServiceConfig:
		return jobServiceRun
	case *ComposeJobConfig:
		return jobCompose
	default:
		return "none"
	}
}

// configuredKinds returns the kinds under which c has a job called name.
func configuredKinds(c *Config, name string) []string {
	var kinds []string
	for _, kind := range c.jobKinds() {
		if j, ok := kind.get(name); ok {
			kinds = append(kinds, kindOf(j))
		}
	}
	return kinds
}

// retypeConfig is a config whose file a test can change and reload.
type retypeConfig struct {
	*Config
	t    *testing.T
	logs *test.Handler
	path string
	at   time.Time
}

func newRetypeConfig(t *testing.T, body string) *retypeConfig {
	t.Helper()
	path := filepath.Join(t.TempDir(), "ofelia.ini")
	require.NoError(t, os.WriteFile(path, []byte(body), 0o600))
	logger, logs := test.NewTestLoggerWithHandler()
	c, err := BuildFromFile(path, logger)
	require.NoError(t, err)
	c.dockerHandler = &DockerHandler{}
	c.sh = core.NewScheduler(logger)
	c.registerAllJobs()
	return &retypeConfig{Config: c, t: t, logs: logs, path: path, at: time.Now()}
}

func (r *retypeConfig) reload(body string) {
	r.t.Helper()
	require.NoError(r.t, os.WriteFile(r.path, []byte(body), 0o600))
	r.at = r.at.Add(time.Minute)
	require.NoError(r.t, os.Chtimes(r.path, r.at, r.at))
	require.NoError(r.t, r.iniConfigUpdate())
}

// labelJob returns a container whose labels define the job greet.
func labelJob(kind, schedule string, settings map[string]string) []DockerContainerInfo {
	labels := map[string]string{requiredLabel: "true", serviceLabel: "true", "ofelia." + kind + ".greet.schedule": schedule}
	for key, value := range settings {
		labels["ofelia."+kind+".greet."+key] = value
	}
	return []DockerContainerInfo{{Name: "svc", State: domain.ContainerState{Running: true}, Labels: labels}}
}

// A reload that changes the kind of a job replaces the job, whichever kind
// comes first (#1103), and keeps its pause.
func TestReload_ChangedJobKind(t *testing.T) {
	t.Parallel()
	for from, before := range retypeSections {
		for to, after := range retypeSections {
			if from == to {
				continue
			}
			for _, paused := range []bool{false, true} {
				name := from + " to " + to
				if paused {
					name += ", paused"
				}
				t.Run(name, func(t *testing.T) {
					t.Parallel()
					c := newRetypeConfig(t, before)
					require.Equal(t, from, kindOf(c.sh.GetAnyJob("greet")))
					if paused {
						require.NoError(t, c.sh.DisableJob("greet"))
					}

					c.reload(after)

					assert.Equal(t, to, kindOf(c.sh.GetAnyJob("greet")))
					assert.Equal(t, []string{to}, configuredKinds(c.Config, "greet"))
					assert.Equal(t, paused, c.sh.IsJobDisabled("greet"))
					assert.Empty(t, c.sh.GetUnschedulableJobs())

					// The next reload compares with the new job.
					c.reload(strings.Replace(after, "command = true", "command = false", 1))
					assert.Equal(t, to, kindOf(c.sh.GetAnyJob("greet")))
					assert.Equal(t, "false", c.sh.GetAnyJob("greet").GetCommand())
					c.reload("[global]\n")
					assert.Nil(t, c.sh.GetAnyJob("greet"))
					assert.Empty(t, configuredKinds(c.Config, "greet"))
				})
			}
		}
	}
}

// If the job of the new kind is refused, the old job stays, as it does after a
// refused change within one kind.
func TestReload_RefusedJobKindKeepsJob(t *testing.T) {
	t.Parallel()
	for name, refused := range map[string]string{
		"definition": "[job-exec \"greet\"]\nschedule = @hourly\ncommand = true\n",
		"schedule":   "[job-exec \"greet\"]\nschedule = nonsense\ncontainer = box\ncommand = true\n",
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			for _, from := range []string{jobRun, jobLocal, jobServiceRun, jobCompose} {
				c := newRetypeConfig(t, retypeSections[from])
				job := c.sh.GetAnyJob("greet")

				for range 2 {
					c.reload(refused)
					assert.Same(t, job, c.sh.GetAnyJob("greet"), "%s job", from)
					assert.Equal(t, []string{from}, configuredKinds(c.Config, "greet"))
					assert.Contains(t, c.sh.GetUnschedulableJobs(), "greet", "the health check does not report it")
				}
				assert.Positive(t, c.logs.ErrorCount())

				// The old definition again settles the report.
				c.reload(retypeSections[from])
				assert.Same(t, job, c.sh.GetAnyJob("greet"))
				assert.Empty(t, c.sh.GetUnschedulableJobs())

				// A correct definition replaces the job.
				c.reload(refused)
				c.reload(retypeSections[jobExec])
				assert.Equal(t, jobExec, kindOf(c.sh.GetAnyJob("greet")))
				assert.Empty(t, c.sh.GetUnschedulableJobs())

				// Without a definition, the job goes, also after a refusal.
				c.reload("[job-run \"greet\"]\nschedule = nonsense\nimage = alpine\n")
				require.Equal(t, jobExec, kindOf(c.sh.GetAnyJob("greet")))
				c.reload("[global]\n")
				assert.Nil(t, c.sh.GetAnyJob("greet"))
				assert.Empty(t, c.sh.GetUnschedulableJobs())
			}
		})
	}
}

// A job from the web API that holds the name keeps it, and the config follows
// the file.
func TestReload_ChangedJobKindUnderAPIJob(t *testing.T) {
	t.Parallel()
	c := newRetypeConfig(t, "[global]\n")
	api := &core.LocalJob{BareJob: core.BareJob{Name: "greet", Schedule: "@daily", Command: "true"}}
	require.NoError(t, c.sh.AddJob(api))
	c.reload(retypeSections[jobLocal])
	require.Equal(t, []string{jobLocal}, configuredKinds(c.Config, "greet"))

	c.reload(retypeSections[jobExec])

	assert.Same(t, api, c.sh.GetAnyJob("greet"))
	assert.Equal(t, []string{jobExec}, configuredKinds(c.Config, "greet"))
	assert.Empty(t, c.sh.GetUnschedulableJobs())
	assert.Zero(t, c.logs.ErrorCount())
}

// Without Docker, a local job stays if its new kind needs Docker.
func TestReload_ChangedJobKindWithoutDocker(t *testing.T) {
	t.Parallel()
	c := newRetypeConfig(t, retypeSections[jobLocal])
	c.noDocker = errNoSocket
	job := c.sh.GetAnyJob("greet")

	c.reload(retypeSections[jobExec])

	assert.Same(t, job, c.sh.GetAnyJob("greet"))
	assert.Contains(t, c.sh.GetUnschedulableJobs()["greet"], "needs Docker")
}

// A second definition of another kind does not replace the job that runs.
func TestReload_AddedDefinitionOfAnotherKindKeepsJob(t *testing.T) {
	t.Parallel()
	c := newRetypeConfig(t, retypeSections[jobLocal])
	job := c.sh.GetAnyJob("greet")

	c.reload(retypeSections[jobExec] + retypeSections[jobLocal])

	assert.Same(t, job, c.sh.GetAnyJob("greet"))
}

// A name with several new definitions gets the first one that is accepted.
func TestReload_ChangedJobKindTakesTheAcceptedDefinition(t *testing.T) {
	t.Parallel()
	bad := strings.Replace(retypeSections[jobRun], "@hourly", "nonsense", 1)
	c := newRetypeConfig(t, retypeSections[jobLocal])

	c.reload(bad + retypeSections[jobCompose])

	assert.Equal(t, jobCompose, kindOf(c.sh.GetAnyJob("greet")))
	c.reload(bad + strings.Replace(retypeSections[jobCompose], "command = true", "command = false", 1))
	assert.Equal(t, "false", c.sh.GetAnyJob("greet").GetCommand())
}

// A name with several old definitions of which one runs is replaced once.
func TestReload_ChangedJobKindOfTwoDefinitions(t *testing.T) {
	t.Parallel()
	two := retypeSections[jobExec] + retypeSections[jobRun]
	t.Run("accepted", func(t *testing.T) {
		t.Parallel()
		c := newRetypeConfig(t, "[global]\ndefault-user = www-data\n"+two)

		c.reload("[global]\ndefault-user = www-data\n" + retypeSections[jobServiceRun] + "user = default\n")

		job, ok := c.sh.GetAnyJob("greet").(*RunServiceConfig)
		require.True(t, ok)
		assert.Empty(t, job.User, "the job was assembled twice")
		assert.Equal(t, []string{jobServiceRun}, configuredKinds(c.Config, "greet"))
	})
	t.Run("refused", func(t *testing.T) {
		t.Parallel()
		c := newRetypeConfig(t, two)
		job := c.sh.GetAnyJob("greet")
		for i := range 3 {
			c.reload(strings.Replace(retypeSections[jobLocal], "@hourly", "nonsense", 1) + strings.Repeat("#\n", i))
			assert.Same(t, job, c.sh.GetAnyJob("greet"))
			assert.Contains(t, c.sh.GetUnschedulableJobs(), "greet")
		}
	})
}

// If no job runs under the name, there is none to keep: the config takes the
// new definition, and a label job can have the name.
func TestReload_ChangedJobKindOfAJobThatDoesNotRun(t *testing.T) {
	t.Parallel()
	bad := func(kind string) string { return strings.Replace(retypeSections[kind], "@hourly", "nonsense", 1) }
	c := newRetypeConfig(t, bad(jobRun))
	c.reload(bad(jobServiceRun))
	assert.Equal(t, []string{jobServiceRun}, configuredKinds(c.Config, "greet"))
	assert.Contains(t, c.sh.GetUnschedulableJobs(), "greet")

	c.dockerContainersUpdate(labelJob(jobRun, "@daily", map[string]string{"image": "busybox"}))
	assert.Equal(t, jobRun, kindOf(c.sh.GetAnyJob("greet")))
}

// A job that another definition keeps from its name is reported.
func TestReload_ChangedJobKindBehindALabelJobIsReported(t *testing.T) {
	t.Parallel()
	c := newRetypeConfig(t, "[job-exec \"greet\"]\nschedule = @hourly\ncommand = true\n")
	c.dockerContainersUpdate(labelJob(jobRun, "@daily", map[string]string{"image": "busybox"}))
	job := c.sh.GetAnyJob("greet")
	require.Equal(t, jobRun, kindOf(job))

	c.reload(retypeSections[jobCompose])

	assert.Same(t, job, c.sh.GetAnyJob("greet"))
	assert.Contains(t, c.sh.GetUnschedulableJobs(), "greet")
}

// A Compose project that is rejected keeps its job, also if the config file
// has a refused definition of that name.
func TestReload_RejectedProjectKeepsItsJobBesideARefusedDefinition(t *testing.T) {
	t.Parallel()
	c := newRetypeConfig(t, "[global]\n")
	kept := &ComposeJobConfig{composeRegistration: "shop", JobSource: JobSourceINI}
	kept.Name, kept.Schedule = "shop.backup", "@daily"
	c.ComposeJobs["shop.backup"] = kept
	parsed := newRetypeConfig(t, "[job-exec \"shop.backup\"]\nschedule = @hourly\ncontainer = box\ncommand = true\n")
	parsed.composeRejected = map[string]bool{"shop": true}

	c.keepLastLoadedComposeJobs(parsed.Config)

	assert.Contains(t, parsed.ComposeJobs, "shop.backup")
}

// A pause that comes while the reload is in progress is kept as well.
func TestReload_ChangedJobKindKeepsALatePause(t *testing.T) {
	t.Parallel()
	c := newRetypeConfig(t, retypeSections[jobLocal])
	parsed := newRetypeConfig(t, retypeSections[jobRun])
	found := c.retypedJobs(parsed.Config, JobSourceINI)
	require.Len(t, found, 1)
	require.NoError(t, c.sh.DisableJob("greet"))

	require.True(t, c.offerRetypedJobs(found[0], map[jobKey]bool{}))

	assert.Equal(t, jobRun, kindOf(c.sh.GetAnyJob("greet")))
	assert.True(t, c.sh.IsJobDisabled("greet"))
}

// The replaced job has its source and its own middlewares.
func TestReload_ChangedJobKindIsComplete(t *testing.T) {
	t.Parallel()
	c := newRetypeConfig(t, retypeSections[jobLocal])

	c.reload(retypeSections[jobRun] + "no-overlap = true\n")

	job, ok := c.sh.GetAnyJob("greet").(*RunJobConfig)
	require.True(t, ok)
	assert.Equal(t, JobSourceINI, job.GetJobSource())
	assert.False(t, c.logs.HasWarning("overriding"), "there is no label job")
	assert.True(t, slices.ContainsFunc(job.Middlewares(), func(m core.Middleware) bool {
		_, overlap := m.(*middlewares.Overlap)
		return overlap
	}), "no-overlap has no effect")
}

// Each refused definition is reported, also after a refusal of another one or
// after a correct one.
func TestReload_RefusedJobKindIsReportedAgain(t *testing.T) {
	t.Parallel()
	refused := strings.Replace(retypeSections[jobExec], "@hourly", "nonsense", 1)

	t.Run("after a refused definition of the old kind", func(t *testing.T) {
		t.Parallel()
		c := newRetypeConfig(t, retypeSections[jobRun])
		c.reload("[job-run \"greet\"]\nschedule = @hourly\ncommand = true\n")
		require.Contains(t, c.sh.GetUnschedulableJobs(), "greet")

		c.reload(refused)

		assert.Contains(t, c.sh.GetUnschedulableJobs()["greet"], "nonsense")
	})
	t.Run("after a refused definition of a third kind", func(t *testing.T) {
		t.Parallel()
		c := newRetypeConfig(t, retypeSections[jobLocal])
		c.reload("[job-run \"greet\"]\nschedule = @hourly\ncommand = true\n")
		require.Contains(t, c.sh.GetUnschedulableJobs(), "greet")

		c.reload(strings.Replace(retypeSections[jobServiceRun], "@hourly", "nonsense", 1))

		assert.Contains(t, c.sh.GetUnschedulableJobs()["greet"], "nonsense")
	})
	t.Run("after a refusal at boot", func(t *testing.T) {
		t.Parallel()
		c := newRetypeConfig(t, strings.Replace(retypeSections[jobRun], "@hourly", "nonsense", 1))
		require.Nil(t, c.sh.GetAnyJob("greet"))

		c.reload(refused)

		assert.Contains(t, c.sh.GetUnschedulableJobs(), "greet")
		assert.True(t, c.logs.HasError("nothing runs under its name"))
	})
	t.Run("after a correct definition", func(t *testing.T) {
		t.Parallel()
		c := newRetypeConfig(t, retypeSections[jobRun])
		c.reload(refused)
		require.Equal(t, 1, c.logs.ErrorCount())
		c.reload(refused + "# same definition\n")
		require.Equal(t, 1, c.logs.ErrorCount())
		c.reload(retypeSections[jobExec])

		c.reload(refused)

		assert.Equal(t, 2, c.logs.ErrorCount())
	})
}

// The INI file takes precedence over a label job of the new kind, and a label
// job does not take the name of an INI job.
func TestReload_ChangedJobKindAndLabels(t *testing.T) {
	t.Parallel()
	label := func(kind string) []DockerContainerInfo {
		return []DockerContainerInfo{{Name: "svc", State: domain.ContainerState{Running: true}, Labels: map[string]string{
			requiredLabel: "true", serviceLabel: "true",
			"ofelia." + kind + ".greet.schedule": "@daily", "ofelia." + kind + ".greet.image": "busybox",
		}}}
	}
	c := newRetypeConfig(t, retypeSections[jobLocal])
	c.dockerContainersUpdate(label(jobRun))
	require.Equal(t, jobLocal, kindOf(c.sh.GetAnyJob("greet")))

	c.reload(retypeSections[jobRun])
	got := c.sh.GetAnyJob("greet")
	require.Equal(t, jobRun, kindOf(got))
	assert.Equal(t, "alpine", got.(*RunJobConfig).Image)

	c.dockerContainersUpdate(label(jobServiceRun))
	assert.Same(t, got, c.sh.GetAnyJob("greet"))
}

// If a label job runs under the name, an INI job that changes to the kind of
// the label job takes its place and its pause. A refused INI job leaves it.
func TestReload_ChangedJobKindMeetsLabelJob(t *testing.T) {
	t.Parallel()
	for _, paused := range []bool{false, true} {
		t.Run(fmt.Sprintf("paused %t", paused), func(t *testing.T) {
			t.Parallel()
			c := newRetypeConfig(t, "[global]\n")
			c.dockerContainersUpdate(labelJob(jobRun, "@daily", map[string]string{"image": "busybox"}))
			c.reload(retypeSections[jobLocal])
			running := c.sh.GetAnyJob("greet")
			require.Equal(t, jobRun, kindOf(running))
			if paused {
				require.NoError(t, c.sh.DisableJob("greet"))
			}

			c.reload(strings.Replace(retypeSections[jobRun], "@hourly", "nonsense", 1))
			require.Same(t, running, c.sh.GetAnyJob("greet"))
			assert.Contains(t, c.sh.GetUnschedulableJobs()["greet"], "nonsense")
			assert.True(t, c.logs.HasError("the previous definition keeps running"))

			c.reload(retypeSections[jobRun])
			got, ok := c.sh.GetAnyJob("greet").(*RunJobConfig)
			require.True(t, ok)
			assert.Equal(t, "alpine", got.Image)
			assert.Equal(t, paused, c.sh.IsJobDisabled("greet"))
			assert.Equal(t, []string{jobRun}, configuredKinds(c.Config, "greet"))
			assert.Empty(t, c.sh.GetUnschedulableJobs())
		})
	}
}

// A label job does not replace the INI job of its new kind in the config.
func TestLabels_ChangedJobKindKeepsINIJob(t *testing.T) {
	t.Parallel()
	c := newRetypeConfig(t, "[global]\n")
	c.dockerContainersUpdate(labelJob(jobRun, "@daily", map[string]string{"image": "busybox"}))
	c.reload(retypeSections[jobServiceRun])

	c.dockerContainersUpdate(labelJob(jobServiceRun, "@daily", map[string]string{"image": "busybox"}))

	require.Contains(t, c.ServiceJobs, "greet")
	assert.Equal(t, "alpine", c.ServiceJobs["greet"].Image)
}

// Container labels follow the same rule. An exec job is left out: its name
// has the container or service in front.
func TestLabels_ChangedJobKind(t *testing.T) {
	t.Parallel()
	settings := map[string]map[string]string{
		jobRun:        {"image": "alpine"},
		jobLocal:      {"command": "true"},
		jobServiceRun: {"image": "alpine"},
		jobCompose:    {"service": "app", "command": "true"},
	}
	container := func(kind, schedule string) []DockerContainerInfo {
		labels := map[string]string{requiredLabel: "true", serviceLabel: "true", "ofelia." + kind + ".greet.schedule": schedule}
		for key, value := range settings[kind] {
			labels["ofelia."+kind+".greet."+key] = value
		}
		return []DockerContainerInfo{{Name: "svc", State: domain.ContainerState{Running: true}, Labels: labels}}
	}
	for from := range settings {
		for to := range settings {
			if from == to {
				continue
			}
			t.Run(from+" to "+to, func(t *testing.T) {
				t.Parallel()
				c := newRetypeConfig(t, "[global]\nallow-host-jobs-from-labels = true\n")
				c.dockerContainersUpdate(container(from, "@hourly"))
				job := c.sh.GetAnyJob("greet")
				require.Equal(t, from, kindOf(job))

				c.dockerContainersUpdate(container(to, "nonsense"))
				require.Same(t, job, c.sh.GetAnyJob("greet"), "a refused job of another kind removed the job")

				c.dockerContainersUpdate(container(to, "@hourly"))
				assert.Equal(t, to, kindOf(c.sh.GetAnyJob("greet")))
				assert.Equal(t, []string{to}, configuredKinds(c.Config, "greet"))

				c.dockerContainersUpdate(nil)
				assert.Nil(t, c.sh.GetAnyJob("greet"))
			})
		}
	}
}
