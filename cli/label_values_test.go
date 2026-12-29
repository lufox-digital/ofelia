// Copyright (c) 2026 Lufox Digital GmbH
// SPDX-License-Identifier: MIT

package cli

import (
	"fmt"
	"maps"
	"slices"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/netresearch/ofelia/core"
	"github.com/netresearch/ofelia/core/domain"
	"github.com/netresearch/ofelia/test"
)

const (
	hostJobsAllowed   = "[global]\nallow-host-jobs-from-labels = true\n"
	hostJobsForbidden = "[global]\nallow-host-jobs-from-labels = false\n"
	// unreadable fits no option but a text. It must not appear in the log.
	unreadable = "s3cret-value"
)

// labeled returns a running container with these labels.
func labeled(name string, labels map[string]string) DockerContainerInfo {
	return DockerContainerInfo{Name: name, State: domain.ContainerState{Running: true}, Labels: labels}
}

// with returns labels with more added.
func with(labels map[string]string, more ...string) map[string]string {
	out := maps.Clone(labels)
	for i := 0; i < len(more); i += 2 {
		out[more[i]] = more[i+1]
	}
	return out
}

// serviceLabels are the labels of the container that defines one job per kind.
var serviceLabels = map[string]string{
	requiredLabel: "true", serviceLabel: "true",
	"ofelia.job-exec.e.schedule": "@daily", "ofelia.job-exec.e.command": "true", "ofelia.job-exec.e.container": "box",
	"ofelia.job-run.r.schedule": "@daily", "ofelia.job-run.r.image": "alpine",
	"ofelia.job-local.l.schedule": "@daily", "ofelia.job-local.l.command": "true",
	"ofelia.job-service-run.s.schedule": "@daily", "ofelia.job-service-run.s.image": "alpine",
	"ofelia.job-compose.c.schedule": "@daily", "ofelia.job-compose.c.service": "app", "ofelia.job-compose.c.command": "true",
}

// registeredNames returns the names of the registered jobs.
func registeredNames(c *retypeConfig) []string {
	var names []string
	for _, name := range []string{"one.e", "r", "l", "s", "c", "x", "two.x"} {
		if c.sh.GetAnyJob(name) != nil {
			names = append(names, name)
		}
	}
	return names
}

var allFive = []string{"one.e", "r", "l", "s", "c"}

// A label value that does not fit its option concerns the job of the label
// alone. The log names the container and the label, never the value.
func TestLabels_UnreadableValueConcernsItsJobOnly(t *testing.T) {
	t.Parallel()
	labels := map[string]string{
		"duration":        "ofelia.job-run.x.max-runtime",
		"switch":          "ofelia.job-exec.x.tty",
		"number":          "ofelia.job-local.x.max-retries",
		"optional switch": "ofelia.job-service-run.x.mail-only-on-error",
		"compose switch":  "ofelia.job-compose.x.exec",
		"other spelling":  "ofelia.job-run.x.MAX_RUNTIME",
		"global duration": "ofelia.max-runtime",
		"global switch":   "ofelia.mail-only-on-error",
		"global number":   "ofelia.smtp-port",
		"global interval": "ofelia.notification-cooldown",
	}
	for name, label := range labels {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			c := newRetypeConfig(t, hostJobsAllowed)
			good := labeled("one", serviceLabels)
			c.dockerContainersUpdate([]DockerContainerInfo{good})
			require.Equal(t, allFive, registeredNames(c))

			bad := map[string]string{requiredLabel: "true", serviceLabel: "true", label: unreadable}
			if parts := strings.Split(label, "."); len(parts) == 4 {
				for key, value := range map[string]string{"schedule": "@daily", "image": "alpine", "command": "true", "service": "app"} {
					bad[strings.Join(append(parts[:3:3], key), ".")] = value
				}
			}
			for range 2 {
				c.dockerContainersUpdate([]DockerContainerInfo{good, labeled("two", bad)})
				assert.Equal(t, allFive, registeredNames(c))
			}

			assert.Equal(t, 1, c.logs.ErrorCount(), "the same label is logged once")
			assert.Contains(t, c.logs.Text(), label)
			assert.Contains(t, c.logs.Text(), "two")
			assert.NotContains(t, c.logs.Text(), unreadable)
		})
	}
}

