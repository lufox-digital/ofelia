// Copyright (c) 2026 Lufox Digital GmbH
// SPDX-License-Identifier: MIT

package middlewares

import (
	"testing"

	"github.com/stretchr/testify/assert"

	"github.com/netresearch/ofelia/config"
)

// The check of email-to and email-from accepts an address if the mailer sends
// with it. This test sends each mail to a local server, so a change of the
// mailer or of the check that breaks the rule fails here.
func TestMailAddresses_ValidationMatchesTheMailer(t *testing.T) {
	t.Parallel()

	const plain = "ofelia@example.com"

	for name, tc := range map[string]struct {
		from, to    string
		sent, valid bool
	}{
		"plain":                      {plain, "ops@example.com", true, true},
		"list":                       {plain, "ops@example.com, alerts@example.com", true, true},
		"list with a tab":            {plain, "ops@example.com ,\talerts@example.com", true, true},
		"receiver without a dot":     {plain, "root@localhost", true, true},
		"receiver with a name":       {plain, "Ops Team <ops@example.com>", true, true},
		"receiver with a comment":    {plain, "ops@example.com (on call)", true, true},
		"receiver, apostrophe":       {plain, "sean.o'brien@example.com", true, true},
		"receiver, address literal":  {plain, "root@[127.0.0.1]", true, true},
		"receiver, % before @":       {plain, "ops%mailhost@relay.example.com", true, true},
		"sender without a dot":       {"ofelia@localhost", "ops@example.com", true, true},
		"sender with a name":         {"Ofelia <ofelia@example.com>", "ops@example.com", true, true},
		"sender, comma in name":      {`"Ofelia, backup" <ofelia@example.com>`, "ops@example.com", true, true},
		"sender with host name":      {"ofelia@%s", "ops@example.com", true, true},
		"sender, name and host name": {"Ofelia <ofelia@%s>", "ops@example.com", true, true},
		"sender, host name in name":  {"Ofelia on %s <ofelia@example.com>", "ops@example.com", true, true},
		"sender, escaped %":          {"ops%%alerts@%s", "ops@example.com", true, true},
		"receiver, umlaut in name":   {plain, "Jörg <joerg@example.com>, ops@example.com", true, true},
		"sender, umlaut in name":     {"Jörg <joerg@example.com>", "ops@example.com", true, true},
		"list over several lines":    {plain, "ops@example.com,\n  Jörg <joerg@example.com>,\r\nalerts@example.com\n", true, true},

		"receiver, no address":     {plain, "ops", false, false},
		"receiver, empty entry":    {plain, "ops@example.com,", false, false},
		"receiver, semicolon":      {plain, "ops@example.com; alerts@example.com", false, false},
		"receiver, comma in name":  {plain, `"Ops, night" <ops@example.com>`, false, false},
		"receiver, two dots":       {plain, "o..ps@example.com", false, false},
		"receiver, umlaut":         {plain, "jörg@example.com", false, false},
		"receiver, umlaut in host": {plain, "ops@müller.example", false, false},
		"receiver, space before @": {plain, `"ops team"@example.com`, false, false},
		"sender, list":             {"a@example.com, b@example.com", "ops@example.com", false, false},
		"sender, two host names":   {"ofelia%s%s@example.com", "ops@example.com", false, false},

		// The mail leaves, but not to every receiver, to a host name that cannot
		// exist, or with a sender that the file does not state.
		"one of two receivers":          {plain, "jörg@example.com, ops@example.com", true, false},
		"receiver with %s":              {plain, "ofelia@%s", true, false},
		"sender, % in the name":         {"100% Ofelia <ofelia@example.com>", "ops@example.com", true, false},
		"sender, % and a verb":          {"100% Team <ofelia@example.com>", "ops@example.com", true, false},
		"sender, host name twice":       {"%s@%s", "ops@example.com", true, false},
		"sender, escaped %, no %s left": {"ofelia%%cron@example.com", "ops@example.com", true, false},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			f := setupMailTest(t)
			f.ctx.Start()
			f.ctx.Stop(nil)

			cfg := MailConfig{
				SMTPHost: f.smtpdHost, SMTPPort: f.smtpdPort, SMTPTLSPolicy: SMTPTLSPolicyNone,
				EmailFrom: tc.from, EmailTo: tc.to, EmailSubject: "report",
			}
			mailer, ok := NewMail(&cfg).(*Mail)
			if !assert.True(t, ok) {
				return
			}
			sendErr := mailer.sendMail(f.ctx)
			assert.Equal(t, tc.sent, sendErr == nil, "the mailer: %v", sendErr)

			validErr := config.NewConfigValidator(&struct {
				Mail MailConfig `mapstructure:"mail"`
			}{cfg}).Validate()
			assert.Equal(t, tc.valid, validErr == nil, "the validator: %v", validErr)
		})
	}
}
