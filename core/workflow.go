// Copyright (c) 2025-2026 Lufox Digital GmbH
// SPDX-License-Identifier: MIT

package core

import (
	"cmp"
	"errors"
	"fmt"
	"log/slog"
	"slices"

	"github.com/netresearch/go-cron"
)

// DependencyProvider is implemented by jobs that can declare workflow dependencies.
// BareJob implements this interface, and since ExecJob, RunJob, LocalJob, etc.
// embed BareJob, they automatically satisfy it via promoted methods.
type DependencyProvider interface {
	GetDependencies() []string
	GetOnSuccess() []string
	GetOnFailure() []string
	GetName() string
}

// dependencyEdge represents a single dependency edge to be wired via go-cron.
type dependencyEdge struct {
	child     string // child job name
	parent    string // parent job name
	condition cron.TriggerCondition
	required  bool // from depends-on: the child waits for the parent
	rank      int  // of the job that declares the edge, see sourceRank
}

// JobSource indicates where a job configuration originated from.
type JobSource string

const (
	// JobSourceINI marks a job parsed from a [job-*] section of an INI file.
	JobSourceINI JobSource = "ini"
	// JobSourceLabel marks a job built from a container's ofelia.* labels.
	JobSourceLabel JobSource = "label"
)

// sourceRank orders the sources of jobs by who controls them: the INI file, then
// the API, then container labels.
func sourceRank(j Job) int {
	if sourced, ok := j.(interface{ GetJobSource() JobSource }); ok {
		switch sourced.GetJobSource() {
		case JobSourceINI:
			return 0
		case JobSourceLabel:
			return 2
		}
	}
	return 1
}

// BuildWorkflowDependencies analyzes job dependency configuration and wires
// dependency edges into the go-cron scheduler using AddDependencyByName.
//
// Mapping from ofelia config to go-cron trigger conditions:
//   - depends-on: child.After(parent, OnSuccess) -- wait for parent to succeed
//   - on-success: target.After(source, OnSuccess) -- trigger target when source succeeds
//   - on-failure: target.After(source, OnFailure) -- trigger target when source fails
//
// go-cron handles execution ordering and status tracking natively. The error
// names the links that resolveLinks refused; the others are wired.
func BuildWorkflowDependencies(cronInstance *cron.Cron, jobs []Job, logger *slog.Logger) error {
	links, errs := resolveLinks(jobs, logger)
	return errors.Join(errors.Join(errs...), wireEdges(cronInstance, links, logger))
}

// resolveLinks returns the links between jobs and an error for each link that
// names a missing job or that would close a circle. A job with such a link in
// its depends-on gets no link at all, because it must not start before the job
// that it waits for. The result does not depend on the order of jobs, which
// differs between a start and a reload. Of the links in a circle, the one of the
// source with the highest sourceRank is refused, so a container label cannot
// cost a job of the INI file its link.
func resolveLinks(jobs []Job, logger *slog.Logger) ([]dependencyEdge, []error) {
	edges := collectDependencyEdges(jobs, logger)
	slices.SortFunc(edges, compareEdges)
	links, blocked, errs := validateEdgeTargets(jobs, slices.Compact(edges))
	links = withoutChildren(links, blocked)

	children := map[string][]string{}
	links = slices.DeleteFunc(links, func(e dependencyEdge) bool {
		if reaches(children, e.child, e.parent) {
			errs = append(errs, fmt.Errorf("%w (edge: %s -> %s)", ErrCircularDependency, e.parent, e.child))
			blocked[e.child] = blocked[e.child] || e.required
			return true
		}
		children[e.parent] = append(children[e.parent], e.child)
		return false
	})
	return withoutChildren(links, blocked), errs
}

// compareEdges orders the edges by source, and within a source those from
// depends-on first.
func compareEdges(a, b dependencyEdge) int {
	if a.rank != b.rank {
		return cmp.Compare(a.rank, b.rank)
	}
	if a.required != b.required {
		if a.required {
			return -1
		}
		return 1
	}
	return cmp.Or(cmp.Compare(a.parent, b.parent), cmp.Compare(a.child, b.child), cmp.Compare(a.condition, b.condition))
}

func withoutChildren(edges []dependencyEdge, blocked map[string]bool) []dependencyEdge {
	return slices.DeleteFunc(edges, func(e dependencyEdge) bool { return blocked[e.child] })
}

// reaches reports whether to is from or one of its direct or indirect children.
func reaches(children map[string][]string, from, to string) bool {
	seen := map[string]bool{}
	for queue := []string{from}; len(queue) > 0; queue = queue[1:] {
		if queue[0] == to {
			return true
		}
		if !seen[queue[0]] {
			seen[queue[0]] = true
			queue = append(queue, children[queue[0]]...)
		}
	}
	return false
}