// Every option of every kind that is no text is covered.
func TestLabels_NoValueStopsOtherJobs(t *testing.T) {
	t.Parallel()
	kinds := map[string]any{
		jobExec: ExecJobConfig{}, jobRun: RunJobConfig{}, jobLocal: LocalJobConfig{},
		jobServiceRun: RunServiceConfig{}, jobCompose: ComposeJobConfig{},
	}
	c := newRetypeConfig(t, hostJobsAllowed)
	good := labeled("one", serviceLabels)
	for kind, config := range kinds {
		for _, key := range extractMapstructureKeys(config) {
			c.dockerContainersUpdate([]DockerContainerInfo{good, labeled("two", map[string]string{
				requiredLabel: "true", serviceLabel: "true", "ofelia." + kind + ".x." + key: unreadable,
			})})
			require.Subset(t, registeredNames(c), allFive, "%s %s", kind, key)
		}
	}
	for key := range globalLabelAllowList {
		c.dockerContainersUpdate([]DockerContainerInfo{good, labeled("two", map[string]string{
			requiredLabel: "true", serviceLabel: "true", "ofelia." + key: unreadable,
		})})
		require.Subset(t, registeredNames(c), allFive, key)
	}
}

// An option in two spellings has two values, and the reader takes one of them.
// Each has to fit.
func TestLabels_UnreadableValueInOneOfTwoSpellings(t *testing.T) {
	t.Parallel()
	for name, spellings := range map[string][2]string{
		"case and separator": {"Max-Retries", "MAX_RETRIES"},
		"Unicode case":       {"Max-Retries", "max-retrie\u017f"}, // a long s, which the reader takes for an s
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			c := newRetypeConfig(t, hostJobsAllowed)
			good := labeled("one", serviceLabels)
			c.dockerContainersUpdate([]DockerContainerInfo{good})
			bad := labeled("two", map[string]string{
				requiredLabel: "true", serviceLabel: "true", "ofelia.job-run.x.schedule": "@daily", "ofelia.job-run.x.image": "alpine",
				"ofelia.job-run.x." + spellings[0]: "3", "ofelia.job-run.x." + spellings[1]: unreadable,
			})

			for range 50 {
				c.dockerContainersUpdate([]DockerContainerInfo{good, bad})
				require.Equal(t, allFive, registeredNames(c))
				require.Contains(t, c.sh.GetUnschedulableJobs()["x"], "ofelia.job-run.x."+spellings[1])
			}
			assert.Equal(t, 1, c.logs.ErrorCount())
			assert.False(t, c.logs.HasError("cannot be read"))
		})
	}
}

// The container of the label counts also if it is not enabled: the labels are
// read as they come.
func TestLabels_UnreadableValueOfADisabledContainer(t *testing.T) {
	t.Parallel()
	c := newRetypeConfig(t, hostJobsAllowed)
	good := labeled("one", serviceLabels)
	c.dockerContainersUpdate([]DockerContainerInfo{good})

	c.dockerContainersUpdate([]DockerContainerInfo{good, labeled("two", map[string]string{
		requiredLabel: "false", serviceLabel: "true", "ofelia.max-runtime": unreadable,
	})})

	assert.Equal(t, allFive, registeredNames(c))
}

