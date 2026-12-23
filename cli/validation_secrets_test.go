// Copyright (c) 2026 Lufox Digital GmbH
// SPDX-License-Identifier: MIT

package cli

import (
	"encoding/json"
	"errors"
	"fmt"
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

// A line that cannot be parsed can hold a secret. The error names the line by
// its number.
func TestParseErrors_DoNotQuoteTheLine(t *testing.T) {
	t.Parallel()
	head := "# smtp-password " + secretValue + "\n[job-local \"job\"]\nschedule = @daily\ncommand = true\n"
	for name, tc := range map[string]struct{ line, want string }{
		"no delimiter":         {"smtp-password " + secretValue, "key-value delimiter not found in line 5"},
		"no delimiter, quoted": {"smtp-password from \"" + secretValue + "\"", "key-value delimiter not found in line 5"},
		"no key":               {"= " + secretValue, "empty key name in line 5"},
		"open quoted key":      {"\"" + secretValue + " = x", "missing closing key quote in line 5"},
		"open value":           {"smtp-password = \"\"\"" + secretValue, "missing closing key quote in line 5"},
		"unclosed section":     {"[" + secretValue, "unclosed section in line 5"},
		"empty section name":   {"[]\nx = " + secretValue, "empty section name"},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			shown := messagesFor(t, head+tc.line+"\n")
			assert.NotContains(t, shown, secretValue)
			assert.Contains(t, shown, tc.want)
		})
	}
}
