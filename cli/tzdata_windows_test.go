// Copyright (c) 2025-2026 Lufox Digital GmbH
// SPDX-License-Identifier: MIT

package cli

import (
	"os"
	"os/exec"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	cfgvalidator "github.com/netresearch/ofelia/config"
)

// A released binary runs on hosts without a Go installation. The test runs
// itself again with a GOROOT that holds no time zone database, because the Go
// installation of the test host would otherwise provide one.
func TestNamedTimeZoneWithoutGoInstallation(t *testing.T) {
	const child = "OFELIA_TEST_WITHOUT_GOROOT"
	if os.Getenv(child) == "" {
		cmd := exec.Command(os.Args[0], "-test.run=^"+t.Name()+"$", "-test.v") // #nosec G204 -- the test binary itself
		cmd.Env = append(os.Environ(), child+"=1", "GOROOT="+t.TempDir(), "ZONEINFO=")
		out, err := cmd.CombinedOutput()
		require.NoError(t, err, "%s", out)
		assert.Contains(t, string(out), "--- PASS: "+t.Name())
		return
	}

	v := cfgvalidator.NewValidator()
	v.ValidateCronExpression("schedule", "CRON_TZ=Europe/Berlin 0 2 * * *")
	assert.False(t, v.HasErrors(), "%v", v.Errors())
}
