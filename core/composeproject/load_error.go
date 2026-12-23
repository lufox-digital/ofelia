// Copyright (c) 2026 Lufox Digital GmbH
// SPDX-License-Identifier: MIT

package composeproject

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"strings"

	"github.com/compose-spec/compose-go/v2/template"
)

// errEnvironment marks an error of compose-go while it resolves the
// environment and the labels of jobs and services.
var errEnvironment = errors.New("the environment, an env_file or a label_file of a job or service is missing or not valid")

// loadError returns the error for a project that does not load. The errors of
// compose-go quote the Compose files and the env files, which can hold secrets,
// and the error is logged. So it is never passed on: the result has a reason
// from the list below, which is written here, and a command that checks the
// same files and shows the details to whoever runs it. The errors of this
// package are passed on.
func loadError(spec Spec, err error) error {
	if errors.Is(err, ErrUnsupportedTrigger) || errors.Is(err, ErrInvalidSpec) {
		return err
	}
	return fmt.Errorf("%w %q: %s; check it with: %s", ErrInvalidSpec, spec.Name, loadReason(spec, err), checkCommand(spec))
}

// loadReason describes the kinds of error it knows and names what the
// registration names, or a variable. For every other error it says no more
// than that the files are not valid.
func loadReason(spec Spec, err error) string {
	if reason := unreadableFile(append(append([]string{}, spec.Files...), spec.EnvFiles...)); reason != "" {
		return reason
	}
	if required, ok := errors.AsType[*template.MissingRequiredError](err); ok {
		return "the required variable " + required.Variable + " is not set"
	}
	if _, ok := errors.AsType[*template.InvalidTemplateError](err); ok {
		return "a value has an invalid template"
	}
	switch {
	case errors.Is(err, context.DeadlineExceeded):
		return "loading took too long"
	case errors.Is(err, errEnvironment):
		return errEnvironment.Error()
	default:
		return "the Compose files or the env files are not valid"
	}
}

// unreadableFile returns why the first of paths that cannot be read as a file
// cannot, or "".
func unreadableFile(paths []string) string {
	for _, path := range paths {
		info, err := os.Stat(path)
		if err != nil {
			return fmt.Sprintf("file %q: %v", path, withoutPath(err))
		}
		if info.IsDir() {
			return fmt.Sprintf("file %q: is a directory", path)
		}
	}
	return ""
}

// withoutPath returns the cause of an error of a file operation. The path can
// come from a value of the project.
func withoutPath(err error) error {
	if pathErr, ok := errors.AsType[*fs.PathError](err); ok {
		return pathErr.Err
	}
	return err
}

// checkCommand returns the docker compose command that loads the project of
// spec and prints only its errors.
func checkCommand(spec Spec) string {
	var b strings.Builder
	b.WriteString("docker compose")
	add := func(flag string, values ...string) {
		for _, value := range values {
			if value != "" {
				b.WriteString(" " + flag + " '" + strings.ReplaceAll(value, "'", "'\\''") + "'")
			}
		}
	}
	add("--project-directory", spec.ProjectDirectory)
	add("-p", spec.ProjectName)
	add("-f", spec.Files...)
	add("--env-file", spec.EnvFiles...)
	add("--profile", spec.Profiles...)
	return b.String() + " config --quiet"
}