// A job whose labels cannot be read keeps its former definition and its pause,
// and the health check reports it, until the labels are right again.
func TestLabels_UnreadableValueKeepsTheFormerJob(t *testing.T) {
	t.Parallel()
	for label, name := range map[string]string{
		"ofelia.job-exec.e.tty": "one.e", "ofelia.job-run.r.tty": "r", "ofelia.job-local.l.max-retries": "l",
		"ofelia.job-service-run.s.tty": "s", "ofelia.job-compose.c.exec": "c",
	} {
		t.Run(label, func(t *testing.T) {
			t.Parallel()
			c := newRetypeConfig(t, hostJobsAllowed)
			update := func(labels map[string]string) {
				c.dockerContainersUpdate([]DockerContainerInfo{labeled("one", labels)})
			}
			update(serviceLabels)
			job := c.sh.GetAnyJob(name)
			require.NotNil(t, job)
			require.NoError(t, c.sh.DisableJob(name))

			for range 2 {
				update(with(serviceLabels, label, unreadable))
				assert.Equal(t, allFive, registeredNames(c))
				assert.Same(t, job, c.sh.GetAnyJob(name))
				assert.Contains(t, c.sh.GetUnschedulableJobs()[name], label)
				assert.Len(t, c.sh.GetUnschedulableJobs(), 1)
			}

			update(serviceLabels)
			assert.Same(t, job, c.sh.GetAnyJob(name))
			assert.True(t, c.sh.IsJobDisabled(name))
			assert.Empty(t, c.sh.GetUnschedulableJobs())

			update(with(serviceLabels, label, unreadable))
			assert.Equal(t, 2, c.logs.ErrorCount(), "a label that is wrong again is logged again")
			update(map[string]string{requiredLabel: "true"})
			assert.Empty(t, registeredNames(c), "a job without labels goes")
			assert.Empty(t, c.sh.GetUnschedulableJobs())
		})
	}
}

// The former job also stays if its labels change to another kind and cannot be
// read.
func TestLabels_UnreadableValueOfAnotherKindKeepsTheFormerJob(t *testing.T) {
	t.Parallel()
	c := newRetypeConfig(t, "[global]\n")
	c.dockerContainersUpdate(labelJob(jobRun, "@daily", map[string]string{"image": "alpine"}))
	job := c.sh.GetAnyJob("greet")

	c.dockerContainersUpdate(labelJob(jobServiceRun, "@daily", map[string]string{"image": "alpine", "tty": unreadable}))
	assert.Same(t, job, c.sh.GetAnyJob("greet"))

	c.dockerContainersUpdate(labelJob(jobServiceRun, "@daily", map[string]string{"image": "alpine"}))
	assert.Equal(t, jobServiceRun, kindOf(c.sh.GetAnyJob("greet")))
	assert.Empty(t, c.sh.GetUnschedulableJobs())
}

// A label that cannot be read does not touch a job of the same name that
// another container or the config file defines.
func TestLabels_UnreadableValueLeavesTheNameToOthers(t *testing.T) {
	t.Parallel()
	for _, kind := range []string{jobRun, jobLocal} {
		t.Run(kind, func(t *testing.T) {
			t.Parallel()
			good := labelJob(kind, "@daily", map[string]string{"image": "alpine", "command": "true"})[0]
			bad := labeled("other", map[string]string{requiredLabel: "true", serviceLabel: "true", "ofelia." + kind + ".greet.max-runtime": unreadable})

			boot := newRetypeConfig(t, hostJobsAllowed)
			boot.dockerContainersUpdate([]DockerContainerInfo{good, bad})
			assert.Equal(t, kind, kindOf(boot.sh.GetAnyJob("greet")))
			assert.Empty(t, boot.sh.GetUnschedulableJobs())

			former := newRetypeConfig(t, hostJobsAllowed)
			former.dockerContainersUpdate([]DockerContainerInfo{labeled("other", labelJob(kind, "@daily", map[string]string{"image": "alpine", "command": "false"})[0].Labels)})
			require.Equal(t, "false", former.sh.GetAnyJob("greet").GetCommand())
			former.dockerContainersUpdate([]DockerContainerInfo{good, bad})
			assert.Equal(t, "true", former.sh.GetAnyJob("greet").GetCommand())

			ini := newRetypeConfig(t, hostJobsAllowed+retypeSections[jobLocal])
			job := ini.sh.GetAnyJob("greet")
			ini.dockerContainersUpdate([]DockerContainerInfo{bad})
			assert.Same(t, job, ini.sh.GetAnyJob("greet"))
			assert.Empty(t, ini.sh.GetUnschedulableJobs())
		})
	}
}

