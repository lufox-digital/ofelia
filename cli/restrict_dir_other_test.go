// Copyright (c) 2025-2026 Lufox Digital GmbH
// SPDX-License-Identifier: MIT

//go:build !windows

package cli

import (
	"os"
	"testing"

	"github.com/stretchr/testify/require"
)

// restrictDir takes access to dir away until the test ends: with listOnly
// the directory stays enterable but cannot be listed (mode 0311), otherwise
// it can be neither entered nor listed (mode 0000).
func restrictDir(t *testing.T, dir string, listOnly bool) {
	t.Helper()
	mode := os.FileMode(0o000)
	if listOnly {
		mode = 0o311
	}
	require.NoError(t, os.Chmod(dir, mode))
	t.Cleanup(func() { _ = os.Chmod(dir, 0o700) })
}
