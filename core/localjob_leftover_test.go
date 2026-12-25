// Copyright (c) 2026 Lufox Digital GmbH
// SPDX-License-Identifier: MIT

//go:build !windows

package core

import (
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/netresearch/ofelia/core/domain"
)

// A failed attempt of a local job is not repeated while a process that it
// started still runs in its process group.
func TestRetries_LocalJobWithProcessLeft(t *testing.T) {
	t.Parallel()
	for name, tt := range map[string]struct {
		left string // seconds that the background process runs
		runs int
	}{
		"still runs":   {left: "60", runs: 1},
		"ends shortly": {left: "0.2", runs: 4},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			dir := t.TempDir()
			counter, pids := filepath.Join(dir, "runs"), filepath.Join(dir, "pids")
			t.Cleanup(func() { killAll(t, pids) })
			j := &LocalJob{BareJob: retryingBareJob()}
			j.Command = `sh -c "echo run >> ` + counter + `; sleep ` + tt.left + ` >/dev/null 2>&1 & echo $! >> ` + pids + `; exit 3"`
			e := runToEnd(t, j)
			assert.True(t, e.Failed)
			require.ErrorContains(t, e.Error, "local run: exit status 3")
			assertRuns(t, counter, tt.runs)
		})
	}
}

// killAll ends the processes whose IDs path lists.
func killAll(t *testing.T, path string) {
	t.Helper()
	data, err := os.ReadFile(path) //nolint:gosec // test-owned temp file
	require.NoError(t, err)
	for _, line := range strings.Fields(string(data)) {
		pid, err := strconv.Atoi(line)
		require.NoError(t, err)
		_ = syscall.Kill(pid, syscall.SIGKILL)
	}
}

// Without retries, a local job neither waits for a process that it left nor
// marks its error.
func TestLocalJob_WithoutRetriesIgnoresProcessLeft(t *testing.T) {
	pidFile := filepath.Join(t.TempDir(), "child.pid")

	_, err, took := runLocalWithCancel(t,
		`sh -c "sleep 60 >/dev/null 2>&1 & echo $! > `+pidFile+`; exit 3"`, time.Hour)
	child := readPID(t, pidFile)
	t.Cleanup(func() { _ = syscall.Kill(child, syscall.SIGKILL) })

	require.EqualError(t, err, "local run: exit status 3")
	assert.False(t, domain.IsUnrepeatable(err))
	assert.Less(t, took, localJobLeftoverWait)
}
