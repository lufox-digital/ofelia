// Copyright (c) 2026 Lufox Digital GmbH
// SPDX-License-Identifier: MIT

package cli

import (
	"log/slog"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/netresearch/ofelia/core"
)

// A job with a negative retry delay is refused with an error that names the
// option. The other jobs are registered.
func TestRegisterAllJobs_RefusesNegativeRetryDelay(t *testing.T) {
	t.Parallel()
	var log strings.Builder
	logger := slog.New(slog.NewTextHandler(&log, nil))
	job := func(name, delay string) string {
		return "[job-local \"" + name + "\"]\nschedule = @daily\ncommand = true\nmax-retries = 1\n" + delay + "\n"
	}
	c, err := BuildFromString(job("first", "retry-delay-ms = -1")+job("longest", "retry-max-delay-ms = -5")+job("zero", "retry-delay-ms = 0"), logger)
	require.NoError(t, err)
	c.dockerHandler = &DockerHandler{}
	c.sh = core.NewScheduler(logger)
	c.registerAllJobs()
	assert.Nil(t, c.sh.GetAnyJob("first"))
	assert.Nil(t, c.sh.GetAnyJob("longest"))
	assert.NotNil(t, c.sh.GetAnyJob("zero"))
	assert.Contains(t, log.String(), "retry-delay-ms must not be negative: -1")
	assert.Contains(t, log.String(), "retry-max-delay-ms must not be negative: -5")
}