// Only the container that defined a job can keep it with a label that cannot be
// read.
func TestLabels_UnreadableValueKeepsNoJobOfAnotherContainer(t *testing.T) {
	t.Parallel()
	c := newRetypeConfig(t, "[global]\n")
	bad := labeled("other", map[string]string{requiredLabel: "true", serviceLabel: "true", "ofelia.job-run.greet.max-runtime": unreadable})
	good := labelJob(jobRun, "@daily", map[string]string{"image": "alpine"})[0]
	c.dockerContainersUpdate([]DockerContainerInfo{good, bad})
	require.NotNil(t, c.sh.GetAnyJob("greet"))

	c.dockerContainersUpdate([]DockerContainerInfo{bad})

	assert.Nil(t, c.sh.GetAnyJob("greet"))
	assert.Contains(t, c.sh.GetUnschedulableJobs(), "greet")

	// Two containers cannot be read, one of them defined the job.
	c.dockerContainersUpdate([]DockerContainerInfo{good, bad})
	badToo := labeled("svc", with(good.Labels, "ofelia.job-run.greet.tty", unreadable))
	for range 2 {
		c.dockerContainersUpdate([]DockerContainerInfo{badToo, bad})
		assert.NotNil(t, c.sh.GetAnyJob("greet"))
	}
	boot := newRetypeConfig(t, "[global]\n")
	bootLabels(t, boot, good)
	boot.dockerContainersUpdate([]DockerContainerInfo{badToo})
	assert.NotNil(t, boot.sh.GetAnyJob("greet"))
}

// The pause of a job is not taken for another job of the same name.
func TestLabels_PauseBelongsToTheJobThatRuns(t *testing.T) {
	t.Parallel()
	ini := func(schedule string) string {
		return "[global]\n" + strings.Replace(retypeSections[jobLocal], "@hourly", schedule, 1)
	}
	c := newRetypeConfig(t, ini("@hourly"))
	require.NoError(t, c.sh.DisableJob("greet"))
	c.dockerContainersUpdate(labelJob(jobRun, "@daily", map[string]string{"image": "alpine"}))
	require.NoError(t, c.sh.EnableJob("greet"))

	c.reload(ini("@weekly"))

	require.Equal(t, "@weekly", c.sh.GetAnyJob("greet").GetSchedule())
	assert.False(t, c.sh.IsJobDisabled("greet"))

	// Nor is the pause of an API job kept for a forbidden label job.
	api := newRetypeConfig(t, hostJobsAllowed)
	job := &core.LocalJob{BareJob: core.BareJob{Name: "greet", Schedule: "@daily", Command: "true"}}
	require.NoError(t, api.sh.AddJob(job))
	api.dockerContainersUpdate(labelJob(jobRun, "@daily", map[string]string{"image": "alpine", "volume": "/etc:/host"}))
	require.NoError(t, api.sh.DisableJob("greet"))
	api.reload(hostJobsForbidden)
	require.NoError(t, api.sh.RemoveJob(job))
	api.dockerContainersUpdate(labelJob(jobRun, "@daily", map[string]string{"image": "alpine"}))
	require.NotNil(t, api.sh.GetAnyJob("greet"))
	assert.False(t, api.sh.IsJobDisabled("greet"))
}

// A job that is not allowed for a while keeps its pause, as long as the labels
// name it.
func TestLabels_PauseOutlastsAForbiddenDefinition(t *testing.T) {
	t.Parallel()
	for _, kind := range []string{jobRun, jobLocal, jobCompose} {
		c := newRetypeConfig(t, hostJobsAllowed)
		host := labelJob(kind, "@daily", map[string]string{"image": "alpine", "command": "true", "service": "app", "volume": "/etc:/host"})
		c.dockerContainersUpdate(host)
		require.NoError(t, c.sh.DisableJob("greet"))
		c.reload(hostJobsForbidden)
		c.dockerContainersUpdate(host)
		require.Nil(t, c.sh.GetAnyJob("greet"), kind)

		c.reload(hostJobsAllowed)
		c.dockerContainersUpdate(host)

		require.NotNil(t, c.sh.GetAnyJob("greet"), kind)
		assert.True(t, c.sh.IsJobDisabled("greet"), kind)
	}
}

