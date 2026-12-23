// Copyright (c) 2025-2026 Lufox Digital GmbH
// SPDX-License-Identifier: MIT

package cli

import (
	"testing"

	"github.com/netresearch/ofelia/test"
)

// TestBuildFromString_SlackUndocumentedKeysWarn verifies that the keys which
// docs/CONFIGURATION.md once documented for Slack, but which no version
// read, produce "Unknown configuration key" warnings (issue #621). They are not
// removed options: slack-webhook and slack-only-on-error are. The supported path
// for channel routing, mentions, custom username/avatar, etc. is the
// generic webhook system with `preset = slack`.
//
// See https://github.com/netresearch/ofelia/issues/621
func TestBuildFromString_SlackUndocumentedKeysWarn(t *testing.T) {
	t.Parallel()

	logger, handler := test.NewTestLoggerWithHandler()
	_, err := BuildFromString(`
[global]
log-level = info
slack-url = https://hooks.slack.com/services/XXX/YYY/ZZZ
slack-channel = #alerts
slack-mentions = @channel
slack-icon-emoji = :robot:
slack-username = Ofelia Bot
`, logger)
	if err != nil {
		t.Fatalf("BuildFromString failed: %v", err)
	}

	want := []string{
		"slack-url",
		"slack-channel",
		"slack-mentions",
		"slack-icon-emoji",
		"slack-username",
	}
	for _, key := range want {
		if !handler.HasWarning("Unknown configuration key '" + key + "'") {
			t.Errorf("expected 'Unknown configuration key' warning for %q, did not see it", key)
		}
	}
}
