// Copyright (c) 2026 Lufox Digital GmbH
// SPDX-License-Identifier: MIT

package cli

import (
	"errors"
	"log/slog"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/netresearch/ofelia/config"
	"github.com/netresearch/ofelia/core"
	"github.com/netresearch/ofelia/test"
)

const (
	pipedJob   = "[job-local \"piped\"]\nschedule = @daily\ncommand = sh -c \"a | b\"\n"
	refusedJob = "[job-compose \"refused\"]\nschedule = @daily\nservice = db\nfile = /etc/x.yml\n"
	// Neither the Compose CLI nor the file exists for a test; the project is
	// rejected in both cases.
	rejectedProject = "[compose-project \"shop\"]\nfile = /does/not/exist/compose.yml\n"
	strictOn        = "[global]\nenable-strict-validation = true\n"
)

func validateText(t *testing.T, body string) error {
	t.Helper()
	path := writeFile(t, t.TempDir(), "ofelia.ini", body)
	return (&ValidateCommand{ConfigFile: path, Logger: test.NewTestLogger(), LevelVar: &slog.LevelVar{}}).Execute(nil)
}

// lineWith returns the line of err that contains text.
func lineWith(t *testing.T, err error, text string) string {
	t.Helper()
	require.Error(t, err)
	for line := range strings.Lines(err.Error()) {
		if strings.Contains(line, text) {
			return line
		}
	}
	t.Fatalf("no line with %q in:\n%v", text, err)
	return ""
}

// One run reports the errors of every group. A caller can still tell them
// apart with errors.Is and errors.As.
func TestValidateExecute_ReportsAllGroups(t *testing.T) {
	t.Parallel()
	for name, body := range map[string]string{
		"without strict validation": pipedJob + refusedJob + rejectedProject,
		"with strict validation":    strictOn + pipedJob + refusedJob + rejectedProject,
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			err := validateText(t, body)
			require.ErrorIs(t, err, ErrComposeProjectRejected)
			require.ErrorIs(t, err, ErrJobDefinitionInvalid)
			_, ok := errors.AsType[config.ValidationErrors](err)
			assert.True(t, ok, "%v", err)
			lineWith(t, err, "shop")
			lineWith(t, err, "piped")
			lineWith(t, err, "/etc/x.yml")
		})
	}
}

// A file with one group of errors reports that group only.
func TestValidateExecute_ReportsOnlyTheGroupsWithErrors(t *testing.T) {
	t.Parallel()
	err := validateText(t, pipedJob)
	require.Error(t, err)
	require.NotErrorIs(t, err, ErrComposeProjectRejected)
	require.NotErrorIs(t, err, ErrJobDefinitionInvalid)

	err = validateText(t, refusedJob)
	require.ErrorIs(t, err, ErrJobDefinitionInvalid)
	require.NotErrorIs(t, err, ErrComposeProjectRejected)
	_, ok := errors.AsType[config.ValidationErrors](err)
	assert.False(t, ok, "%v", err)
}

// A file that cannot be parsed ends with that error.
func TestValidateExecute_UnparsableFileReportsOnlyThat(t *testing.T) {
	t.Parallel()
	err := validateText(t, refusedJob+"[job-local \"x\"]\nschedule = @daily\nno-overlap = maybe\n")
	require.ErrorContains(t, err, "failed to parse config file")
	require.NotErrorIs(t, err, ErrJobDefinitionInvalid)
}

// main hands the log level of the file to the command. An invalid one does not
// hide the other errors.
func TestValidateExecute_InvalidLogLevelHidesNothing(t *testing.T) {
	t.Parallel()
	path := writeFile(t, t.TempDir(), "ofelia.ini", "[global]\nlog-level = loud\n"+pipedJob+refusedJob)
	err := (&ValidateCommand{ConfigFile: path, LogLevel: "loud", Logger: test.NewTestLogger(), LevelVar: &slog.LevelVar{}}).Execute(nil)
	require.ErrorIs(t, err, ErrJobDefinitionInvalid)
	lineWith(t, err, "invalid log level configuration")
	lineWith(t, err, "piped")
}

const tolerated = "tolerated by the daemon"

