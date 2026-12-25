// Copyright (c) 2026 Lufox Digital GmbH
// SPDX-License-Identifier: MIT

package cli

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/netresearch/ofelia/test"
)

// doctor fails for a Compose project that the daemon rejects, and counts the jobs
// of the projects that load.
func TestDoctor_ComposeProjects(t *testing.T) {
	t.Parallel()
	for name, tc := range map[string]struct {
		compose, jobs string
		healthy       bool
	}{
		"loads":    {shopCompose, "2 job(s) configured", true},
		"rejected": {brokenShopCompose, "0 job(s) configured", false},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			dir := t.TempDir()
			compose := writeFile(t, dir, "compose.yaml", tc.compose)
			cmd := &DoctorCommand{
				ConfigFile: writeFile(t, dir, "ofelia.ini", "[compose-project \"shop\"]\nfile = "+compose+"\n"),
				Logger:     test.NewTestLogger(),
			}
			report := &DoctorReport{Healthy: true}
			cmd.checkConfiguration(report)

			assert.Equal(t, tc.healthy, report.Healthy)
			var jobs string
			var failed []CheckResult
			for _, check := range report.Checks {
				if check.Name == "Jobs Defined" {
					jobs = check.Message
				}
				if check.Status == statusFail {
					failed = append(failed, check)
				}
			}
			assert.Equal(t, tc.jobs, jobs)
			if tc.healthy {
				assert.Empty(t, failed)
				return
			}
			require.Len(t, failed, 1)
			assert.Equal(t, "Compose Projects", failed[0].Name)
			assert.Contains(t, failed[0].Message, "shop")
		})
	}
}
