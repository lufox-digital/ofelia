// Copyright (c) 2026 Lufox Digital GmbH
// SPDX-License-Identifier: MIT

package cli

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/netresearch/ofelia/core"
	"github.com/netresearch/ofelia/test"
)

// The retry settings reach every job kind from the INI file and from labels,
// an explicit retry-exponential = false included, which the defaults that job
// assembly applies must not turn back on.
func TestRetrySettings_ReachEveryJobKind(t *testing.T) {
	t.Parallel()
	want := core.RetryConfig{MaxRetries: 4, RetryDelayMs: 250, RetryExponential: false, RetryMaxDelayMs: 9000}
	defaults := core.RetryConfig{MaxRetries: 0, RetryDelayMs: 1000, RetryExponential: true, RetryMaxDelayMs: 60000}
	kinds := map[string]string{
		"job-exec":        "container = c",
		"job-run":         "image = i",
		"job-local":       "",
		"job-service-run": "image = i",
		"job-compose":     "service = s",
	}

	ini := ""
	labels := map[string]string{requiredLabel: "true", serviceLabel: "true"}
	for kind, extra := range kinds {
		common := "schedule = @daily\ncommand = true\n" + extra + "\n"
		ini += "[" + kind + " \"set\"]\n" + common +
			"max-retries = 4\nretry-delay-ms = 250\nretry-exponential = false\nretry-max-delay-ms = 9000\n" +
			"[" + kind + " \"unset\"]\n" + common
		prefix := "ofelia." + kind + ".set."
		labels[prefix+"schedule"] = "@daily"
		labels[prefix+"command"] = "true"
		labels[prefix+"container"] = "c"
		labels[prefix+"image"] = "i"
		labels[prefix+"service"] = "s"
		labels[prefix+"max-retries"] = "4"
		labels[prefix+"retry-delay-ms"] = "250"
		labels[prefix+"retry-exponential"] = "false"
		labels[prefix+"retry-max-delay-ms"] = "9000"
	}

	check := func(t *testing.T, c *Config, suffix string, want core.RetryConfig) {
		t.Helper()
		jobs := map[string]jobConfig{}
		for name, j := range c.ExecJobs {
			jobs["job-exec "+name] = j
		}
		for name, j := range c.RunJobs {
			jobs["job-run "+name] = j
		}
		for name, j := range c.LocalJobs {
			jobs["job-local "+name] = j
		}
		for name, j := range c.ServiceJobs {
			jobs["job-service-run "+name] = j
		}
		for name, j := range c.ComposeJobs {
			jobs["job-compose "+name] = j
		}
		for kind := range kinds {
			key := kind + " " + suffix
			j, ok := jobs[key]
			if !ok {
				// A label exec job carries the name of its container or service.
				j, ok = jobs[kind+" c."+suffix]
			}
			require.True(t, ok, "%s is missing in %v", key, jobs)
			require.NoError(t, c.assembleJob(suffix, j))
			assert.Equal(t, want, j.(core.RetryableJob).GetRetryConfig(), key)
		}
	}

	t.Run("INI", func(t *testing.T) {
		t.Parallel()
		logger, handler := test.NewTestLoggerWithHandler()
		c, err := BuildFromString(ini, logger)
		require.NoError(t, err)
		assert.False(t, handler.HasWarning("Unknown configuration key"))
		check(t, c, "set", want)
		check(t, c, "unset", defaults)
	})
	t.Run("labels", func(t *testing.T) {
		t.Parallel()
		c := NewConfig(test.NewTestLogger())
		c.Global.AllowHostJobsFromLabels = true
		info := DockerContainerInfo{Name: "c", Labels: labels}
		info.State.Running = true
		require.NoError(t, c.buildFromDockerContainers([]DockerContainerInfo{info}))
		check(t, c, "set", want)
	})
}

// A compose job in exec mode has no retries, and the load says so.
func TestRetrySettings_IgnoredForComposeExec(t *testing.T) {
	t.Parallel()
	logger, handler := test.NewTestLoggerWithHandler()
	c, err := BuildFromString("[job-compose \"x\"]\nschedule = @daily\nservice = s\nexec = true\nmax-retries = 2\n", logger)
	require.NoError(t, err)
	require.NoError(t, c.assembleJob("x", c.ComposeJobs["x"]))
	assert.Zero(t, c.ComposeJobs["x"].MaxRetries)
	assert.True(t, handler.HasWarning("max-retries is ignored"))
}
