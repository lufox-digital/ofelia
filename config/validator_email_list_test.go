// Copyright (c) 2026 Lufox Digital GmbH
// SPDX-License-Identifier: MIT

package config

import (
	"testing"

	"github.com/stretchr/testify/assert"
)

func TestValidateEmailField_List(t *testing.T) {
	t.Parallel()

	for name, tc := range map[string]struct {
		path, value string
		valid       bool
		message     string
	}{
		"one address":             {"email-to", "ops@example.com", true, ""},
		"list":                    {"email-to", "ops@example.com,alerts@example.com", true, ""},
		"list with a space":       {"email-to", "ops@example.com, alerts@example.com", true, ""},
		"list of a job":           {`job-local "report".email-to`, "ops@example.com,alerts@example.com", true, ""},
		"invalid address in list": {"email-to", "ops@example.com,alerts", false, "position 2"},
		"empty entry in list":     {"email-to", "ops@example.com,", false, "position 2"},
		"two dots in a list":      {"email-to", "ops@example.com,al..erts@example.com", false, "position 2"},
		"two dots, one address":   {"email-to", "o..ps@example.com", false, "position 1"},
		"list of senders":         {"email-from", "ops@example.com,alerts@example.com", false, "must be a valid email address"},
		"sender with host name":   {"email-from", "ofelia@%s", true, ""},
		"sender with host part":   {"email-from", "ofelia@%s.example.com", true, ""},
		"sender of a job":         {`job-local "report".email-from`, "ofelia@%s", true, ""},
		"sender with two %s":      {"email-from", "%s@%s", false, "must be a valid email address"},
		"sender template, no at":  {"email-from", "ofelia-%s", false, "must be a valid email address"},
		"receiver with %s":        {"email-to", "ofelia@%s", false, "position 1"},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			v := NewValidator()
			(&Validator2{sanitizer: NewSanitizer()}).validateEmailField(v, tc.path, tc.value)
			assert.Equal(t, tc.valid, !v.HasErrors(), "errors: %v", v.Errors())
			if tc.message != "" {
				assert.Contains(t, v.Errors().Error(), tc.message)
			}
		})
	}
}