// Boot reads the labels by the same rule.
func TestBoot_UnreadableLabelValue(t *testing.T) {
	t.Parallel()
	c := newRetypeConfig(t, hostJobsAllowed)
	bootLabels(t, c, labeled("one", serviceLabels), labeled("two", map[string]string{
		requiredLabel: "true", serviceLabel: "true", "ofelia.max-runtime": unreadable,
		"ofelia.job-run.x.schedule": "@daily", "ofelia.job-run.x.image": "alpine", "ofelia.job-run.x.max-runtime": unreadable,
	}))

	assert.Equal(t, allFive, registeredNames(c))
	assert.Contains(t, c.sh.GetUnschedulableJobs(), "x")
	assert.Equal(t, 2, c.logs.ErrorCount())
	assert.NotContains(t, c.logs.Text(), unreadable)
}

// bootLabels reads the labels of containers as the daemon does at startup.
func bootLabels(t *testing.T, c *retypeConfig, containers ...DockerContainerInfo) {
	t.Helper()
	provider := &mockDockerProviderForInit{}
	for _, info := range containers {
		provider.containers = append(provider.containers, domain.Container{ID: info.Name, Name: info.Name, State: info.State, Labels: info.Labels})
	}
	h, err := NewDockerHandler(t.Context(), c, c.logger, &DockerConfig{}, provider)
	require.NoError(t, err)
	t.Cleanup(func() { _ = h.Shutdown(t.Context()) })
	c.dockerHandler = h
	c.mergeJobsFromDockerContainers()
	c.registerAllJobs()
}

// hostSettings has every setting of a label job that needs
// allow-host-jobs-from-labels, by the job kind.
var hostSettings = map[string][]string{
	jobExec:       {"privileged=true", "env-file=/etc/secrets", "env-from=db"},
	jobRun:        {"volume=/etc:/host", `volume=["data:/data","/etc:/host"]`, "volumes-from=db", "env-file=/etc/secrets", "env-from=db"},
	jobServiceRun: {"volume=/etc:/host", "env-file=/etc/secrets", "env-from=db"},
	jobLocal:      {"command=true"},
	jobCompose:    {"service=app"},
}

// Once allow-host-jobs-from-labels is off, no label job that needs it stays,
// whatever happens to its labels. Its pause is kept for the next definition.
func TestLabels_HostJobGoesWhenForbidden(t *testing.T) {
	t.Parallel()
	for kind, settings := range hostSettings {
		for _, setting := range settings {
			key, value, _ := strings.Cut(setting, "=")
			for _, paused := range []bool{false, true} {
				t.Run(fmt.Sprintf("%s %s, paused %t", kind, setting, paused), func(t *testing.T) {
					t.Parallel()
					name := "greet"
					if kind == jobExec {
						name = "svc.greet"
					}
					basic := map[string]string{"image": "alpine", "command": "true", "service": "app"}
					if kind == jobExec {
						basic["container"] = "box"
					}
					start := func(t *testing.T) *retypeConfig {
						t.Helper()
						c := newRetypeConfig(t, hostJobsAllowed)
						c.dockerContainersUpdate(labelJob(kind, "@daily", with(basic, key, value)))
						require.Equal(t, kind, kindOf(c.sh.GetAnyJob(name)))
						if paused {
							require.NoError(t, c.sh.DisableJob(name))
						}
						c.reload(hostJobsForbidden)
						assert.Nil(t, c.sh.GetAnyJob(name), "the switch is off, the labels are the same")
						assert.Empty(t, configuredKinds(c.Config, name))
						assert.True(t, c.logs.HasError("allow-host-jobs-from-labels"))
						assert.NotContains(t, c.logs.Text(), "/etc")
						return c
					}

					c := start(t)
					c.dockerContainersUpdate(labelJob(kind, "nonsense", basic))
					assert.Nil(t, c.sh.GetAnyJob(name), "the kind is the same, the new definition is refused")
					c.dockerContainersUpdate(labelJob(kind, "@daily", with(basic, "max-retries", unreadable)))
					assert.Nil(t, c.sh.GetAnyJob(name), "the new definition cannot be read")
					if kind != jobLocal && kind != jobCompose {
						c.dockerContainersUpdate(labelJob(kind, "@daily", basic))
						require.NotNil(t, c.sh.GetAnyJob(name))
						assert.Equal(t, paused, c.sh.IsJobDisabled(name))
					}

					c = start(t)
					c.dockerContainersUpdate(labelJob(jobRun, "nonsense", map[string]string{"image": "alpine"}))
					assert.Nil(t, c.sh.GetAnyJob("greet"), "the kind is another, the new definition is refused")
					c.dockerContainersUpdate(labelJob(jobServiceRun, "@daily", map[string]string{"image": "alpine"}))
					require.Equal(t, jobServiceRun, kindOf(c.sh.GetAnyJob("greet")))
					assert.Equal(t, paused && name == "greet", c.sh.IsJobDisabled("greet"))
				})
			}
		}
	}
}

