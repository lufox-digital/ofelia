// Copyright (c) 2026 Lufox Digital GmbH
// SPDX-License-Identifier: MIT

package cli

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"reflect"
	"regexp"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/netresearch/ofelia/config"
	"github.com/netresearch/ofelia/middlewares"
	"github.com/netresearch/ofelia/test"
)

const secretValue = "S3KRET"

// secretKeys returns the keys of the text settings of a struct that are kept
// out of JSON, which is how a setting is marked as a secret.
func secretKeys(typ reflect.Type) []string {
	var keys []string
	for field := range typ.Fields() {
		if field.Anonymous && field.Type.Kind() == reflect.Struct {
			keys = append(keys, secretKeys(field.Type)...)
			continue
		}
		key := field.Tag.Get("mapstructure")
		if field.Type.Kind() == reflect.String && field.Tag.Get("json") == "-" && key != "-" {
			keys = append(keys, key)
		}
	}
	return keys
}

// A setting whose name says that it holds a secret is marked as one.
func TestSecretSettingsAreMarked(t *testing.T) {
	t.Parallel()
	secret := regexp.MustCompile("(?i)password|secret|token|hash|credential")
	var check func(typ reflect.Type)
	check = func(typ reflect.Type) {
		for field := range typ.Fields() {
			if field.Anonymous && field.Type.Kind() == reflect.Struct {
				check(field.Type)
				continue
			}
			if field.IsExported() && field.Type.Kind() == reflect.String && secret.MatchString(field.Name) {
				assert.Equal(t, "-", field.Tag.Get("json"), "%s.%s", typ, field.Name)
			}
		}
	}
	for _, typ := range []reflect.Type{
		reflect.TypeOf(Config{}.Global), reflect.TypeFor[DockerConfig](), reflect.TypeFor[middlewares.WebhookConfig](),
		reflect.TypeFor[ExecJobConfig](), reflect.TypeFor[RunJobConfig](), reflect.TypeFor[RunServiceConfig](),
		reflect.TypeFor[LocalJobConfig](), reflect.TypeFor[ComposeJobConfig](),
	} {
		check(typ)
	}
}

// messagesFor returns what a user can read about the errors of body: the
// error of validate, the one the daemon logs, and the report of doctor.
func messagesFor(t *testing.T, body string) string {
	t.Helper()
	validateErr := validateText(t, body)
	path := writeFile(t, t.TempDir(), "ofelia.ini", body)
	_, loadErr := BuildFromFile(path, test.NewTestLogger())
	require.Error(t, validateErr)
	require.Error(t, loadErr)

	shown := validateErr.Error() + "\n" + loadErr.Error()
	for _, err := range []error{validateErr, loadErr} {
		if found, ok := errors.AsType[config.ValidationErrors](err); ok {
			shown += fmt.Sprintf("\n%v", []config.ValidationError(found))
			for _, f := range found {
				shown += fmt.Sprintf("\n%v", f.Value)
			}
		}
	}
	report := &DoctorReport{}
	(&DoctorCommand{ConfigFile: path, Logger: test.NewTestLogger()}).checkConfiguration(report)
	data, err := json.Marshal(report)
	require.NoError(t, err)
	return shown + "\n" + string(data)
}

// A validation error of a secret setting names the setting and the reason, not
// the value.
func TestValidationErrors_HideSecretValues(t *testing.T) {
	t.Parallel()
	const strict = "[global]\nenable-strict-validation = true\n"
	job := "[job-local \"job\"]\nschedule = @daily\ncommand = true\n"
	bodies := map[string]string{}
	for _, key := range secretKeys(reflect.TypeFor[LocalJobConfig]()) {
		bodies[key] = strict + job + key + " = %s\n"
	}
	for _, key := range []string{"web-password-hash", "web-secret-key"} {
		require.Contains(t, secretKeys(reflect.TypeOf(Config{}.Global)), key)
		bodies[key] = strict + key + " = %s\n" + job
	}
	require.Contains(t, bodies, "smtp-password")
	require.Contains(t, bodies, "smtp-user")

	for key, body := range bodies {
		for value, reason := range map[string]string{
			secretValue + "\x01x":                   "control characters",
			secretValue + strings.Repeat("x", 1100): "maximum length of 1024 characters",
		} {
			t.Run(key+"/"+reason, func(t *testing.T) {
				t.Parallel()
				shown := messagesFor(t, fmt.Sprintf(body, value))
				assert.NotContains(t, shown, secretValue)
				assert.Contains(t, shown, key)
				assert.Contains(t, shown, reason)
			})
		}
	}
}

