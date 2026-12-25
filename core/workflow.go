// Copyright (c) 2025-2026 Lufox Digital GmbH
// SPDX-License-Identifier: MIT

package core

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"log/slog"
	"slices"
	"strings"
	"time"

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
	direct    bool // the child is missing or has a depends-on, so go-cron does not get the link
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
// go-cron starts a job only when all its parents match, so it gets the links that
// chainEdges selects; the scheduler starts the targets of the others itself
// (jobWrapper.startNamedJobs). The error names the links that resolveLinks
// refused.
func BuildWorkflowDependencies(cronInstance *cron.Cron, jobs []Job, logger *slog.Logger) error {
	links, errs := resolveLinks(jobs, logger)
	return errors.Join(errors.Join(errs...), wireEdges(cronInstance, chainEdges(links), logger))
}

// resolveLinks returns the links between jobs and an error for each link that
// names a missing job or that would close a circle. A job with such a link in
// its depends-on gets none of its depends-on links, because it must not start
// before the job that it waits for. The result does not depend on the order of
// jobs, which differs between a start and a reload. Of the links in a circle, the
// one of the source with the highest sourceRank is refused, so a container label
// cannot cost a job of the INI file its link.
func resolveLinks(jobs []Job, logger *slog.Logger) ([]dependencyEdge, []error) {
	edges := collectDependencyEdges(jobs, logger)
	slices.SortFunc(edges, compareEdges)
	waits := map[string]bool{}
	for _, e := range edges {
		waits[e.child] = waits[e.child] || e.required
	}
	for i, e := range edges {
		edges[i].direct = !e.required && waits[e.child]
	}
	links, blocked, errs := validateEdgeTargets(jobs, slices.Compact(edges))
	links = withoutBlocked(links, blocked)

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
	return withoutBlocked(links, blocked), errs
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

func withoutBlocked(edges []dependencyEdge, blocked map[string]bool) []dependencyEdge {
	return slices.DeleteFunc(edges, func(e dependencyEdge) bool { return e.required && blocked[e.child] })
}

// chainEdges returns the links that go-cron gets: all from depends-on, and for a
// job without depends-on the first one that names it in on-success or on-failure.
// That one keeps the job in the chain of runs that a depends-on looks at. It is
// the first by source, so a container label cannot take a job out of a chain of
// the INI file.
func chainEdges(links []dependencyEdge) []dependencyEdge {
	linked := map[string]bool{}
	return slices.DeleteFunc(slices.Clone(links), func(e dependencyEdge) bool {
		if e.required {
			return false
		}
		drop := e.direct || linked[e.child]
		linked[e.child] = true
		return drop
	})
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

// validateEdgeTargets returns the edges with a parent in the jobs slice, the jobs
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
			edge.direct = true
			valid = append(valid, edge)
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
	all, refused := resolveLinks(jobs, slog.New(slog.DiscardHandler))
	links := chainEdges(all)
	s.starts = slices.DeleteFunc(all, func(e dependencyEdge) bool { return e.required })
	s.warnJoins()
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

// warnJoins says once per job that a job which several jobs name in on-success
// runs after each of them. The caller holds linkMu.
func (s *Scheduler) warnJoins() {
	parents := map[string][]string{}
	for _, link := range s.starts {
		if link.condition == cron.OnSuccess {
			parents[link.child] = append(parents[link.child], link.parent)
		}
	}
	for child, names := range parents {
		if len(names) > 1 && !slices.Equal(s.joins[child], names) {
			s.Logger.Warn("several jobs name this job in on-success: it runs after each of them; "+
				"to run it once after all of them, name them in its depends-on", "job", child, "named-by", names)
		}
	}
	s.joins = parents
}

// startNamedJobs starts the jobs that w names in on-success or on-failure, unless
// go-cron does it, because they belong to the chain of this run. A canceled run
// starts none: a removal or replacement of its job cancels it before the links of
// a new job with the same name are in s.starts, so the check holds linkMu.
func (w *jobWrapper) startNamedJobs(ctx context.Context, result cron.JobResult) {
	s, name := w.s, w.j.GetName()
	s.linkMu.Lock()
	links := slices.DeleteFunc(slices.Clone(s.starts), func(e dependencyEdge) bool {
		return e.parent != name || !e.condition.Matches(result)
	})
	canceled := ctx.Err() != nil
	s.linkMu.Unlock()
	if canceled || len(links) == 0 {
		return
	}
	chain := s.cron.WorkflowStatus(cron.WorkflowExecutionID(ctx))
	for _, link := range links {
		if !s.claimChainStart(chain, link) {
			s.startNamedJob(link)
		}
	}
}

// chainStart is a start of a job that the scheduler left to go-cron.
type chainStart struct {
	link dependencyEdge
	ran  bool
}

// claimChainStart reports whether the scheduler leaves the start of the child of
// link in chain to go-cron, and records that. go-cron starts a job once per
// chain, and only if link is the one that it has for the child. A link can move
// to another parent before go-cron handles the end of the run: admitChainRun
// refuses a start that is not recorded, and settleChain makes up for one that
// did not happen.
func (s *Scheduler) claimChainStart(chain *cron.WorkflowExecution, link dependencyEdge) bool {
	if chain == nil {
		return false
	}
	child := s.cron.EntryByName(link.child)
	result, ok := chain.Results[child.ID]
	only := []cron.Dependency{{ParentID: s.cron.EntryByName(link.parent).ID, Condition: link.condition}}
	if !ok || result != cron.ResultPending || child.Paused || !slices.Equal(s.cron.Dependencies(child.ID), only) {
		return false
	}
	s.linkMu.Lock()
	defer s.linkMu.Unlock()
	if s.chains[chain.ID][link.child] != nil {
		return false
	}
	if s.chains[chain.ID] == nil {
		s.chains[chain.ID] = map[string]*chainStart{}
	}
	s.chains[chain.ID][link.child] = &chainStart{link: link}
	return true
}

// admitChainRun reports whether the run of ctx may start. It refuses a run that
// go-cron started in a chain for a link from on-success or on-failure without a
// claim, because the scheduler has started the job for that link itself. For a job
// with depends-on, every job that it names must have succeeded in the chain: while
// a reload replaces one of them, go-cron has only the links to the others.
func (w *jobWrapper) admitChainRun(ctx context.Context) bool {
	info, _ := cron.RunInfoFromContext(ctx)
	s, name := w.s, w.j.GetName()
	chain := s.cron.WorkflowStatus(cron.WorkflowExecutionID(ctx))
	_, own := s.starters.Load(startedAt(name, info.ScheduledTime))
	if info.Trigger != cron.TriggerDependency || chain == nil || own {
		return true
	}
	s.linkMu.Lock()
	start := s.chains[chain.ID][name]
	if start != nil {
		start.ran = true
	}
	s.linkMu.Unlock()
	if start != nil {
		return true
	}
	dp, ok := w.j.(DependencyProvider)
	if !ok || len(dp.GetDependencies()) == 0 {
		return false
	}
	for _, parent := range dp.GetDependencies() {
		if chain.Results[s.cron.EntryByName(parent).ID] != cron.ResultSuccess {
			setWorkflowJob(ctx, w)
			w.skip(ctx, "skip: a job in depends-on has not succeeded in this chain of runs", "depends-on", parent)
			return false
		}
	}
	return true
}

// settleChain starts the jobs whose start was left to go-cron and did not happen
// before the chain ended.
func (s *Scheduler) settleChain(id string) {
	s.linkMu.Lock()
	starts := s.chains[id]
	delete(s.chains, id)
	s.linkMu.Unlock()
	for _, start := range starts {
		if !start.ran {
			s.startNamedJob(start.link)
		}
	}
}

// startedAt identifies a run that startNamedJob started.
func startedAt(job string, scheduled time.Time) string {
	return fmt.Sprintf("%d %s", scheduled.UnixNano(), job)
}

// startNamedJob starts the child of link. The scheduled time is unique for the
// child, so its run finds the job that started it (logSkippedStart).
func (s *Scheduler) startNamedJob(link dependencyEdge) {
	info := cron.RunInfo{ScheduledTime: s.now(), Trigger: cron.TriggerDependency}
	for taken := true; taken; {
		info.ScheduledTime = info.ScheduledTime.Add(1)
		_, taken = s.starters.LoadOrStore(startedAt(link.child, info.ScheduledTime), link.parent)
	}
	if err := s.cron.TriggerEntryWithInfoByName(link.child, info); err != nil {
		s.starters.Delete(startedAt(link.child, info.ScheduledTime))
		if !errors.Is(err, cron.ErrNotRunning) { // the daemon stops
			s.Logger.Warn("a named job was not started", "job", link.child, "started-by", link.parent, "error", err)
		}
	}
}

// logSkippedStart names the job behind a run that another job started and that
// was skipped, for example by no-overlap or the job limit.
func (w *jobWrapper) logSkippedStart(ctx context.Context, result cron.JobResult) {
	info, _ := cron.RunInfoFromContext(ctx)
	if info.Trigger != cron.TriggerDependency {
		return
	}
	s, name := w.s, w.j.GetName()
	by, known := s.starters.LoadAndDelete(startedAt(name, info.ScheduledTime))
	if result != cron.ResultSkipped {
		return
	}
	if !known { // go-cron started the run
		var parents []string
		for _, d := range s.cron.DependenciesByName(name) {
			parents = append(parents, s.cron.Entry(d.ParentID).Name)
		}
		by = strings.Join(parents, ", ")
	}
	s.Logger.Warn("a run that another job started was skipped", "job", name, "started-by", by)
}
