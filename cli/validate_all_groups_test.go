// Copyright (c) 2026 Lufox Digital GmbH
// SPDX-License-Identifier: MIT

package cli

import (
	"errors"
	"log/slog"
	"path/filepath"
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

// The daemon schedules these jobs, but every run fails, whatever the host and
// the containers look like. validate reports the reason and tolerates no error
// of such a job.
func TestValidateExecute_JobsWhoseEveryRunFails(t *testing.T) {
	t.Parallel()
	const compose = "[job-compose \"job\"]\nschedule = @daily\nservice = db\nfile = compose.yml\ncommand = "
	for name, tc := range map[string]struct{ body, reason string }{
		"compose pipe":   {compose + "sh -c \"pg_dump shop | gzip\"\n", "dangerous pattern"},
		"compose dots":   {compose + "cat ../../x\n", "dangerous pattern"},
		"run image":      {"[job-run \"job\"]\nschedule = @daily\nimage = Alpine:latest\n", "must be lowercase"},
		"service image":  {"[job-service-run \"job\"]\nschedule = @daily\nimage = Alpine:latest\n", "must be lowercase"},
		"service volume": {"[job-service-run \"job\"]\nschedule = @daily\nimage = alpine\nvolume = /data\n", "invalid volume"},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			err := validateText(t, tc.body)
			line := lineWith(t, err, "every run")
			assert.Contains(t, line, "\"job\"")
			assert.Contains(t, line, tc.reason)
			assert.NotContains(t, err.Error(), tolerated)
			require.NotErrorIs(t, err, ErrJobDefinitionInvalid)

			logger := test.NewTestLogger()
			conf, err := BuildFromString(tc.body, logger)
			require.NoError(t, err)
			conf.sh = core.NewScheduler(logger)
			conf.registerAllJobs()
			assert.Equal(t, 1, registeredJobCount(conf.sh), "the daemon schedules the job")
		})
	}
}

// With strict validation the daemon does not load a file with a validation
// error, so no line says that it schedules a job of the file.
func TestValidateExecute_StrictValidationSchedulesNothing(t *testing.T) {
	t.Parallel()
	const dots = "[job-compose \"dots\"]\nschedule = @daily\nservice = db\ncommand = cat ../../x\n"
	const scheduled = "the daemon schedules them"

	err := validateText(t, strictOn+dots+pipedJob)
	lineWith(t, err, "does not load the file")
	assert.NotContains(t, lineWith(t, err, "every run"), scheduled)

	err = validateText(t, strictOn+dots)
	assert.Contains(t, lineWith(t, err, "every run"), scheduled, "no validation error: the daemon loads the file")
}

// These jobs run, so an error that only strict validation finds is tolerated,
// and a job without one is not reported.
func TestValidateExecute_JobsWhoseRunsCanSucceed(t *testing.T) {
	t.Parallel()
	for name, tc := range map[string]struct{ body, finding string }{
		"compose command":              {"[job-compose \"job\"]\nschedule = @daily\nservice = db\ncommand = curl example.com\n", "Command"},
		"image Docker accepts":         {"[job-run \"job\"]\nschedule = @daily\nimage = my__app\n", "Image"},
		"image that is not used":       {"[job-run \"job\"]\nschedule = @daily\ncontainer = c\nimage = Alpine\n", "Image"},
		"exec command with a pipe":     {"[job-exec \"job\"]\nschedule = @daily\ncontainer = c\ncommand = sh -c \"a | b\"\n", "Command"},
		"service with a named volume":  {"[job-service-run \"job\"]\nschedule = @daily\nimage = alpine\nvolume = data:/data:ro\n", ""},
		"image with registry and hash": {"[job-run \"job\"]\nschedule = @daily\nimage = localhost:5000/a/b@sha256:" + strings.Repeat("a", 64) + "\n", ""},
		"image ID":                     {"[job-run \"job\"]\nschedule = @daily\nimage = " + strings.Repeat("a", 64) + "\n", ""},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			err := validateText(t, tc.body)
			if tc.finding == "" {
				require.NoError(t, err)
				return
			}
			assert.Contains(t, lineWith(t, err, "\"job\"."+tc.finding), tolerated)
			assert.NotContains(t, err.Error(), "every run")
		})
	}
}

// main reads the log level only from a config that is one file. For a glob
// pattern the daemon starts and uses the default level.
func TestValidateExecute_LogLevelOfAGlobConfig(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	writeFile(t, dir, "a.ini", "[global]\nlog-level = loud\n")
	validate := func(level string) error {
		return (&ValidateCommand{
			ConfigFile: filepath.Join(dir, "*.ini"), LogLevel: level, Logger: test.NewTestLogger(), LevelVar: &slog.LevelVar{},
		}).Execute(nil)
	}
	assert.Contains(t, lineWith(t, validate(""), "'log-level'"), tolerated)
	assert.Contains(t, lineWith(t, validate("info"), "'log-level'"), tolerated, "a flag sets a valid level")
	assert.NotContains(t, validate("loud").Error(), tolerated)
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
		"unknown log level":              {"log-level = loud\n", "log-level", true},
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