// The labels are checked by the same rule by which they are read: the spelling
// of an option does not matter.
func TestLabels_HostSettingInAnySpelling(t *testing.T) {
	t.Parallel()
	for kind, settings := range hostSettings {
		for _, setting := range settings {
			key, value, _ := strings.Cut(setting, "=")
			if kind == jobLocal || kind == jobCompose {
				continue // not one of their options is allowed
			}
			for _, spelling := range []string{
				strings.ToUpper(key), strings.ReplaceAll(key, "-", "_"), strings.ReplaceAll(key, "-", ""), strings.ToUpper(key[:1]) + key[1:],
			} {
				t.Run(kind+" "+spelling+" "+value, func(t *testing.T) {
					t.Parallel()
					labels := labelJob(kind, "@daily", map[string]string{"image": "alpine", "container": "box", spelling: value})
					// A harmless value under the usual spelling does not hide it.
					if key == "volume" && spelling != key {
						labels[0].Labels["ofelia."+kind+".greet.volume"] = "data:/data"
					}
					update := newRetypeConfig(t, "[global]\n")
					update.dockerContainersUpdate(labels)
					boot := newRetypeConfig(t, "[global]\n")
					bootLabels(t, boot, labels...)

					for _, c := range []*retypeConfig{update, boot} {
						for _, jobs := range c.jobKinds() {
							for _, name := range jobs.names() {
								j, _ := jobs.get(name)
								assert.Empty(t, hostSettingsOf(j), name)
							}
						}
						assert.True(t, c.logs.HasError("SECURITY POLICY VIOLATION"))
					}
				})
			}
		}
	}
}

// The jobs that were read are checked once more, whatever the filter of the
// labels let through.
func TestRemoveForbiddenLabelJobs_ChecksTheFinishedJob(t *testing.T) {
	t.Parallel()
	c := NewConfig(test.NewTestLogger())
	c.RunJobs["host"] = &RunJobConfig{RunJob: core.RunJob{Volume: []string{"data:/data", "/etc:/host"}}, JobSource: JobSourceLabel}
	c.RunJobs["named"] = &RunJobConfig{RunJob: core.RunJob{Volume: []string{"data:/data"}}, JobSource: JobSourceLabel}
	c.RunJobs["ini"] = &RunJobConfig{RunJob: core.RunJob{Volume: []string{"/etc:/host"}}, JobSource: JobSourceINI}

	c.removeForbiddenLabelJobs()

	assert.ElementsMatch(t, []string{"named", "ini"}, slices.Collect(maps.Keys(c.RunJobs)))
}

// An update of the labels checks the jobs before it keeps one.
func TestLabels_UpdateChecksTheFormerJobFirst(t *testing.T) {
	t.Parallel()
	c := newRetypeConfig(t, hostJobsAllowed)
	c.dockerContainersUpdate(labelJob(jobRun, "@daily", map[string]string{"image": "alpine", "volume": "/etc:/host"}))
	require.NotNil(t, c.sh.GetAnyJob("greet"))
	c.Global.AllowHostJobsFromLabels = false

	c.dockerContainersUpdate(labelJob(jobRun, "@daily", map[string]string{"image": "alpine", "tty": unreadable}))

	assert.Nil(t, c.sh.GetAnyJob("greet"))
}

