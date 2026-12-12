//go:build e2e && unix

// Copyright (c) 2025-2026 Lufox Digital GmbH
// SPDX-License-Identifier: MIT

package e2e

import (
	"errors"
	"net"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// A daemon whose startup fails must not have run any job. The scheduler
// started before the web and pprof addresses were bound, so a run-on-startup
// job was started and then killed when the bind failed (#1024).
func TestE2E_Daemon_FailedBindRunsNoStartupJob(t *testing.T) {
	t.Parallel()

	cases := []struct {
		name   string
		args   func(taken, free string) []string
		expect string
	}{
		{
			// pprof is bound first on a free address: on the old order its
			// readiness probe gave the job tens of milliseconds to start
			// before the web bind failed.
			name: "web address taken",
			args: func(taken, free string) []string {
				return []string{"--enable-pprof", "--pprof-address=" + free, "--enable-web", "--web-address=" + taken}
			},
			expect: "web server startup failed",
		},
		{
			name: "pprof address taken",
			args: func(taken, _ string) []string {
				return []string{"--enable-pprof", "--pprof-address=" + taken}
			},
			expect: "pprof server startup failed",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			held, err := net.Listen("tcp", "127.0.0.1:0")
			if err != nil {
				t.Fatalf("occupy a port: %v", err)
			}
			defer held.Close()
			taken := held.Addr().String()

			marker := filepath.Join(t.TempDir(), "ran")
			configPath := writeConfig(t, `[global]
  log-level = info

[job-local "startup-marker"]
  schedule = @every 1h
  run-on-startup = true
  command = touch `+marker+`
`)

			args := append([]string{"daemon", "--config=" + configPath}, tc.args(taken, reserveLoopbackAddr(t))...)
			stdout, stderr, runErr := runCommand(t, args...)
			assertExitCode(t, runErr, 1, stdout, stderr)

			out := stdout + stderr
			if !strings.Contains(out, tc.expect) || !strings.Contains(out, taken) {
				t.Errorf("expected %q naming %s, got:\nstdout=%s\nstderr=%s", tc.expect, taken, stdout, stderr)
			}
			if strings.Contains(out, "Started - touch") {
				t.Errorf("the run-on-startup job was started although startup failed:\nstdout=%s\nstderr=%s", stdout, stderr)
			}
			// A command that was started may outlive the daemon by a moment.
			time.Sleep(200 * time.Millisecond)
			if _, err := os.Stat(marker); !errors.Is(err, os.ErrNotExist) {
				t.Errorf("the run-on-startup job ran although startup failed (marker stat: %v)", err)
			}
		})
	}
}
