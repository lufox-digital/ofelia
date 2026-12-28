// Copyright (c) 2026 Lufox Digital GmbH
// SPDX-License-Identifier: MIT

package cli

import (
	"fmt"
	"maps"
	"slices"

	"github.com/netresearch/ofelia/core"
)

// jobKey names a job of one kind, such as "run".
type jobKey struct{ kind, name string }

// jobsOfKind gives access to the job map of one kind without its type.
type jobsOfKind struct {
	kind   string
	names  func() []string
	get    func(name string) (jobConfig, bool)
	set    func(name string, j jobConfig)
	remove func(name string)
}

func newJobsOfKind[J jobConfig](kind string, jobs map[string]J) jobsOfKind {
	return jobsOfKind{
		kind:  kind,
		names: func() []string { return slices.Sorted(maps.Keys(jobs)) },
		get: func(name string) (jobConfig, bool) {
			if j, ok := jobs[name]; ok {
				return j, true
			}
			return nil, false // not a nil J, which would be a jobConfig other than nil
		},
		set: func(name string, j jobConfig) {
			if typed, ok := j.(J); ok {
				jobs[name] = typed
			}
		},
		remove: func(name string) { delete(jobs, name) },
	}
}

// jobKinds returns the job maps of c in the order of registerAllJobs.
func (c *Config) jobKinds() []jobsOfKind {
	return []jobsOfKind{
		newJobsOfKind("exec", c.ExecJobs),
		newJobsOfKind("run", c.RunJobs),
		newJobsOfKind("local", c.LocalJobs),
		newJobsOfKind("service", c.ServiceJobs),
		newJobsOfKind("compose", c.ComposeJobs),
	}
}

// retypedJob is a job name whose definitions a reload replaces by definitions
// of other kinds.
type retypedJob struct {
	name   string
	source JobSource
	old    []jobsOfKind // the kinds that have a job of source under the name
	next   []jobOffer   // the new definitions, in the order of jobKinds
	holder core.Job     // the job that runs, one of the old ones or a label job, or nil
}

// jobOffer is a new definition of a retypedJob.
type jobOffer struct {
	jobs     jobsOfKind // the live jobs of its kind
	job      jobConfig
	labelJob jobConfig // the label job of that kind that an INI job is preferred to, or nil
}

// replaceRetypedJobs replaces each job of source that parsed defines under the
// same name as another kind. syncJobMap sees one kind at a time: it would
// offer the new job to the scheduler while the old one still holds the name.
// It returns the jobs that syncJobMap must leave alone.
func (c *Config) replaceRetypedJobs(parsed *Config, source JobSource) map[jobKey]bool {
	settled := make(map[jobKey]bool)
	for _, r := range c.retypedJobs(parsed, source) {
		c.forgetLoadRefusals(r.name) // each new definition reports its own
		accepted := c.offerRetypedJobs(r, settled)
		for _, jobs := range r.old {
			if accepted || r.holder == nil {
				jobs.remove(r.name)
			} else {
				settled[jobKey{jobs.kind, r.name}] = true
			}
		}
	}
	return settled
}

// offerRetypedJobs offers the new definitions of r to the scheduler, until one
// is accepted, and reports whether one was. If none is, the job that runs
// stays, as after a refused change within one kind.
func (c *Config) offerRetypedJobs(r retypedJob, settled map[jobKey]bool) bool {
	for _, offer := range r.next {
		settled[jobKey{offer.jobs.kind, r.name}] = true
		assembled, accepted := c.offerRetypedJob(r, offer)
		if accepted || (assembled && r.holder == nil) {
			offer.jobs.set(r.name, offer.job)
		}
		if accepted {
			return true
		}
	}
	return false
}

// retypedJobs returns the names of source that parsed defines only as other
// kinds than c does.
func (c *Config) retypedJobs(parsed *Config, source JobSource) []retypedJob {
	names := make(map[string]bool)
	current, next := c.jobKinds(), parsed.jobKinds()
	for _, jobs := range current {
		for _, name := range jobs.names() {
			names[name] = true
		}
	}
	var found []retypedJob
	for _, name := range slices.Sorted(maps.Keys(names)) {
		r := retypedJob{name: name, source: source, holder: c.sh.GetAnyJob(name)}
		if r.addDefinitions(current, next) {
			found = append(found, r)
		}
	}
	return found
}

// addDefinitions fills r with the old and the new definitions of its name. It
// reports false for a name that syncJobMap handles: one that keeps a kind, one
// without an old or a new definition, or one that another job holds, such as a
// job of the web API.
func (r *retypedJob) addDefinitions(current, next []jobsOfKind) bool {
	known := []core.Job{nil} // the jobs that can hold the name
	for i, jobs := range current {
		present, exists := jobs.get(r.name)
		newJob, defined := next[i].get(r.name)
		old := exists && (present.GetJobSource() == r.source || present.GetJobSource() == "")
		switch {
		case defined && exists && (old || r.source != JobSourceINI):
			return false
		case defined:
			r.next = append(r.next, jobOffer{jobs: jobs, job: newJob, labelJob: present})
		case old:
			r.old = append(r.old, jobs)
		default:
			continue
		}
		if exists {
			known = append(known, present)
		}
	}
	return len(r.old) > 0 && len(r.next) > 0 && slices.Contains(known, r.holder)
}

// offerRetypedJob registers the new definition in place of the job that runs.
// It reports whether the definition assembles, and whether it was accepted.
func (c *Config) offerRetypedJob(r retypedJob, offer jobOffer) (assembled, accepted bool) {
	job := offer.job
	if err := reportLoadRefusals(c, c.assembleJob, offer.jobs.kind, r.source)(r.name, job); err != nil {
		c.logger.Error(msgJobConfigError, "job", r.name, "error", err)
		return false, false
	}
	job.SetJobSource(r.source)
	newHash, err := job.Hash()
	if err != nil {
		c.logger.Error(fmt.Sprintf("hash calculation failed: %v", err))
		return false, false
	}
	if err := c.sh.Precheck(r.name, job.GetSchedule()); err != nil {
		running := r.holder
		if running == nil {
			running = job // it does not run, and the message says so
		}
		c.reportRefusedChange(r.name, newHash, running, err)
		return true, false
	}
	c.forgetRefusedChange(r.name)
	if offer.labelJob != nil {
		c.logger.Warn(fmt.Sprintf("overriding label-defined %s job %q with INI job", offer.jobs.kind, r.name))
	}
	disabled := c.wasDisabled(r.name) // RemoveJob forgets it
	if r.holder != nil {
		_ = c.sh.RemoveJob(r.holder)
	}
	job.buildMiddlewares(c.logger, c.getWebhookManager())
	c.registerJobAs(r.name, job, disabled)
	return true, true
}
