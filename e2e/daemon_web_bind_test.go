//go:build e2e && unix

// Copyright (c) 2025-2026 Lufox Digital GmbH
// SPDX-License-Identifier: MIT

package e2e

import (
	"net"
	"strings"
	"testing"
)

// A daemon whose web address is taken must not start. It used to log "Web UI
// ready" and "Ofelia is now running" because its readiness probe reached
// whatever already listened there, and run without a web UI of its own.
func TestE2E_Daemon_WebAddressTakenFailsStartup(t *testing.T) {
	t.Parallel()

	taken, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("occupy a port: %v", err)
	}
	defer taken.Close()
	addr := taken.Addr().String()

	configPath := writeConfig(t, `[global]
  log-level = info

[job-local "hello"]
  schedule = @every 30s
  command = echo hi
`)

	stdout, stderr, runErr := runCommand(t, "daemon", "--config="+configPath, "--enable-web", "--web-address="+addr)
	assertExitCode(t, runErr, 1, stdout, stderr)

	out := stdout + stderr
	if !strings.Contains(out, "web server startup failed") || !strings.Contains(out, addr) {
		t.Errorf("expected a startup failure naming %s, got:\nstdout=%s\nstderr=%s", addr, stdout, stderr)
	}
	if strings.Contains(out, "Ofelia is now running") {
		t.Errorf("daemon reported running with its web address taken:\nstdout=%s\nstderr=%s", stdout, stderr)
	}
}
