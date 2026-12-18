// Copyright (c) 2025-2026 Lufox Digital GmbH
// SPDX-License-Identifier: MIT

package cli

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/netresearch/ofelia/core/composeproject"
	"github.com/netresearch/ofelia/test"
)

// recordingComposeLoader records every spec it is asked to load.
type recordingComposeLoader struct{ specs []composeproject.Spec }

func (r *recordingComposeLoader) Load(_ context.Context, spec composeproject.Spec) (*composeproject.Project, error) {
	r.specs = append(r.specs, spec)
	return &composeproject.Project{Name: spec.Name, Revision: "loaded"}, nil
}

// TestComposeProject_RefusedPathNeverReachesLoader swaps the package loader;
// it must not run in parallel with tests that build compose projects. The
// loader opens the files, so a path the job would refuse at run time must be
// refused before loading: on Windows, opening a path on a share sends the
// user's credentials to its server.
func TestComposeProject_RefusedPathNeverReachesLoader(t *testing.T) {
	for name, tc := range map[string]struct {
		section string
		wantErr string
	}{
		"file on a share":           {"file = \\\\evil.example\\s\\compose.yaml\n", "invalid compose file path"},
		"env file":                  {"file = compose.yaml\nenv-file = /etc/shop.env\n", "invalid compose env file path"},
		"project directory":         {"file = compose.yaml\nproject-directory = ../../srv\n", "invalid compose project directory"},
		"second file of a merge":    {"file = compose.yaml\nfile = /proc/self/environ\n", "invalid compose file path"},
		"accepted paths are loaded": {"file = compose.yaml\nenv-file = shop.env\nproject-directory = ../srv\n", ""},
	} {
		t.Run(name, func(t *testing.T) {
			loader := &recordingComposeLoader{}
			old := composeProjectLoader
			composeProjectLoader = loader
			t.Cleanup(func() { composeProjectLoader = old })
			ini := writeFile(t, t.TempDir(), "ofelia.ini", "[compose-project \"shop\"]\n"+tc.section)
			logger, handler := test.NewTestLoggerWithHandler()

			c, err := BuildFromFile(ini, logger)
			require.NoError(t, err)
			changed := c.composeProjectsChanged()

			if tc.wantErr == "" {
				assert.Len(t, loader.specs, 2, "the load and the reload poll reach the loader")
				assert.False(t, handler.HasError("rejected"))
				return
			}
			assert.True(t, handler.HasError(tc.wantErr), "the project is rejected for its path")
			assert.Empty(t, loader.specs, "a refused path must reach neither the load nor the reload poll")
			assert.False(t, changed, "an unchanged refusal must not reload on every poll")
		})
	}
}
