// Copyright (c) 2026 Lufox Digital GmbH
// SPDX-License-Identifier: MIT

package cli

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/netresearch/ofelia/test"
)

// With enable-strict-validation, a file loads if the mailer sends with the
// addresses of its jobs, and if a list is long.
func TestStrictValidation_AddressesOfTheMailerLoad(t *testing.T) {
	t.Parallel()

	for _, setting := range []string{
		"email-to = root@localhost",
		"email-to = Ops Team <ops@example.com>, root@localhost",
		"email-to = " + strings.Repeat("someone@example.com, ", 60) + "ops@example.com",
		"email-from = ofelia@localhost",
		"email-from = Jörg <joerg@example.com>",
		"email-from = Ofelia <ofelia@%s>",
		"webhooks = " + strings.Repeat("slack-of-a-team, ", 100) + "mail",
	} {
		t.Run(setting[:min(len(setting), 50)], func(t *testing.T) {
			t.Parallel()
			_, err := BuildFromString("[global]\nenable-strict-validation = true\n"+
				"[job-local \"x\"]\nschedule = @daily\ncommand = true\n"+setting+"\n", test.NewTestLogger())
			require.NoError(t, err)
		})
	}
}
