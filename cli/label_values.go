// Copyright (c) 2026 Lufox Digital GmbH
// SPDX-License-Identifier: MIT

package cli

import (
	"cmp"
	"fmt"
	"maps"
	"slices"
	"strings"

	"github.com/netresearch/ofelia/core"
)

// labelJobKinds maps the job type of a label to the kind of jobKinds.
var labelJobKinds = map[string]string{
	jobExec: "exec", jobRun: "run", jobLocal: "local", jobServiceRun: "service", jobCompose: "compose",
}

// labelValueError is a label whose value does not fit its option. The value is
// left out, because it can be a secret in the wrong place.
type labelValueError struct{ container, label string }

func (u labelValueError) Error() string {
	return fmt.Sprintf("the value of the label %q on container %q does not fit the option", u.label, u.container)
}

// fitsJob reports whether the values of params fit the options of a job of the
// label job type.
func fitsJob(jobType string, params map[string]any) bool {
	var job any
	switch jobType {
	case jobExec:
		job = &ExecJobConfig{}
	case jobRun:
		job = &RunJobConfig{}
	case jobLocal:
		job = &LocalJobConfig{}
	case jobServiceRun:
		job = &RunServiceConfig{}
	default:
		job = &ComposeJobConfig{}
	}
	return weakDecodeConsistent(params, job) == nil
}

// fitsGlobalOption reports whether value fits a [global] option.
func (c *Config) fitsGlobalOption(option, value string) bool {
	return weakDecodeConsistent(map[string]any{option: value}, &newScratchConfig(c).Global) == nil
}

// noteLabelNames notes the names of all jobs that the labels define, whether a
// job is allowed and readable or not.
func (c *Config) noteLabelNames(m *dockerLabelJobMaps) {
	c.labelNames = make(map[string]bool)
	for _, jobs := range []map[string]map[string]any{m.execJobs, m.runJobs, m.localJobs, m.serviceJobs, m.composeJobs} {
		for name := range jobs {
			c.labelNames[name] = true
		}
	}
	for key := range c.unreadable {
		c.labelNames[key.name] = true
	}
}

// readLabels returns the configuration that the labels of containers define.
func (c *Config) readLabels(containers []DockerContainerInfo) (*Config, bool) {
	parsed := newScratchConfig(c)
	if err := parsed.buildFromDockerContainers(containers); err != nil {
		// Not the error itself, which quotes the value of the label.
		c.logger.Error("the container labels cannot be read")
		return nil, false
	}
	c.reportRemovedLabels(parsed.removedOptions)
	return parsed, true
}

// definesJob reports whether c has a job called name, of whatever kind.
func (c *Config) definesJob(name string) bool {
	return slices.ContainsFunc(c.jobKinds(), func(jobs jobsOfKind) bool { _, ok := jobs.get(name); return ok })
}

// formerLabelJobs returns the label jobs of c that stay as they are, because
// parsed could not read the labels of the container that defines them.
func (c *Config) formerLabelJobs(parsed *Config) map[jobKey]bool {
	former := make(map[jobKey]bool)
	for key, labels := range parsed.unreadable {
		if parsed.definesJob(key.name) {
			continue
		}
		for _, kind := range labelJobKinds {
			job := jobKey{kind, key.name}
			owner, ok := c.labelOwners[job]
			if ok && slices.ContainsFunc(labels, func(u labelValueError) bool { return u.container == owner }) {
				former[job] = true
				parsed.labelOwners[job] = owner
			}
		}
	}
	return former
}

// reportLabelErrors logs the labels that parsed could not read, each once
// until it is right again, and reports their jobs in the health check.
func (c *Config) reportLabelErrors(parsed *Config) {
	labels := parsed.labelErrors
	for _, ofJob := range parsed.unreadable {
		labels = append(labels, ofJob...)
	}
	slices.SortFunc(labels, compareLabels)
	for _, u := range labels {
		if !slices.Contains(c.labelErrors, u) {
			c.logger.Error("a container label is ignored: its value does not fit the option. "+
				"A job with this label keeps its former definition, if it has one.",
				"container", u.container, "label", u.label)
		}
	}
	c.labelErrors = labels

	for key, u := range parsed.unreadable {
		if parsed.definesJob(key.name) || !c.labelMayDefine(key.name) {
			continue
		}
		c.refusedMu.Lock()
		if c.loadRefusals == nil {
			c.loadRefusals = make(map[loadRefusalKey]struct{})
		}
		c.loadRefusals[loadRefusalKey{kind: key.kind, source: JobSourceLabel, name: key.name}] = struct{}{}
		c.refusedMu.Unlock()
		c.sh.RecordRefusal(key.name, slices.MinFunc(u, compareLabels))
	}
}

