// Copyright (c) 2026 Lufox Digital GmbH
// SPDX-License-Identifier: MIT

package docker

import (
	"io/fs"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/require"
)

// The daemon tells a missing Docker socket from a Docker that does not answer
// by this error, and starts without Docker only in the first case (#1049).
func TestPing_MissingSocketIsErrNotExist(t *testing.T) {
	t.Parallel()

	cfg := DefaultConfig()
	cfg.Host = "unix://" + filepath.Join(t.TempDir(), "docker.sock")
	c, err := NewClientWithConfig(cfg)
	require.NoError(t, err)
	t.Cleanup(func() { _ = c.Close() })

	_, err = c.System().Ping(t.Context())

	require.ErrorIs(t, err, fs.ErrNotExist)
}
