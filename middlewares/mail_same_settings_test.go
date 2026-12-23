// Copyright (c) 2026 Lufox Digital GmbH
// SPDX-License-Identifier: MIT

package middlewares

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestSameMailSettings(t *testing.T) {
	t.Parallel()
	dedup := NewNotificationDedup(time.Hour)
	settings := func() *MailConfig {
		return &MailConfig{EmailTo: "a@example.com", EmailSubject: "{{.Job.GetName}}", MailOnlyOnError: new(true), Dedup: dedup}
	}
	built := settings()
	require.NotNil(t, NewMail(built))
	require.NotNil(t, built.subjectTemplate)
	assert.True(t, SameMailSettings(built, settings()), "a parsed subject is no change")

	other := settings()
	other.MailOnlyOnError = new(false)
	assert.False(t, SameMailSettings(built, other))

	other = settings()
	other.Dedup = NewNotificationDedup(time.Hour)
	assert.False(t, SameMailSettings(built, other), "another deduplicator is a change")
	other.Dedup = nil
	assert.False(t, SameMailSettings(built, other), "a missing deduplicator is a change")
	assert.Same(t, dedup, built.Dedup, "the comparison changed its argument")
	assert.NotNil(t, built.subjectTemplate, "the comparison changed its argument")
}