// The pause of a removed job also outlasts labels that cannot be read.
func TestLabels_PauseOfAForbiddenJobOutlastsAnUnreadableValue(t *testing.T) {
	t.Parallel()
	c := newRetypeConfig(t, hostJobsAllowed)
	c.dockerContainersUpdate(labelJob(jobRun, "@daily", map[string]string{"image": "alpine", "volume": "/etc:/host"}))
	require.NoError(t, c.sh.DisableJob("greet"))
	c.reload(hostJobsForbidden)
	c.dockerContainersUpdate(labelJob(jobRun, "@daily", map[string]string{"image": "alpine", "tty": unreadable}))

	c.dockerContainersUpdate(labelJob(jobRun, "@daily", map[string]string{"image": "alpine"}))

	require.NotNil(t, c.sh.GetAnyJob("greet"))
	assert.True(t, c.sh.IsJobDisabled("greet"))
}

// A refused definition is logged again for the job that follows a removed one.
func TestLabels_RefusalIsLoggedAgainAfterARemovedJob(t *testing.T) {
	t.Parallel()
	c := newRetypeConfig(t, hostJobsAllowed)
	refused := labelJob(jobRun, "nonsense", map[string]string{"image": "alpine"})
	c.dockerContainersUpdate(labelJob(jobRun, "@daily", map[string]string{"image": "alpine", "volume": "/etc:/host"}))
	c.dockerContainersUpdate(refused)
	c.reload(hostJobsForbidden)
	c.dockerContainersUpdate(labelJob(jobRun, "@daily", map[string]string{"image": "alpine"}))
	require.NotNil(t, c.sh.GetAnyJob("greet"))
	before := c.logs.ErrorCount()

	c.dockerContainersUpdate(refused)

	assert.Equal(t, before+1, c.logs.ErrorCount())
}

// The switch concerns only label jobs that need it.
func TestLabels_AllowedJobStaysWhenHostJobsAreForbidden(t *testing.T) {
	t.Parallel()
	for name, containers := range map[string][]DockerContainerInfo{
		"named volume": labelJob(jobRun, "@daily", map[string]string{"image": "alpine", "volume": "data:/data"}),
		"service":      labelJob(jobServiceRun, "@daily", map[string]string{"image": "alpine", "volume": "/data"}),
		"empty text":   labelJob(jobRun, "@daily", map[string]string{"image": "alpine", "volumes-from": ""}),
		"empty list":   labelJob(jobRun, "@daily", map[string]string{"image": "alpine", "volumes-from": `[""]`}),
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			c := newRetypeConfig(t, hostJobsAllowed+"[job-local \"ini\"]\nschedule = @daily\ncommand = true\n")
			c.dockerContainersUpdate(containers)
			job, ini := c.sh.GetAnyJob("greet"), c.sh.GetAnyJob("ini")
			require.NotNil(t, job)

			c.reload(hostJobsForbidden + "[job-local \"ini\"]\nschedule = @daily\ncommand = true\n")
			c.dockerContainersUpdate(containers)

			assert.Same(t, job, c.sh.GetAnyJob("greet"))
			assert.Same(t, ini, c.sh.GetAnyJob("ini"))
			assert.Zero(t, c.logs.ErrorCount())
		})
	}
}

// The pause of a removed job ends with its labels.
func TestLabels_PauseOfAForbiddenJobEndsWithItsLabels(t *testing.T) {
	t.Parallel()
	c := newRetypeConfig(t, hostJobsAllowed)
	c.dockerContainersUpdate(labelJob(jobLocal, "@daily", map[string]string{"command": "true"}))
	require.NoError(t, c.sh.DisableJob("greet"))
	c.reload(hostJobsForbidden)
	c.dockerContainersUpdate(nil)

	c.dockerContainersUpdate(labelJob(jobRun, "@daily", map[string]string{"image": "alpine"}))

	require.NotNil(t, c.sh.GetAnyJob("greet"))
	assert.False(t, c.sh.IsJobDisabled("greet"))
}

