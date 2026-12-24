//go:build e2e && unix

// Copyright (c) 2026 Lufox Digital GmbH
// SPDX-License-Identifier: MIT

package e2e

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// TestE2E_DependentJobs runs a job that succeeds and one that fails, one by
// schedule and one through the web API, and looks which dependent jobs ran.
func TestE2E_DependentJobs(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()
	job := func(name, schedule, command, extra string) string {
		return "[job-local \"" + name + "\"]\nschedule = " + schedule + "\ncommand = " + command + "\n" + extra + "\n"
	}
	dependents := func(parent string) string {
		config := ""
		for _, kind := range []string{"on-success", "on-failure"} {
			config += job(parent+"-"+kind, "@triggered", "touch "+filepath.Join(dir, parent+"-"+kind), "")
		}
		return config + job(parent+"-depends-on", "@triggered", "touch "+filepath.Join(dir, parent+"-depends-on"), "depends-on = "+parent)
	}
	refs := func(parent string) string {
		return "on-success = " + parent + "-on-success\non-failure = " + parent + "-on-failure\n"
	}
	configPath := writeConfig(t, "[global]\nenable-web = true\nenable-metrics = true\n"+
		job("good", "@triggered", "true", refs("good"))+dependents("good")+
		job("bad", "@every 2s", "false", refs("bad")+"max-retries = 1\nretry-delay-ms = 50")+dependents("bad"))
	addr := reserveLoopbackAddr(t)
	daemon := startDaemon(t, configPath, "--web-address="+addr)
	defer daemon.shutdown(t, 10*time.Second)

	runJob(t, addr, "good")
	ran := func() string {
		entries, err := os.ReadDir(dir)
		if err != nil {
			t.Fatal(err)
		}
		names := make([]string, 0, len(entries))
		for _, e := range entries {
			names = append(names, e.Name())
		}
		return strings.Join(names, " ")
	}
	const want = "bad-on-failure good-depends-on good-on-success"
	for deadline := time.Now().Add(15 * time.Second); ran() != want; time.Sleep(50 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatalf("the dependent jobs %q ran, want %q\nstdout=%s", ran(), want, daemon.stdout.String())
		}
	}
	// A second run of the failing job starts no other job either.
	time.Sleep(2500 * time.Millisecond)
	if got := ran(); got != want {
		t.Errorf("the dependent jobs %q ran, want %q", got, want)
	}
	waitForSamples(t, daemon, addr, map[string]float64{"ofelia_cron_jobs_panicked_total": 0})
}
