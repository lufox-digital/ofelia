// Copyright (c) 2025-2026 Lufox Digital GmbH
// SPDX-License-Identifier: MIT

package cli

import (
	"context"
	"runtime"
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
// loader opens the files, so a path on a share or naming a device must be
// refused before loading: on Windows, opening a path on a share sends the
// user's credentials to its server. Every other path reaches the loader as
// before; the full path check applies when a job runs.
func TestComposeProject_RefusedPathNeverReachesLoader(t *testing.T) {
	type pathCase struct {
		section string
		wantErr []string
	}
	cases := map[string]pathCase{
		"accepted paths are loaded":       {"file = compose.yaml\nenv-file = shop.env\nproject-directory = ../srv\n", nil},
		"env file in /etc":                {"file = compose.yaml\nenv-file = /etc/shop/app.env\n", nil},
		"file with a space":               {"file = /srv/My Stack/compose.yaml\n", nil},
		"file with a plus":                {"file = /srv/app+prod/compose.yaml\n", nil},
		"project directory two levels up": {"file = compose.yaml\nproject-directory = ../../srv\n", nil},
	}
	if runtime.GOOS == "windows" {
		cases["file on a share"] = pathCase{
			"file = \\\\evil.example\\s\\compose.yaml\n",
			[]string{"invalid compose file path", "network share or device"},
		}
		cases["env file on a share"] = pathCase{
			"file = compose.yaml\nenv-file = //evil.example/s/.env\n",
			[]string{"invalid compose env file path", "network share or device"},
		}
		cases["project directory in the device namespace"] = pathCase{
			"file = compose.yaml\nproject-directory = \\\\.\\pipe\\x\n",
			[]string{"invalid compose project directory", "network share or device"},
		}
		cases["drive-relative device"] = pathCase{
			"file = C:NUL\n",
			[]string{"invalid compose file path", "reserved device"},
		}
		cases["second file of a merge is a device"] = pathCase{
			"file = compose.yaml\nfile = C:\\srv\\CON\n",
			[]string{"invalid compose file path", "reserved device"},
		}
	}
	for name, tc := range cases {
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

			if tc.wantErr == nil {
				assert.Len(t, loader.specs, 2, "the load and the reload poll reach the loader")
				assert.False(t, handler.HasError("rejected"))
				return
			}
			for _, want := range tc.wantErr {
				assert.True(t, handler.HasError(want), "the rejection names %q", want)
			}
			assert.Empty(t, loader.specs, "a refused path must reach neither the load nor the reload poll")
			assert.False(t, changed, "an unchanged refusal must not reload on every poll")
		})
	}
}
