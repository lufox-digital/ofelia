// Copyright (c) 2026 Lufox Digital GmbH
// SPDX-License-Identifier: MIT

package metrics

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// A name in this list needs a caller in the running daemon: a metric nothing
// feeds would be served as a constant zero.
func TestDefaultMetrics_ExactNames(t *testing.T) {
	t.Parallel()
	mc := NewCollector()
	mc.InitDefaultMetrics()

	var names []string
	for line := range strings.Lines(mc.Export()) {
		if rest, ok := strings.CutPrefix(line, "# TYPE "); ok {
			names = append(names, strings.Fields(rest)[0])
		}
	}
	assert.Equal(t, []string{
		"ofelia_container_monitor_events_total",
		"ofelia_container_monitor_fallbacks_total",
		"ofelia_container_monitor_method",
		"ofelia_container_wait_duration_seconds",
		"ofelia_cron_jobs_completed_total",
		"ofelia_cron_jobs_panicked_total",
		"ofelia_cron_jobs_scheduled_total",
		"ofelia_cron_jobs_started_total",
		"ofelia_docker_errors_total",
		"ofelia_docker_operations_total",
		"ofelia_http_request_duration_seconds",
		"ofelia_http_requests_total",
		"ofelia_job_duration_seconds",
		"ofelia_job_retries_total",
		"ofelia_job_retry_delay_seconds",
		"ofelia_job_retry_failed_total",
		"ofelia_job_retry_success_total",
		"ofelia_jobs_failed_total",
		"ofelia_jobs_running",
		"ofelia_jobs_total",
		"ofelia_up",
		"ofelia_workflow_completions_total",
		"ofelia_workflow_job_results_total",
	}, names)
}

// The text format requires cumulative buckets in increasing order, ending with
// +Inf, whose count is the one of _count.
func TestExport_HistogramFormat(t *testing.T) {
	t.Parallel()
	mc := NewCollector()
	mc.RegisterHistogram("h", "Help", []float64{10, 0.5, 2, 1, 300})
	for _, v := range []float64{0.25, 0.5, 1.5, 100, 1000} {
		mc.ObserveHistogram("h", v)
	}

	assert.Equal(t, `# HELP h Help
# TYPE h histogram
h_bucket{le="0.5"} 2
h_bucket{le="1"} 2
h_bucket{le="2"} 3
h_bucket{le="10"} 3
h_bucket{le="300"} 4
h_bucket{le="+Inf"} 5
h_count 5
h_sum 1102.250000

`, mc.Export())
}

func TestRecordRun(t *testing.T) {
	t.Parallel()
	mc := NewCollector()
	mc.InitDefaultMetrics()
	value := func(name string) float64 { return mc.metrics[name].Value }

	for range 4 {
		mc.RecordRunStart()
	}
	require.InDelta(t, 4, value("ofelia_jobs_running"), 0)

	mc.RecordRunSkipped()
	mc.RecordRunEnd(1, false, false)
	mc.RecordRunEnd(2, true, false)
	mc.RecordRunEnd(3, true, true)

	assert.InDelta(t, 0, value("ofelia_jobs_running"), 0)
	assert.InDelta(t, 3, value("ofelia_jobs_total"), 0)
	assert.InDelta(t, 2, value("ofelia_jobs_failed_total"), 0)
	assert.InDelta(t, 1, value("ofelia_cron_jobs_panicked_total"), 0)
	assert.Equal(t, int64(3), mc.metrics["ofelia_job_duration_seconds"].Histogram.Count)
}

// The go-cron hooks also fire for a dispatch that never becomes a run.
func TestDispatchHooksDoNotCountRuns(t *testing.T) {
	t.Parallel()
	mc := NewCollector()
	mc.InitDefaultMetrics()

	mc.RecordJobStart("job")
	assert.InDelta(t, 0, mc.getGaugeValue("ofelia_jobs_running"), 0)
	mc.RecordJobComplete("job", 1, false)
	assert.InDelta(t, 0, mc.getGaugeValue("ofelia_jobs_running"), 0)
	assert.Zero(t, mc.metrics["ofelia_job_duration_seconds"].Histogram.Count)
}

// Without a bound above a run's duration, histogram_quantile answers with the
// highest bound, so the bounds reach the default max-runtime.
func TestRunDurationBucketsReachMaxRuntime(t *testing.T) {
	t.Parallel()
	mc := NewCollector()
	mc.InitDefaultMetrics()
	mc.RecordRunEnd(5*3600, false, false)
	mc.RecordContainerWaitDuration(5 * 3600)

	out := mc.Export()
	for _, name := range []string{"ofelia_job_duration_seconds", "ofelia_container_wait_duration_seconds"} {
		assert.Contains(t, out, name+"_bucket{le=\"7200\"} 0\n")
		assert.Contains(t, out, name+"_bucket{le=\"21600\"} 1\n")
		assert.Contains(t, out, name+"_bucket{le=\"86400\"} 1\n")
	}
}

// ofelia_jobs_total counts finished runs, whoever reports them.
func TestJobMetrics_CountsFinishedRuns(t *testing.T) {
	t.Parallel()
	mc := NewCollector()
	mc.InitDefaultMetrics()
	jm := NewJobMetrics(mc)

	jm.JobStarted("job")
	assert.InDelta(t, 0, mc.metrics["ofelia_jobs_total"].Value, 0)
	jm.JobCompleted("job", true)
	assert.InDelta(t, 1, mc.metrics["ofelia_jobs_total"].Value, 0)
}
