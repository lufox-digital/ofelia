// Copyright (c) 2026 Lufox Digital GmbH
// SPDX-License-Identifier: MIT

package composeproject

import (
	"context"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// cause returns the text of the operating system for a failed file operation.
func cause(t *testing.T, err error) string {
	t.Helper()
	var pathErr *fs.PathError
	require.ErrorAs(t, err, &pathErr)
	return pathErr.Err.Error()
}

// missingFile returns the text of the operating system for a missing file.
func missingFile(t *testing.T) string {
	t.Helper()
	_, err := os.Stat(filepath.Join(t.TempDir(), "missing"))
	return cause(t, err)
}

// An error of a project that does not load names the kind of error, but quotes
// nothing from the project's files, which can hold secrets.
func TestLoad_ErrorsDoNotQuoteTheFiles(t *testing.T) {
	t.Parallel()
	const (
		secret  = "S3KRET"
		job     = "name: shop\njobs:\n  backup:\n    image: alpine\n    triggers:\n      schedule:\n        - cron: \"0 2 * * *\"\n"
		generic = "the Compose files or the env files are not valid"
	)
	for name, tc := range map[string]struct {
		compose, dotEnv, jobEnv, want string
	}{
		"unterminated quote in .env": {compose: job, dotEnv: "A=\"" + secret + "\n", want: generic},
		"space in a key of .env":     {compose: job, dotEnv: secret + " B=c\n", want: generic},
		"invalid template": {
			compose: job + "    environment:\n      A: \"pa${" + secret + "\"\n", want: "a value has an invalid template",
		},
		"required variable": {
			compose: job + "    environment:\n      A: \"${NOT_SET_HERE:?" + secret + "}\"\n",
			want:    "the required variable NOT_SET_HERE is not set",
		},
		"wrong type":       {compose: "jobs: " + secret + "\n", want: generic},
		"unknown key":      {compose: job + "    " + secret + ": 1\n", want: generic},
		"invalid number":   {compose: job + "    mem_limit: " + secret + "\n", want: generic},
		"no YAML":          {compose: job + "\t" + secret + ": [\n", want: generic},
		"env_file":         {compose: job + "    env_file: job.env\n", jobEnv: "A=\"" + secret + "\n", want: "job \"backup\": its environment, an env_file"},
		"missing env_file": {compose: job + "    env_file: " + secret + ".env\n", want: "job \"backup\": its environment, an env_file"},
		"missing secret file": {
			compose: job + "    secrets: [db]\nsecrets:\n  db:\n    file: ./" + secret + "\n",
			want:    "snapshot secrets/db: open: " + missingFile(t),
		},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			dir := t.TempDir()
			path := filepath.Join(dir, "compose.yaml")
			require.NoError(t, os.WriteFile(path, []byte(tc.compose), 0o600))
			require.NoError(t, os.WriteFile(filepath.Join(dir, ".env"), []byte(tc.dotEnv), 0o600))
			require.NoError(t, os.WriteFile(filepath.Join(dir, "job.env"), []byte(tc.jobEnv), 0o600))

			_, err := ComposeGoLoader{}.Load(context.Background(), Spec{Name: "shop", Files: []string{path}})
			require.Error(t, err)
			assert.NotContains(t, err.Error(), secret)
			assert.Contains(t, err.Error(), tc.want)
			assert.ErrorIs(t, err, ErrInvalidSpec)
		})
	}
}

// A configured file that cannot be read is named: its path is from the
// registration.
func TestLoad_ErrorNamesAConfiguredFile(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	path := filepath.Join(dir, "compose.yaml")
	require.NoError(t, os.WriteFile(path, []byte("name: shop\nservices: {}\n"), 0o600))
	missing := filepath.Join(dir, "missing")
	for name, tc := range map[string]struct {
		spec Spec
		want string
	}{
		"compose file":   {Spec{Files: []string{missing}}, fmt.Sprintf("file %q: %s", missing, missingFile(t))},
		"env file":       {Spec{Files: []string{path}, EnvFiles: []string{missing}}, fmt.Sprintf("file %q: %s", missing, missingFile(t))},
		"is a directory": {Spec{Files: []string{dir}}, fmt.Sprintf("file %q: is a directory", dir)},
	} {
		_, err := ComposeGoLoader{}.Load(context.Background(), tc.spec)
		require.ErrorIs(t, err, ErrInvalidSpec, name)
		assert.Contains(t, err.Error(), tc.want, name)
	}
}

// A file without read permission is named with the reason, like a missing one.
func TestLoad_ErrorNamesAFileWithoutReadPermission(t *testing.T) {
	t.Parallel()
	if os.Geteuid() <= 0 {
		t.Skip("needs a user whom file permissions stop: not root, and not Windows")
	}
	dir := t.TempDir()
	readable, locked := filepath.Join(dir, "compose.yaml"), filepath.Join(dir, "locked")
	require.NoError(t, os.WriteFile(readable, []byte("name: shop\nservices: {}\n"), 0o600))
	require.NoError(t, os.WriteFile(locked, []byte("A=b\n"), 0o000))
	_, openErr := os.Open(locked)
	want := fmt.Sprintf("file %q: %s", locked, cause(t, openErr))
	for name, spec := range map[string]Spec{
		"compose file": {Files: []string{locked}},
		"env file":     {Files: []string{readable}, EnvFiles: []string{locked}},
	} {
		_, err := ComposeGoLoader{}.Load(context.Background(), spec)
		require.ErrorIs(t, err, ErrInvalidSpec, name)
		assert.Contains(t, err.Error(), want, name)
	}
}

// The error ends with a command that checks the same selection.
func TestLoad_ErrorNamesTheCheckCommand(t *testing.T) {
	t.Parallel()
	spec := Spec{
		Files: []string{"a.yaml", "b c.yaml"}, EnvFiles: []string{"x.env"}, Profiles: []string{"p"},
		ProjectName: "shop", ProjectDirectory: "/srv",
	}
	assert.Equal(t, "docker compose --project-directory '/srv' -p 'shop' -f 'a.yaml' -f 'b c.yaml' "+
		"--env-file 'x.env' --profile 'p' config --quiet", checkCommand(spec))

	_, err := ComposeGoLoader{}.Load(context.Background(), Spec{Name: "shop", Files: []string{"/does/not/exist"}})
	assert.ErrorContains(t, err, "docker compose -f '/does/not/exist' config --quiet")
}

// The command is quoted for a POSIX shell, and the error says so.
func TestLoad_ErrorNamesTheShell(t *testing.T) {
	t.Parallel()
	_, err := ComposeGoLoader{}.Load(context.Background(), Spec{Name: "shop", Files: []string{"/does/not/exist"}})
	assert.ErrorContains(t, err, "check it in a POSIX shell with: docker compose")
}

// After the deadline, no file is looked at: that could block again.
func TestLoadError_DeadlineBeforeFiles(t *testing.T) {
	t.Parallel()
	spec := Spec{Name: "shop", Files: []string{filepath.Join(t.TempDir(), "missing")}}
	err := loadError(spec, fmt.Errorf("load: %w", context.DeadlineExceeded))
	require.ErrorIs(t, err, ErrInvalidSpec)
	assert.ErrorContains(t, err, "loading took too long")
}
