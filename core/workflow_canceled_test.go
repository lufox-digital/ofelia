// Copyright (c) 2026 Lufox Digital GmbH
// SPDX-License-Identifier: MIT

package core

import (
	"log/slog"
	"testing"
	"time"

	"github.com/netresearch/go-cron"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// A workflow that a scheduler stop interrupted must not count as "success",
// "skipped" or "mixed"; a failure that was already recorded still wins.
func TestWorkflowStatus_Canceled(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name    string
		results []cron.JobResult
		want    string
	}{
		{"only canceled", []cron.JobResult{cron.ResultCanceled}, workflowStatusCanceled},
		{"after a success", []cron.JobResult{cron.ResultSuccess, cron.ResultCanceled}, workflowStatusCanceled},
		{"with a skipped child", []cron.JobResult{cron.ResultCanceled, cron.ResultSkipped}, workflowStatusCanceled},
		{
			"with success and skipped",
			[]cron.JobResult{cron.ResultSuccess, cron.ResultCanceled, cron.ResultSkipped},
			workflowStatusCanceled,
		},
		{"after a failure", []cron.JobResult{cron.ResultFailure, cron.ResultCanceled}, workflowStatusFailure},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			results := make(map[cron.EntryID]cron.JobResult, len(tt.results))
			for i, r := range tt.results {
				results[cron.EntryID(i+1)] = r
			}
			assert.Equal(t, tt.want, workflowStatus(results))
		})
	}
}

// workflowStopRecorder hands over the status of the first completed workflow.
type workflowStopRecorder struct {
	mockMetricsRecorder
	status chan string
}

func (r *workflowStopRecorder) RecordJobStart(string)                   {}
func (r *workflowStopRecorder) RecordJobComplete(string, float64, bool) {}
func (r *workflowStopRecorder) RecordJobScheduled(string)               {}
func (r *workflowStopRecorder) RecordWorkflowComplete(root, status string) {
	r.status <- root + ": " + status
}

// Stopping the scheduler while a workflow's root job runs records the workflow
// as canceled.
func TestScheduler_StopRecordsCanceledWorkflow(t *testing.T) {
	t.Parallel()

	recorder := &workflowStopRecorder{status: make(chan string, 1)}
	s := NewSchedulerWithOptions(slog.New(slog.DiscardHandler), recorder, 0)

	started, release := make(chan struct{}), make(chan struct{})
	root, err := s.cron.AddFunc(TriggeredSchedule, func() { close(started); <-release }, cron.WithName("root"))
	require.NoError(t, err)
	child, err := s.cron.AddFunc(TriggeredSchedule, func() {}, cron.WithName("child"))
	require.NoError(t, err)
	require.NoError(t, s.cron.AddDependency(child, root, cron.OnSuccess))

	s.cron.Start()
	require.NoError(t, s.cron.TriggerEntry(root))
	<-started
	stopped := s.cron.Stop()
	close(release)
	<-stopped.Done()

	select {
	case got := <-recorder.status:
		assert.Equal(t, "root: "+workflowStatusCanceled, got)
	case <-time.After(5 * time.Second):
		t.Fatal("the interrupted workflow was not recorded")
	}
}
