//go:build e2e && unix

// Copyright (c) 2026 Lufox Digital GmbH
// SPDX-License-Identifier: MIT

package e2e

import (
	"io"
	"net/http"
	"os"
	"strconv"
	"strings"
	"testing"
	"time"
)

// scrape returns the body of GET /metrics and its samples by series.
func scrape(t *testing.T, addr string) (string, map[string]float64) {
	t.Helper()
	resp, err := http.Get("http://" + addr + "/metrics")
	if err != nil {
		t.Fatalf("GET /metrics: %v", err)
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(resp.Body)
	if err != nil {
		t.Fatalf("read /metrics: %v", err)
	}
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("GET /metrics: %s\n%s", resp.Status, body)
	}
	samples := map[string]float64{}
	for line := range strings.Lines(string(body)) {
		line = strings.TrimSpace(line)
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		series, raw, ok := strings.Cut(line, " ")
		value, err := strconv.ParseFloat(raw, 64)
		if !ok || err != nil {
			t.Fatalf("malformed sample %q", line)
		}
		samples[series] = value
	}
	return string(body), samples
}

// waitForSamples scrapes until every wanted series has its value.
func waitForSamples(t *testing.T, daemon *daemonProcess, addr string, want map[string]float64) string {
	t.Helper()
	deadline := time.Now().Add(15 * time.Second)
	for {
		body, got := scrape(t, addr)
		missing := ""
		for series, value := range want {
			if v, ok := got[series]; !ok || v != value {
				missing += series + " "
			}
		}
		if missing == "" {
			return body
		}
		if time.Now().After(deadline) {
			t.Fatalf("not at the wanted value: %s\n%s\nstdout=%s", missing, body, daemon.stdout.String())
		}
		// The rate limiter allows 100 requests per minute.
		time.Sleep(500 * time.Millisecond)
	}
}

func runJob(t *testing.T, addr, name string) {
	t.Helper()
	resp, err := http.Post("http://"+addr+"/api/jobs/run", "application/json",
		strings.NewReader(`{"name":"`+name+`"}`))
	if err != nil {
		t.Fatalf("run %s: %v", name, err)
	}
	defer resp.Body.Close()
	if resp.StatusCode >= http.StatusBadRequest {
		t.Fatalf("run %s: %s", name, resp.Status)
	}
}

// TestE2E_Metrics scrapes the built daemon before and after runs and across a
// configuration reload.
func TestE2E_Metrics(t *testing.T) {
	t.Parallel()

	const config = `[global]
enable-web = true
enable-metrics = true

[docker]
config-poll-interval = 1s

[job-local "e2e-succeeds"]
schedule = @triggered
command = sleep 0.2

[job-local "e2e-fails"]
schedule = @triggered
command = false

[job-local "e2e-parent"]
schedule = @every 2s
command = true

[job-local "e2e-child"]
schedule = @triggered
command = true
depends-on = e2e-parent
`
	configPath := writeConfig(t, config)
	addr := reserveLoopbackAddr(t)
	daemon := startDaemon(t, configPath, "--web-address="+addr)
	defer daemon.shutdown(t, 10*time.Second)

	_, before := scrape(t, addr)
	if before["ofelia_up"] != 1 || before["ofelia_jobs_failed_total"] != 0 {
		t.Errorf("before a run: up=%v failed=%v", before["ofelia_up"], before["ofelia_jobs_failed_total"])
	}
	if before["ofelia_docker_operations_total"] == 0 {
		t.Error("the startup ping of the Docker daemon is not counted")
	}

	runJob(t, addr, "e2e-succeeds")
	runJob(t, addr, "e2e-fails")
	waitForSamples(t, daemon, addr, map[string]float64{"ofelia_jobs_failed_total": 1})

	deadline := time.Now().Add(15 * time.Second)
	for {
		_, now := scrape(t, addr)
		if now["ofelia_workflow_completions_total"] >= 1 && now["ofelia_workflow_job_results_total"] >= 2 {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("the workflow was not counted: %v", now)
		}
		time.Sleep(500 * time.Millisecond)
	}

	// The reload removes the scheduled workflow and adds a failing job.
	reloaded := strings.Replace(config[:strings.Index(config, "[job-local \"e2e-parent\"]")],
		"[global]\n", "[global]\nmax-runtime = 1h\n", 1) +
		"[job-local \"e2e-added\"]\nschedule = @triggered\ncommand = false\n"
	if err := os.WriteFile(configPath, []byte(reloaded), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := daemon.waitForLog(`registered \"e2e-added\"`, 10*time.Second); err != nil {
		t.Fatalf("reload: %v\nstdout=%s", err, daemon.stdout.String())
	}
	// A run of e2e-parent or e2e-child that the reload cancels counts as failed,
	// so the count is read once no run is left.
	waitForSamples(t, daemon, addr, map[string]float64{"ofelia_jobs_running": 0})
	_, settled := scrape(t, addr)
	failed := settled["ofelia_jobs_failed_total"]
	runJob(t, addr, "e2e-added")
	body := waitForSamples(t, daemon, addr, map[string]float64{"ofelia_jobs_failed_total": failed + 1, "ofelia_jobs_running": 0})

	_, after := scrape(t, addr)
	if total, count := after["ofelia_jobs_total"], after["ofelia_job_duration_seconds_count"]; total < 5 || total != count {
		t.Errorf("ofelia_jobs_total %v, ofelia_job_duration_seconds_count %v; want the same number, at least 5", total, count)
	}
	if sum := after["ofelia_job_duration_seconds_sum"]; sum < 0.2 {
		t.Errorf("ofelia_job_duration_seconds_sum %v does not include the run of 0.2 s", sum)
	}
	if strings.Contains(body, "e2e-") || strings.Contains(body, "sleep") {
		t.Errorf("the metrics name a job or a command:\n%s", body)
	}
}
