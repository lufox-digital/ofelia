// Copyright (c) 2026 Lufox Digital GmbH
// SPDX-License-Identifier: MIT

package config

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
)

func TestValidateMailAddresses(t *testing.T) {
	t.Parallel()

	for name, tc := range map[string]struct {
		path, value string
		valid       bool
		message     string
	}{
		// The mailer sends to and from each of these.
		"receiver without a dot":   {"email-to", "root@localhost", true, ""},
		"receiver with a name":     {"email-to", "Ops Team <ops@example.com>, root@localhost", true, ""},
		"receiver, apostrophe":     {"email-to", "sean.o'brien@example.com", true, ""},
		"receiver, % before @":     {"email-to", "ops%mailhost@relay.example.com", true, ""},
		"sender without a dot":     {"email-from", "ofelia@localhost", true, ""},
		"sender, %s for the host":  {"email-from", "cron@%s", true, ""},
		"sender with a name":       {"email-from", "Ofelia <ofelia@example.com>", true, ""},
		"sender, comma in name":    {"email-from", `"Ofelia, backup" <ofelia@example.com>`, true, ""},
		"sender, name and %s":      {"email-from", "Ofelia <ofelia@%s>", true, ""},
		"sender, %s in the name":   {"email-from", "Ofelia on %s <ofelia@example.com>", true, ""},
		"sender, escaped %":        {"email-from", "ops%%alerts@%s", true, ""},
		"receiver, umlaut in name": {"email-to", "Jörg <joerg@example.com>,\nops@example.com", true, ""},
		"sender, umlaut in name":   {"email-from", "Jörg <ofelia@%s>", true, ""},
		"sender of a job, a name":  {`job-local "report".email-from`, "Ofelia <ofelia@example.com>", true, ""},
		// Only %s stands for the host name, although fmt also fills in %v.
		"sender, other verb": {"email-from", "ofelia-%v@example.com", false, "one %s for the host name"},
		// The mailer sends with a sender that the file does not state.
		"sender, %s%s as domain": {"email-from", "ofelia@%s%s", false, "must be a valid email address"},
		"sender, % in the name":  {"email-from", "100% Ofelia <ofelia@example.com>", false, "one %s for the host name"},
		"sender, % and a verb":   {"email-from", "100% Team <ofelia@example.com>", false, "one %s for the host name"},
		"sender, two %s in name": {"email-from", "%s %s <ofelia@example.com>", false, "one %s for the host name"},
		"sender, % and an s":     {"email-from", "100% secure <ofelia@example.com>", false, "one %s for the host name"},
		"sender, %% without %s":  {"email-from", "ofelia%%cron@example.com", false, "must be a valid email address"},
		// The mailer cannot send these.
		"sender, two dots and %s": {"email-from", "ofelia..cron@%s", false, "must be a valid email address"},
		"sender, two %s":          {"email-from", "ofelia%s%s@example.com", false, "must be a valid email address"},
		"receiver, comma in name": {"email-to", `"Ops, night" <ops@example.com>`, false, "position 1"},
		"receiver, umlaut":        {"email-to", "ops@example.com, jörg@example.com", false, "position 2"},
		"sender, umlaut":          {"email-from", "jörg@example.com", false, "must be a valid email address"},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			v := NewValidator()
			(&Validator2{sanitizer: NewSanitizer()}).validateSpecificStringField(v, tc.path, tc.value)
			assert.Equal(t, tc.valid, !v.HasErrors(), "errors: %v", v.Errors())
			if tc.message != "" {
				assert.Contains(t, v.Errors().Error(), tc.message)
			}
		})
	}
}

// The length limit counts for each entry of a list, not for the whole list.
func TestValidateLists_LimitCountsPerEntry(t *testing.T) {
	t.Parallel()

	for key, entry := range map[string]string{
		"email-to":                       "someone@example.com",
		"webhooks":                       "slack-of-a-team",
		"webhook-webhooks":               "slack-of-a-team",
		"webhook-allowed-hosts":          "hooks.example.com",
		"webhook-trusted-preset-sources": "gh:lufox-digital/*",
		"email-subject":                  "", // no list
	} {
		t.Run(key, func(t *testing.T) {
			t.Parallel()
			valid := func(value string) bool {
				v := NewValidator()
				(&Validator2{sanitizer: NewSanitizer()}).validateSpecificStringField(v, key, value)
				return !v.HasErrors()
			}
			if entry == "" {
				assert.False(t, valid(strings.Repeat("a, ", 400)))
				return
			}
			assert.True(t, valid(strings.Repeat(entry+", ", 100)+entry))
			assert.False(t, valid(entry+", "+strings.Repeat("a", 1100)))
			assert.False(t, valid(entry+", bad\x01entry"))
		})
	}
}