// validate says of an error whether the daemon tolerates it. The daemon of
// each case loads the same file, so the two cannot disagree.
func TestValidateExecute_SaysWhatTheDaemonTolerates(t *testing.T) {
	t.Parallel()
	for name, tc := range map[string]struct {
		body, finding string
		tolerated     bool
	}{
		"shell characters":     {pipedJob, "piped", true},
		"malformed address":    {"[job-local \"mail\"]\nschedule = @daily\ncommand = true\nemail-to = nobody\n", "mail", true},
		"invalid schedule":     {"[job-local \"late\"]\nschedule = never\ncommand = true\n", "late", false},
		"no schedule":          {"[job-local \"none\"]\ncommand = true\n", "none", false},
		"no command":           {"[job-local \"idle\"]\nschedule = @daily\n", "idle", false},
		"strict validation on": {strictOn + pipedJob, "piped", false},
		"triggered schedule":   {strings.Replace(pipedJob, "@daily", "@triggered", 1), "piped", true},
		// The job has two errors, and one of them keeps it from running.
		"shell characters in a refused job": {refusedJob + "command = a | b\n", "refused\".Command", false},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			line := lineWith(t, validateText(t, tc.body), tc.finding)
			assert.Equal(t, tc.tolerated, strings.Contains(line, tolerated), "%s", line)

			logger := test.NewTestLogger()
			conf, err := buildFromFile(writeFile(t, t.TempDir(), "ofelia.ini", tc.body), logger, scheduleStateMissing)
			if err != nil {
				assert.False(t, tc.tolerated, "the daemon does not load the file: %v", err)
				return
			}
			conf.sh = core.NewScheduler(logger)
			conf.registerAllJobs()
			assert.Equal(t, tc.tolerated, registeredJobCount(conf.sh) == 1, "the daemon schedules the job")
		})
	}
}

// Both kinds of error in one file end up in the right group.
func TestValidateExecute_SeparatesToleratedErrors(t *testing.T) {
	t.Parallel()
	err := validateText(t, pipedJob+"[job-local \"late\"]\nschedule = never\ncommand = true\n")
	assert.Contains(t, lineWith(t, err, "\"piped\".Command"), tolerated)
	assert.NotContains(t, lineWith(t, err, "\"piped\".Command"), "late")
	assert.NotContains(t, lineWith(t, err, "\"late\".Schedule"), tolerated)
}

// A [global] setting does not keep a job from running, but a server that is
// enabled and cannot start keeps the daemon from starting.
func TestValidateExecute_GlobalSettingsTheDaemonTolerates(t *testing.T) {
	t.Parallel()
	const auth = "web-auth-enabled = true\n"
	for name, tc := range map[string]struct {
		global, finding string
		tolerated       bool
	}{
		"unknown log level":              {"log-level = loud\n", "log-level", false},
		"unknown label scope":            {"job-exec-label-scope = all\n", "job-exec-label-scope", true},
		"web address, web off":           {"web-address = nowhere\n", "web-address", true},
		"web address, web on":            {"web-address = nowhere\nenable-web = true\n", "web-address", false},
		"web port by name, web on":       {"web-address = localhost:http\nenable-web = true\n", "web-address", true},
		"IPv6 web address, web on":       {"web-address = [::1]:8081\nenable-web = true\n", "web-address", true},
		"pprof address, pprof off":       {"pprof-address = nowhere\n", "pprof-address", true},
		"pprof address, pprof on":        {"pprof-address = nowhere\nenable-pprof = true\n", "pprof-address", false},
		"no password hash, web off":      {auth + "web-username = a\n", "web-password-hash", true},
		"no password hash, web on":       {auth + "web-username = a\nenable-web = true\n", "web-password-hash", false},
		"negative number of login tries": {"web-max-login-attempts = -1\n", "web-max-login-attempts", true},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			err := validateText(t, "[global]\n"+tc.global)
			line := lineWith(t, err, "'"+tc.finding+"'")
			assert.Equal(t, tc.tolerated, strings.Contains(line, tolerated), "%v", err)
		})
	}
}

// The error of a job setting names the job.
func TestValidateExecute_NamesTheJobOfASetting(t *testing.T) {
	t.Parallel()
	err := validateText(t, "[job-local \"mail\"]\nschedule = @daily\ncommand = true\nemail-to = nobody\n")
	lineWith(t, err, "job-local \"mail\".email-to")
}
