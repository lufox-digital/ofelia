// Copyright (c) 2026 Lufox Digital GmbH
// SPDX-License-Identifier: MIT

package core

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/netresearch/ofelia/test"
)

// A run fails with the error that CheckRun returns.
func TestComposeJob_CheckRunMatchesARun(t *testing.T) {
	t.Parallel()
	for _, command := range []string{"sh -c \"a | b\"", "cat ../../x"} {
		job := &ComposeJob{File: "compose.yml", Service: "db"}
		job.Name, job.Command = "job", command
		require.NoError(t, job.Validate())
		want := job.CheckRun()
		require.Error(t, want, command)

		e, err := NewExecution()
		require.NoError(t, err)
		_, err = job.buildCommand(NewContext(NewScheduler(test.NewTestLogger()), job, e))
		require.EqualError(t, err, want.Error())
	}
	assert.NoError(t, (&ComposeJob{File: "compose.yml", Service: "db"}).CheckRun(), "no command")
}

func TestRunServiceJob_CheckRunReportsAMalformedVolume(t *testing.T) {
	t.Parallel()
	require.NoError(t, (&RunServiceJob{Image: "alpine", Volume: []string{"/a:/b:ro", "data:/data"}}).CheckRun())
	require.ErrorIs(t, (&RunServiceJob{Image: "alpine", Volume: []string{"/a:/b", "/a"}}).CheckRun(), ErrInvalidVolume)
}
