// Copyright (c) 2025-2026 Lufox Digital GmbH
// SPDX-License-Identifier: MIT

package cli

import (
	"os/exec"
	"testing"

	"github.com/stretchr/testify/require"
)

// restrictDir takes access to dir away until the test ends. Windows ignores
// the permission bits of a directory, so an access control entry denies it
// to everyone instead: with listOnly the listing of dir, otherwise also
// reading the files in it. A file in a directory that cannot be entered on
// Unix stays reachable by its full path on Windows (the right to bypass
// traverse checking), so denying the read of the file is the closest case.
func restrictDir(t *testing.T, dir string, listOnly bool) {
	t.Helper()
	deny := "*S-1-1-0:(OI)(CI)(RX)" // Everyone
	if listOnly {
		deny = "*S-1-1-0:(RD)"
	}
	out, err := exec.Command("icacls", dir, "/deny", deny).CombinedOutput()
	require.NoError(t, err, "icacls: %s", out)
	t.Cleanup(func() {
		if out, err := exec.Command("icacls", dir, "/remove:d", "*S-1-1-0").CombinedOutput(); err != nil {
			t.Errorf("icacls /remove:d: %v: %s", err, out)
		}
	})
}
