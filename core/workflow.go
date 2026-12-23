// Copyright (c) 2025-2026 Lufox Digital GmbH
// SPDX-License-Identifier: MIT

package core

import (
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
}

// BuildWorkflowDependencies analyzes job dependency configuration and wires
// dependency edges into the go-cron scheduler using AddDependencyByName.
//
// Mapping from ofelia config to go-cron trigger conditions:
//   - depends-on: child.After(parent, OnSuccess) -- wait for parent to succeed
//   - on-success: target.After(source, OnSuccess) -- trigger target when source succeeds
//   - on-failure: target.After(source, OnFailure) -- trigger target when source fails
//
// go-cron handles cycle detection, execution ordering, and status tracking natively.
func BuildWorkflowDependencies(cronInstance *cron.Cron, jobs []Job, logger *slog.Logger) error {
	edges := collectDependencyEdges(jobs, logger)
	if len(edges) == 0 {
		return nil
	}

	// Validate that all referenced job names exist in the jobs slice.
	// We check the jobs slice rather than cron entries because @triggered jobs
	// may not yet be registered in go-cron (resolved after PR #490 merge).
	edges, missing := validateEdgeTargets(jobs, edges)

	// Wire edges into go-cron
	return errors.Join(missing, wireEdges(cronInstance, edges, logger))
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

		jobName := dp.GetName()

		// depends-on: this job depends on the listed parents succeeding
		for _, parent := range dp.GetDependencies() {
			edges = append(edges, dependencyEdge{
				child:     jobName,
				parent:    parent,
				condition: cron.OnSuccess,
			})
			logger.Debug(fmt.Sprintf("Workflow edge: %q depends on %q (OnSuccess)", jobName, parent))
		}

		// on-success: listed jobs should run when this job succeeds
		for _, target := range dp.GetOnSuccess() {
			edges = append(edges, dependencyEdge{
				child:     target,
				parent:    jobName,
				condition: cron.OnSuccess,
			})
			logger.Debug(fmt.Sprintf("Workflow edge: %q triggered by %q (OnSuccess)", target, jobName))
		}

		// on-failure: listed jobs should run when this job fails
		for _, target := range dp.GetOnFailure() {
			edges = append(edges, dependencyEdge{
				child:     target,
				parent:    jobName,
				condition: cron.OnFailure,
			})
			logger.Debug(fmt.Sprintf("Workflow edge: %q triggered by %q (OnFailure)", target, jobName))
		}
	}

	return edges
}

// validateEdgeTargets returns the edges between jobs of the jobs slice, and an
// error that names every job that is missing there.
// This uses the jobs slice rather than cron entries so that @triggered jobs (which may not
// yet be registered in go-cron on current main) are correctly recognized.
func validateEdgeTargets(jobs []Job, edges []dependencyEdge) ([]dependencyEdge, error) {
	jobSet := make(map[string]struct{}, len(jobs))
	for _, j := range jobs {
		jobSet[j.GetName()] = struct{}{}
	}
	var valid []dependencyEdge
	var errs []error
	for _, edge := range edges {
		_, child := jobSet[edge.child]
		_, parent := jobSet[edge.parent]
		switch {
		case !child:
			errs = append(errs, fmt.Errorf("%w: dependency target %q not found", ErrJobNotFound, edge.child))
		case !parent:
			errs = append(errs, fmt.Errorf("%w: dependency parent %q not found", ErrJobNotFound, edge.parent))
		default:
			valid = append(valid, edge)
		}
	}
	return valid, errors.Join(errs...)
}

// wireEdges registers all dependency edges with go-cron via AddDependencyByName.
// go-cron performs cycle detection and returns ErrCycleDetected if a cycle is found.
// An edge that fails does not keep the others from being registered.
func wireEdges(cronInstance *cron.Cron, edges []dependencyEdge, logger *slog.Logger) error {
	var errs []error
	for _, edge := range edges {
		err := cronInstance.AddDependencyByName(edge.child, edge.parent, edge.condition)
		switch {
		case errors.Is(err, cron.ErrCycleDetected):
			errs = append(errs, fmt.Errorf("%w: %w (edge: %s -> %s)", ErrCircularDependency, err, edge.parent, edge.child))
		case err != nil:
			errs = append(errs, fmt.Errorf("%w: failed to add dependency %s -> %s: %w",
				ErrWorkflowInvalid, edge.parent, edge.child, err))
		default:
			logger.Info(fmt.Sprintf("Wired dependency: %s -> %s (%s)", edge.parent, edge.child, edge.condition))
		}
	}
	return errors.Join(errs...)
}

// linkDependencies links a job that is added after Start to the registered jobs
// that it names in its dependencies or that name it. go-cron drops the links of
// a removed job, and a reload replaces a changed job by removing and adding it.
// A named job that is not registered yet is linked when it is added.
func (s *Scheduler) linkDependencies(j Job) {
	s.mu.RLock()
	wired := s.dependenciesWired
	s.mu.RUnlock()
	if !wired {
		return
	}
	for _, edge := range s.dependencyLinks(j) {
		if err := wireEdges(s.cron, []dependencyEdge{edge}, s.Logger); err != nil {
			s.Logger.Warn("a dependent job is not linked and will not start",
				"job", edge.child, "after", edge.parent, "error", err)
		}
	}
}

// dependencyLinks returns the dependency edges between j and the registered
// jobs.
func (s *Scheduler) dependencyLinks(j Job) []dependencyEdge {
	s.mu.RLock()
	defer s.mu.RUnlock()
	name := j.GetName()
	jobs := []Job{j}
	registered := map[string]bool{name: true}
	for _, other := range s.Jobs {
		if other.GetName() != name {
			jobs = append(jobs, other)
			registered[other.GetName()] = true
		}
	}
	return slices.DeleteFunc(collectDependencyEdges(jobs, slog.New(slog.DiscardHandler)), func(e dependencyEdge) bool {
		return e.child != name && e.parent != name || !registered[e.child] || !registered[e.parent]
	})
}
