// Copyright (c) 2026 Lufox Digital GmbH
// SPDX-License-Identifier: MIT

package core

import (
	"errors"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/netresearch/ofelia/test"
)

// Precheck refuses what AddJob refuses, records the refusal for the name and
// leaves a registered job of that name running.
func TestPrecheck(t *testing.T) {
	t.Parallel()
	s := NewScheduler(test.NewTestLogger())
	running := &BareJob{Name: "shop.report", Schedule: "@daily", Command: "true"}
	require.NoError(t, s.AddJob(running))

	require.NoError(t, s.Precheck("shop.report", "@hourly"))
	assert.Empty(t, s.GetUnschedulableJobs())

	require.ErrorIs(t, s.Precheck("shop.report", ""), ErrEmptySchedule)
	err := s.Precheck("shop.report", "not-a-schedule")
	require.Error(t, err)
	// The health check shows the parser's reason, without Precheck's prefix.
	assert.Equal(t, errors.Unwrap(err).Error(), s.GetUnschedulableJobs()["shop.report"])
	assert.Same(t, running, s.GetAnyJob("shop.report"))
	assert.True(t, s.cron.EntryByName("shop.report").Valid())
}

// ValidateSchedule refuses what Precheck refuses, with the same error, and
// records nothing.
func TestValidateSchedule(t *testing.T) {
	t.Parallel()
	s := NewScheduler(test.NewTestLogger())

	require.NoError(t, s.ValidateSchedule("@hourly"))
	require.ErrorIs(t, s.ValidateSchedule(""), ErrEmptySchedule)
	err := s.ValidateSchedule("not-a-schedule")
	require.Error(t, err)
	assert.Equal(t, s.Precheck("x", "not-a-schedule").Error(), err.Error())
	s.DiscardRefusal("x")
	assert.Empty(t, s.GetUnschedulableJobs())
}
