// Copyright (c) 2025-2026 Lufox Digital GmbH
// SPDX-License-Identifier: MIT

package cli

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/netresearch/ofelia/config"
	"github.com/netresearch/ofelia/test"
)

// validate and strict validation check the mail, save and webhook settings of
// [global] like those of a job (#1085).
func TestValidate_GlobalNotificationSettings(t *testing.T) {
	t.Parallel()

	const job = "[job-local \"x\"]\nschedule = @daily\ncommand = true\n"

	tests := []struct {
		name      string
		setting   string
		wantField string
	}{
		{"email-to", "email-to = not-an-address", "email-to"},
		{"email-from", "email-from = not-an-address", "email-from"},
		{"smtp-port", "smtp-port = 70000", "smtp-port"},
		{"save-folder", "save-folder = ../logs", "save-folder"},
		{"save-mode", "save-mode = 0999", "save-mode"},
		{"save-folder-mode", "save-folder-mode = 01777", "save-folder-mode"},
		{"webhook setting", "webhook-allowed-hosts = bad\x01host", "webhook-allowed-hosts"},
		// Nothing of these settings is required.
		{"one mail setting only", "smtp-host = localhost", ""},
		{"no notification settings", "", ""},
		// The mailer puts the host name in place of %s.
		{"email-from with host name", "email-from = ofelia@%s", ""},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			c, err := BuildFromString("[global]\n"+tt.setting+"\n"+job, test.NewTestLogger())
			require.NoError(t, err)

			_, strictErr := BuildFromString(
				"[global]\nenable-strict-validation = true\n"+tt.setting+"\n"+job, test.NewTestLogger())

			err = config.NewConfigValidator(c).Validate()
			if tt.wantField == "" {
				require.NoError(t, err)
				require.NoError(t, strictErr)
				return
			}
			var findings config.ValidationErrors
			require.ErrorAs(t, err, &findings)
			for _, f := range findings {
				assert.Equal(t, tt.wantField, f.Field)
			}

			require.ErrorContains(t, strictErr, tt.wantField)
		})
	}
}

// A secret in [global] is not shown in the error.
func TestValidate_GlobalSecretIsHidden(t *testing.T) {
	t.Parallel()

	c, err := BuildFromString("[global]\nsmtp-password = se\x01cret\n", test.NewTestLogger())
	require.NoError(t, err)

	err = config.NewConfigValidator(c).Validate()
	require.ErrorContains(t, err, "smtp-password")
	assert.NotContains(t, err.Error(), "cret")
}