// The value of another setting stays in the message.
func TestValidationErrors_ShowOtherValues(t *testing.T) {
	t.Parallel()
	err := validateText(t, "[job-local \"job\"]\nschedule = never\ncommand = true\n")
	assert.ErrorContains(t, err, "(value: never)")
}

// A line that cannot be parsed can hold a secret. The error gives the number of
// the line if exactly one line can be meant, and never its text.
func TestParseErrors_DoNotQuoteTheLine(t *testing.T) {
	t.Parallel()
	head := "# smtp-password " + secretValue + "\n[job-local \"job\"]\nschedule = @daily\ncommand = true\n"
	for name, tc := range map[string]struct{ body, want, unwanted string }{
		"no delimiter": {head + "smtp-password " + secretValue, "key-value delimiter not found in line 5", ""},
		"no delimiter, quoted": {
			head + "smtp-password from \"" + secretValue + "\"", "key-value delimiter not found in line 5", "",
		},
		"no key":             {head + "= " + secretValue, "empty key name in line 5", ""},
		"open quoted key":    {head + "\"" + secretValue + " = x", "missing closing key quote in line 5", ""},
		"unclosed section":   {head + "[" + secretValue, "unclosed section in line 5", ""},
		"empty section name": {head + "[]\nx = " + secretValue, "empty section name", ""},
		"end of another line": {
			head + "smtp-user = " + secretValue + "\n" + secretValue, "key-value delimiter not found in line 6", "",
		},
		"same text in a block": {
			head + "smtp-user = \"\"\"a\n" + secretValue + "\n\"\"\"\n" + secretValue, "key-value delimiter not found", "in line",
		},
		"open value": {head + "smtp-password = \"\"\"" + secretValue, "a multi-line value is not closed", "in line"},
		"open value after a closed one": {
			head + "smtp-user = \"\"\"" + secretValue + "\n\"\"\"\nsmtp-password = \"\"\"" + secretValue,
			"a multi-line value is not closed", "in line",
		},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			shown := messagesFor(t, tc.body+"\n")
			assert.NotContains(t, shown, secretValue)
			assert.Contains(t, shown, tc.want)
			if tc.unwanted != "" {
				assert.NotContains(t, shown, tc.unwanted)
			}
		})
	}
}

// Without its "=" a password that contains "=" or ":" becomes part of an
// unknown key. The warning shows no more than the known key it starts with.
func TestUnknownKeyWarnings_HideTextAfterWhiteSpace(t *testing.T) {
	t.Parallel()
	for name, tc := range map[string]struct{ body, want string }{
		"job":          {"[job-local \"job\"]\nsmtp-password S3KRETabc==\n", "'smtp-password (rest hidden)'"},
		"job, typo":    {"[job-local \"job\"]\nsmtp-pasword\tS3KRETabc: x\n", "'smtp-password (rest hidden)'"},
		"global":       {"[global]\nweb-password-hash S3KRETabc==\n", "'web-password-hash (rest hidden)'"},
		"no known key": {"[global]\nS3KRET-with-a-long-text S3KRETabc = x\n", "'(hidden, contains white space)'"},
		"typo":         {"[global]\nweb-addr = x\n", "'web-addr' in [global] section (did you mean 'web-address'?)"},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			var logged bytes.Buffer
			logger := slog.New(slog.NewTextHandler(&logged, &slog.HandlerOptions{Level: slog.LevelDebug}))
			_, err := BuildFromString(tc.body, logger)
			require.NoError(t, err)
			assert.Contains(t, logged.String(), tc.want)
			assert.NotContains(t, strings.ToLower(logged.String()), strings.ToLower(secretValue))
		})
	}
}

// The log of a rejected Compose project does not quote its files.
func TestRejectedComposeProject_LogHidesValues(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	compose := writeFile(t, dir, "compose.yaml", shopCompose)
	writeFile(t, dir, ".env", "PASSWORD=\""+secretValue+"\n")
	var logged bytes.Buffer
	c, err := BuildFromFile(writeFile(t, dir, "ofelia.ini", "[compose-project \"shop\"]\nfile = "+compose+"\n"),
		slog.New(slog.NewTextHandler(&logged, nil)))
	require.NoError(t, err)
	assert.Equal(t, []string{"shop"}, c.rejectedComposeProjects())
	assert.Contains(t, logged.String(), "compose.yaml")
	assert.NotContains(t, logged.String(), secretValue)
	assert.NotContains(t, c.composeRevisions["shop"], secretValue)
}
