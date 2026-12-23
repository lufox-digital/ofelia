// Copyright (c) 2026 Lufox Digital GmbH
// SPDX-License-Identifier: MIT

package cli

import (
	"testing"

	flags "github.com/jessevdk/go-flags"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/netresearch/ofelia/test"
)

// README.md, "Configuration precedence": an environment variable set to false
// leaves these switches on when the INI file turns them on, and overrides the
// file for the two Docker settings.
func TestBooleanPrecedence_EnvironmentFalse(t *testing.T) {
	for _, name := range []string{
		"OFELIA_ENABLE_WEB", "OFELIA_WEB_AUTH_ENABLED", "OFELIA_ENABLE_METRICS", "OFELIA_ENABLE_PPROF",
		"OFELIA_DOCKER_EVENTS", "OFELIA_DOCKER_INCLUDE_STOPPED",
	} {
		t.Setenv(name, "false")
	}
	cmd := &DaemonCommand{Logger: test.NewTestLogger()}
	_, err := flags.NewParser(cmd, flags.None).ParseArgs(nil)
	require.NoError(t, err)
	config, err := BuildFromString("[global]\nenable-web = true\nweb-auth-enabled = true\nenable-metrics = true\n"+
		"enable-pprof = true\n[docker]\nevents = true\ninclude-stopped = true\n", test.NewTestLogger())
	require.NoError(t, err)

	cmd.applyOptions(config)
	cmd.applyConfigDefaults(config)

	assert.True(t, cmd.EnableWeb)
	assert.True(t, cmd.WebAuthEnabled)
	assert.True(t, cmd.EnableMetrics)
	assert.True(t, cmd.EnablePprof)
	assert.False(t, config.Docker.UseEvents)
	assert.False(t, config.Docker.IncludeStopped)
}