// collectDependencyEdges extracts dependency edges from jobs that implement
// the DependencyProvider interface. BareJob and all types that embed it
// (ExecJob, RunJob, LocalJob, etc.) satisfy DependencyProvider automatically.
func collectDependencyEdges(jobs []Job, logger *slog.Logger) []dependencyEdge {
	var edges []dependencyEdge

	for _, job := range jobs {
		dp, ok := job.(DependencyProvider)
		if !ok {
			continue
		}

		jobName, rank := dp.GetName(), sourceRank(job)

		// depends-on: this job depends on the listed parents succeeding
		for _, parent := range dp.GetDependencies() {
			edges = append(edges, dependencyEdge{
				child:     jobName,
				parent:    parent,
				condition: cron.OnSuccess,
				required:  true,
				rank:      rank,
			})
			logger.Debug(fmt.Sprintf("Workflow edge: %q depends on %q (OnSuccess)", jobName, parent))
		}

		// on-success: listed jobs should run when this job succeeds
		for _, target := range dp.GetOnSuccess() {
			edges = append(edges, dependencyEdge{
				child:     target,
				parent:    jobName,
				condition: cron.OnSuccess,
				rank:      rank,
			})
			logger.Debug(fmt.Sprintf("Workflow edge: %q triggered by %q (OnSuccess)", target, jobName))
		}

		// on-failure: listed jobs should run when this job fails
		for _, target := range dp.GetOnFailure() {
			edges = append(edges, dependencyEdge{
				child:     target,
				parent:    jobName,
				condition: cron.OnFailure,
				rank:      rank,
			})
			logger.Debug(fmt.Sprintf("Workflow edge: %q triggered by %q (OnFailure)", target, jobName))
		}
	}

	return edges
}

// validateEdgeTargets returns the edges between jobs of the jobs slice, the jobs
// whose depends-on names a missing job, and an error for each edge that names
// one.
// This uses the jobs slice rather than cron entries so that @triggered jobs (which may not
// yet be registered in go-cron on current main) are correctly recognized.
func validateEdgeTargets(jobs []Job, edges []dependencyEdge) (valid []dependencyEdge, blocked map[string]bool, errs []error) {
	jobSet := make(map[string]struct{}, len(jobs))
	for _, j := range jobs {
		jobSet[j.GetName()] = struct{}{}
	}
	blocked = map[string]bool{}
	for _, edge := range edges {
		_, child := jobSet[edge.child]
		_, parent := jobSet[edge.parent]
		switch {
		case !child:
			errs = append(errs, fmt.Errorf("%w: dependency target %q not found", ErrJobNotFound, edge.child))
		case !parent:
			blocked[edge.child] = true // only depends-on names a parent
			errs = append(errs, fmt.Errorf("%w: dependency parent %q not found", ErrJobNotFound, edge.parent))
		default:
			valid = append(valid, edge)
		}
	}
	return valid, blocked, errs
}

// wireEdges registers all dependency edges with go-cron via AddDependencyByName.
// An edge that fails does not keep the others from being registered.
func wireEdges(cronInstance *cron.Cron, edges []dependencyEdge, logger *slog.Logger) error {
	var errs []error
	for _, edge := range edges {
		if err := cronInstance.AddDependencyByName(edge.child, edge.parent, edge.condition); err != nil {
			errs = append(errs, fmt.Errorf("%w: failed to add dependency %s -> %s: %w",
				ErrWorkflowInvalid, edge.parent, edge.child, err))
			continue
		}
		logger.Info(fmt.Sprintf("Wired dependency: %s -> %s (%s)", edge.parent, edge.child, edge.condition))
	}
	return errors.Join(errs...)
}

// relink brings the links in go-cron in line with jobs. It returns the errors
// that the last call did not return. The caller holds linkMu.
func (s *Scheduler) relink(jobs []Job) error {
	links, refused := resolveLinks(jobs, slog.New(slog.DiscardHandler))
	wanted, held := map[dependencyEdge]bool{}, map[dependencyEdge]bool{}
	for _, e := range links {
		wanted[e] = true
	}
	s.unwire(func(e dependencyEdge) bool { return !wanted[e] })
	for _, e := range s.links {
		held[e] = true
	}
	added := slices.DeleteFunc(slices.Clone(links), func(e dependencyEdge) bool { return held[e] })
	s.links = links

	known := s.refusedLinks
	s.refusedLinks = map[string]bool{}
	var errs []error
	for _, err := range refused {
		if s.refusedLinks[err.Error()] = true; !known[err.Error()] {
			errs = append(errs, err)
		}
	}
	return errors.Join(errors.Join(errs...), wireEdges(s.cron, added, s.Logger))
}

// unwire removes the links that drop selects from go-cron. The caller holds
// linkMu.
func (s *Scheduler) unwire(drop func(dependencyEdge) bool) {
	pairs := map[[2]string]bool{}
	for _, e := range s.links {
		if pair := [2]string{e.child, e.parent}; drop(e) && !pairs[pair] {
			pairs[pair] = true // go-cron drops every condition of the pair
			_ = s.cron.RemoveDependencyByName(e.child, e.parent)
		}
	}
	s.links = slices.DeleteFunc(slices.Clone(s.links), func(e dependencyEdge) bool { return pairs[[2]string{e.child, e.parent}] })
}

// unlink removes the links of a job that is about to be removed, and all links
// of the jobs that wait for it: without this, the end of its canceled run would
// start them after their other parents alone. The caller holds linkMu.
func (s *Scheduler) unlink(name string) {
	waiting := map[string]bool{name: true}
	for _, e := range s.links {
		if e.required && e.parent == name {
			waiting[e.child] = true
		}
	}
	s.unwire(func(e dependencyEdge) bool { return e.parent == name || waiting[e.child] })
}

// relinkRunning relinks after a change of the registered jobs, once Start has
// linked them. A reload replaces a changed job by removing and adding it, so a
// missing job is no reason for a warning here. The caller holds linkMu.
func (s *Scheduler) relinkRunning() {
	if !s.dependenciesWired {
		return
	}
	s.mu.RLock()
	jobs := slices.Clone(s.Jobs)
	s.mu.RUnlock()
	if err := s.relink(jobs); errors.Is(err, ErrCircularDependency) || errors.Is(err, ErrWorkflowInvalid) {
		s.Logger.Warn("a dependent job is not linked and will not start", "error", err)
	}
}
