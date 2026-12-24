// Copyright (c) 2026 Lufox Digital GmbH
// SPDX-License-Identifier: MIT

package cli

import (
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/netresearch/ofelia/core"
)

// The wizard accepts a schedule exactly if the scheduler does, and the daemon
// reads it from the file as it was entered.
func TestValidateSchedule_LikeTheScheduler(t *testing.T) {
	t.Parallel()
	for schedule, valid := range map[string]bool{
		"0 2 * * *":             true,
		"*/15 * * * *":          true,
		"30 0 2 * * *":          true, // seconds
		"*/10 * * * * *":        true,
		"0 30 2 1 1 * 2030":     true, // year
		"0 9 * JAN-MAR MON":     true,
		"0 12 * * FRI#3":        true,
		"0 12 * * FRIL":         true,
		"0 12 L * *":            true,
		"H 2 * * *":             true,
		"TZ=UTC 0 2 * * *":      true,
		"@yearly":               true,
		"@annually":             true,
		"@monthly":              true,
		"@weekly":               true,
		"@daily":                true,
		"@midnight":             true,
		"@hourly":               true,
		"@every 1h30m":          true,
		"@triggered":            true,
		"@manual":               true,
		"@none":                 true,
		"":                      false,
		"   ":                   false,
		"* * *":                 false,
		"60 * * * *":            false,
		"60 0 2 * * *":          false, // second 60
		"* 25 * * *":            false,
		"* * * * * * * *":       false,
		"0 *-5 * * *":           false,
		"@every":                false,
		"@every ":               false,
		"@every soon":           false,
		"@every 10ms":           false, // below one second
		"@invalid":              false,
		"TZ=No/Where 0 2 * * *": false,
	} {
		t.Run(schedule, func(t *testing.T) {
			t.Parallel()
			job := &core.BareJob{Name: "job", Schedule: schedule}
			assert.Equal(t, valid, core.NewScheduler(discardLogger()).AddJob(job) == nil, "scheduler")
			err := validateSchedule(schedule)
			if !valid {
				require.Error(t, err)
				return
			}
			require.NoError(t, err)

			c := &InitCommand{Output: filepath.Join(t.TempDir(), "ofelia.ini"), Logger: discardLogger()}
			require.NoError(t, c.saveConfig(&initConfig{
				Global: &globalConfig{}, Jobs: []initJobConfig{&localJobConfig{JobName: "job", Schedule: schedule, Command: "true"}},
			}))
			cfg, err := BuildFromFile(c.Output, discardLogger())
			require.NoError(t, err)
			require.Contains(t, cfg.LocalJobs, "job")
			assert.Equal(t, schedule, cfg.LocalJobs["job"].Schedule)
		})
	}
}

// The daemon leaves out a job-local whose command is empty or holds spaces only.
func TestShellCommandPrompt(t *testing.T) {
	t.Parallel()
	validate := shellCommandPrompt().Validate
	require.NoError(t, validate("echo hello"))
	for _, command := range []string{"", "   ", "\t"} {
		require.Error(t, validate(command), "%q", command)
	}
}