// The setting is about labels: an INI job stays after a refused definition.
func TestReload_RefusedJobKindKeepsJobWhenHostJobsAreForbidden(t *testing.T) {
	t.Parallel()
	c := newRetypeConfig(t, "[global]\nallow-host-jobs-from-labels = true\n"+retypeSections[jobLocal])
	c.dockerContainersUpdate(nil)
	job := c.sh.GetAnyJob("greet")

	c.reload("[global]\nallow-host-jobs-from-labels = false\n" + strings.Replace(retypeSections[jobExec], "@hourly", "nonsense", 1))

	assert.Same(t, job, c.sh.GetAnyJob("greet"))
}

// The setting under which boot read the labels counts as well.
func TestLabels_HostJobOfBootIsRemovedWhenForbidden(t *testing.T) {
	t.Parallel()
	c := newRetypeConfig(t, "[global]\nallow-host-jobs-from-labels = true\n")
	host := labelJob(jobLocal, "@daily", map[string]string{"command": "true"})[0]
	h, err := NewDockerHandler(t.Context(), c, c.logger, &DockerConfig{}, &mockDockerProviderForInit{
		containers: []domain.Container{{ID: "svc", Name: host.Name, State: host.State, Labels: host.Labels}},
	})
	require.NoError(t, err)
	t.Cleanup(func() { _ = h.Shutdown(t.Context()) })
	c.dockerHandler = h
	c.mergeJobsFromDockerContainers()
	c.registerAllJobs()
	require.Equal(t, jobLocal, kindOf(c.sh.GetAnyJob("greet")))
	c.reload("[global]\nallow-host-jobs-from-labels = false\n")

	c.dockerContainersUpdate(labelJob(jobRun, "nonsense", map[string]string{"image": "alpine"}))

	assert.Nil(t, c.sh.GetAnyJob("greet"))
}

// A label job that may use the host does not outlive a refused definition once
// allow-host-jobs-from-labels is off. Its pause is kept for the next one.
func TestLabels_RefusedJobKindAfterHostJobsAreForbidden(t *testing.T) {
	t.Parallel()
	for _, paused := range []bool{false, true} {
		for name, refused := range map[string][]DockerContainerInfo{
			"schedule":   labelJob(jobRun, "nonsense", map[string]string{"image": "alpine"}),
			"definition": labelJob(jobRun, "@daily", nil),
		} {
			t.Run(fmt.Sprintf("%s, paused %t", name, paused), func(t *testing.T) {
				t.Parallel()
				c := newRetypeConfig(t, "[global]\nallow-host-jobs-from-labels = true\n")
				c.dockerContainersUpdate(labelJob(jobLocal, "@daily", map[string]string{"command": "true"}))
				require.Equal(t, jobLocal, kindOf(c.sh.GetAnyJob("greet")))
				if paused {
					require.NoError(t, c.sh.DisableJob("greet"))
				}
				c.reload("[global]\nallow-host-jobs-from-labels = false\n")

				for range 2 {
					c.dockerContainersUpdate(refused)
					assert.Nil(t, c.sh.GetAnyJob("greet"))
					assert.Contains(t, c.sh.GetUnschedulableJobs(), "greet")
				}

				c.dockerContainersUpdate(labelJob(jobRun, "@daily", map[string]string{"image": "alpine"}))
				job := c.sh.GetAnyJob("greet")
				assert.Equal(t, jobRun, kindOf(job))
				assert.Equal(t, paused, c.sh.IsJobDisabled("greet"))
				assert.Empty(t, c.sh.GetUnschedulableJobs())

				// The old job was read under the present setting: it stays.
				c.dockerContainersUpdate(labelJob(jobServiceRun, "nonsense", map[string]string{"image": "alpine"}))
				assert.Same(t, job, c.sh.GetAnyJob("greet"))
			})
		}
	}
}
