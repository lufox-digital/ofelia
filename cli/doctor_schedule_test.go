// Copyright (c) 2026 Lufox Digital GmbH
// SPDX-License-Identifier: MIT

package cli

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/netresearch/ofelia/core"
	"github.com/netresearch/ofelia/test"
)

// doctor accepts a schedule exactly when the scheduler does.
func TestValidateCronSchedule_MatchesScheduler(t *testing.T) {
	t.Parallel()

	scheduler := core.NewScheduler(test.NewTestLogger())
	tests := []struct {
		schedule string
		valid    bool
	}{
		{"0 12 * * 5L", true},
		{"0 12 * * FRIL", true},
		{"0 12 * * 5#L", true},
		{"0 12 * * FRI#3", true},
		{"0 12 L * *", true},
		{"0 12 15W * *", true},
		{"H 2 * * *", true},
		{"0 30 14 25 12 * 2030", true},
		{"@every 5m", true},
		{"@triggered", true},
		{"@manual", true},
		{"0 *-5 * * *", false},
		{"0 0 ?-3 * *", false},
		{"* , * * *", false},
		{"0 12 * * MON-FRIL", false},
		{"60 * * * *", false},
	}
	for _, tt := range tests {
		t.Run(tt.schedule, func(t *testing.T) {
			t.Parallel()
			assert.Equal(t, tt.valid, scheduler.ValidateSchedule(tt.schedule) == nil, "scheduler")
			assert.Equal(t, tt.valid, validateCronSchedule(tt.schedule) == nil, "doctor")
		})
	}
}

// The parse error quotes the schedule, so the report must not add it again.
func TestCheckSchedules_NamesInvalidScheduleOnce(t *testing.T) {
	t.Parallel()

	const schedule = "60 * * * *"
	configPath := filepath.Join(t.TempDir(), "config.ini")
	require.NoError(t, os.WriteFile(configPath,
		[]byte("[job-local \"bad\"]\nschedule = "+schedule+"\ncommand = echo test\n"), 0o600))

	report := &DoctorReport{Healthy: true}
	(&DoctorCommand{ConfigFile: configPath, Logger: test.NewTestLogger()}).checkSchedules(report)

	require.Len(t, report.Checks, 1)
	message := report.Checks[0].Message
	assert.Equal(t, 1, strings.Count(message, schedule), message)
	assert.Contains(t, message, "minute: 60 is out of range")
}