func compareLabels(a, b labelValueError) int {
	return cmp.Or(strings.Compare(a.container, b.container), strings.Compare(a.label, b.label))
}

// labelMayDefine reports whether the scheduler has no job called name, or one
// from a label.
func (c *Config) labelMayDefine(name string) bool {
	holder := c.sh.GetAnyJob(name)
	if holder == nil {
		return true
	}
	s, ok := holder.(interface{ GetJobSource() JobSource })
	return ok && s.GetJobSource() == JobSourceLabel
}

// hostSettingsOf returns what a label job has that only
// allow-host-jobs-from-labels permits: what buildFromDockerContainers takes out
// of the labels while the setting is off.
func hostSettingsOf(j jobConfig) []string {
	var found []string
	add := func(used bool, name string) {
		if used {
			found = append(found, name)
		}
	}
	switch j := j.(type) {
	case *LocalJobConfig:
		add(true, jobLocal)
	case *ComposeJobConfig:
		add(true, jobCompose)
	case *ExecJobConfig:
		add(j.Privileged, "privileged")
		add(len(j.EnvFile) > 0, labelParamEnvFile)
		add(len(j.EnvFrom) > 0, labelParamEnvFrom)
	case *RunJobConfig:
		add(slices.ContainsFunc(j.Volume, isHostVolumeMount), "volume")
		add(slices.ContainsFunc(j.VolumesFrom, func(donor string) bool { return donor != "" }), "volumes-from")
		add(len(j.EnvFile) > 0, labelParamEnvFile)
		add(len(j.EnvFrom) > 0, labelParamEnvFrom)
	case *RunServiceConfig:
		add(slices.ContainsFunc(j.Volume, isHostVolumeMount), "volume")
		add(len(j.EnvFile) > 0, labelParamEnvFile)
		add(len(j.EnvFrom) > 0, labelParamEnvFrom)
	}
	return found
}

// removeForbiddenLabelJobs removes the label jobs that the present value of
// allow-host-jobs-from-labels does not permit. The next reading of the labels
// decides whether a job of the name comes back, with the pause of the old one.
func (c *Config) removeForbiddenLabelJobs() {
	if c.Global.AllowHostJobsFromLabels {
		return
	}
	for _, jobs := range c.jobKinds() {
		for _, name := range jobs.names() {
			j, _ := jobs.get(name)
			settings := hostSettingsOf(j)
			if j.GetJobSource() != JobSourceLabel || len(settings) == 0 {
				continue
			}
			c.logger.Error("SECURITY POLICY VIOLATION: a label job is removed. allow-host-jobs-from-labels is off, and the job needs it",
				"job", name, "uses", strings.Join(settings, ", "))
			jobs.remove(name)
			if c.sh == nil {
				continue // labels that were just read
			}
			disabled := c.pauseOf(name, j) // RemoveJob forgets it
			_ = c.sh.RemoveJob(j)
			c.forgetRefusedChange(name)
			if disabled {
				c.rememberDisabledUnregistered(name)
			}
		}
	}
}

// pauseOf reports whether the job called name is paused, or is to be paused when
// it is registered. A pause of another job that holds the name does not count.
func (c *Config) pauseOf(name string, j core.Job) bool {
	holder := c.sh.GetAnyJob(name)
	return (holder == nil || holder == j) && c.wasDisabled(name)
}

// forgetPausesWithoutJob drops the remembered pauses of names that neither c nor
// the labels define.
func (c *Config) forgetPausesWithoutJob(parsed *Config) {
	c.disabledMu.Lock()
	defer c.disabledMu.Unlock()
	maps.DeleteFunc(c.disabledUnregistered, func(name string, _ bool) bool {
		return !parsed.labelNames[name] && !c.definesJob(name)
	})
}
