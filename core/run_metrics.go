// Copyright (c) 2026 Lufox Digital GmbH
// SPDX-License-Identifier: MIT

package core

import "time"

// JobRunRecorder is implemented by a MetricsRecorder that also counts the runs
// of jobs. RecordJobStart and RecordJobComplete come from the go-cron hooks:
// they count every dispatch, a skipped one included, never see a panic that
// the scheduler recovers, and are called on goroutines of their own, so a
// completion can arrive before its start. The scheduler calls the methods here
// in order, on the goroutine of the run.
type JobRunRecorder interface {
	// RecordRunStart counts a run as in progress. One call of RecordRunEnd or
	// RecordRunSkipped follows.
	RecordRunStart()
	// RecordRunEnd records a run that ended. A run that panicked also failed.
	RecordRunEnd(durationSeconds float64, failed, panicked bool)
	// RecordRunSkipped records that a middleware skipped the run, for example
	// because of no-overlap.
	RecordRunSkipped()
	// RecordRetryDelay records how long a run waited before a retry that then
	// started.
	RecordRetryDelay(seconds float64)
}

// observeRun records that the run of e started and returns the function that
// records its end. The caller defers it, so a run that panics is recorded too.
func (s *Scheduler) observeRun(e *Execution) func(panicked bool) {
	s.mu.RLock()
	recorder, ok := s.metricsRecorder.(JobRunRecorder)
	s.mu.RUnlock()
	if !ok {
		return func(bool) {} // without metrics there is nothing to record
	}
	recorder.RecordRunStart()
	start := time.Now()
	return func(panicked bool) {
		switch {
		case panicked:
			recorder.RecordRunEnd(time.Since(start).Seconds(), true, true)
		case e.Skipped:
			recorder.RecordRunSkipped()
		default:
			recorder.RecordRunEnd(e.Duration.Seconds(), e.Failed, false)
		}
	}
}
