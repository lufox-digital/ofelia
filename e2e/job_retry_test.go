//go:build e2e && unix

// Copyright (c) 2026 Lufox Digital GmbH
// SPDX-License-Identifier: MIT

package e2e

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// TestE2E_JobRetries runs jobs that fail twice before they succeed, once by
// schedule and once by hand, with a dependent job and a saved report.
func TestE2E_JobRetries(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()
	reports := filepath.Join(dir, "reports")
	script := filepath.Join(dir, "third-time.sh")
	if err := os.WriteFile(script, []byte(`echo run >> "$1"
n=$(wc -l < "$1")
echo "attempt $n"
[ "$n" -ge 3 ]
`), 0o600); err != nil {
		t.Fatal(err)
	}
	job := func(name, schedule, extra string) string {
		return "[job-local \"" + name + "\"]\nschedule = " + schedule +
			"\ncommand = sh " + script + " " + filepath.Join(dir, name) +
			"\nmax-retries = 3\nretry-delay-ms = 50\nretry-exponential = false\n" + extra + "\n"
	}
	configPath := writeConfig(t, "[global]\nenable-web = true\nenable-metrics = true\n"+
		job("e2e-retry-manual", "@triggered", "save-folder = "+reports)+
		job("e2e-retry-parent", "@every 2s", "")+
		"[job-local \"e2e-retry-child\"]\nschedule = @triggered\ndepends-on = e2e-retry-parent\n"+
		"command = sh -c \"wc -l < "+filepath.Join(dir, "e2e-retry-parent")+" >> "+filepath.Join(dir, "seen-by-child")+"\"\n")
	addr := reserveLoopbackAddr(t)
	daemon := startDaemon(t, configPath, "--web-address="+addr)
	defer daemon.shutdown(t, 10*time.Second)
	lines := func(name string) int {
		data, _ := os.ReadFile(filepath.Join(dir, name))
		return strings.Count(string(data), "\n")
	}

	runJob(t, addr, "e2e-retry-manual")
	for deadline := time.Now().Add(15 * time.Second); lines("seen-by-child") == 0 || lines("e2e-retry-manual") < 3; time.Sleep(50 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatalf("manual job ran %d times, parent %d times, child saw %d\nstdout=%s", lines("e2e-retry-manual"),
				lines("e2e-retry-parent"), lines("seen-by-child"), daemon.stdout.String())
		}
	}
	seen, _ := os.ReadFile(filepath.Join(dir, "seen-by-child"))
	if first, _, _ := strings.Cut(string(seen), "\n"); strings.TrimSpace(first) != "3" {
		t.Errorf("the dependent job started after %s attempts of its parent, want 3", first)
	}
	if n := lines("e2e-retry-manual"); n != 3 {
		t.Errorf("the manual job ran %d times, want 3", n)
	}
	// The report is written after the last attempt has ended, once per run.
	report := func() error {
		saved, err := filepath.Glob(filepath.Join(reports, "*.stdout.log"))
		if err != nil || len(saved) != 1 {
			return fmt.Errorf("%d reports %q (%v), want one", len(saved), saved, err)
		}
		out, err := os.ReadFile(saved[0])
		if err != nil {
			return fmt.Errorf("read the report: %w", err)
		}
		if got := strings.TrimSpace(string(out)); got != "attempt 3" {
			return fmt.Errorf("the report holds %q, want the output of the last attempt", got)
		}
		return nil
	}
	for deadline := time.Now().Add(15 * time.Second); ; time.Sleep(50 * time.Millisecond) {
		err := report()
		if err == nil {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal(err)
		}
	}
	waitForSamples(t, daemon, addr, map[string]float64{
		"ofelia_job_retries_total":             4,
		"ofelia_job_retry_success_total":       2,
		"ofelia_job_retry_failed_total":        2,
		"ofelia_job_retry_delay_seconds_count": 4,
		"ofelia_jobs_failed_total":             0,
	})
}
