// Copyright (c) 2026 Lufox Digital GmbH
// SPDX-License-Identifier: MIT

package core

import (
	"errors"
	"testing"
)

func TestExecJobValidate(t *testing.T) {
	t.Parallel()
	cases := []struct {
		name, container, command string
		want                     error
	}{
		{"valid", "app", "id", nil},
		{"no container", "", "id", ErrExecContainerRequired},
		{"no command", "app", "", ErrEmptyCommand},
		{"blank command", "app", "  ", ErrEmptyCommand},
	}
	for _, tc := range cases {
		j := &ExecJob{}
		j.Container, j.Command = tc.container, tc.command
		if err := j.Validate(); !errors.Is(err, tc.want) || (tc.want == nil) != (err == nil) {
			t.Errorf("%s: Validate() = %v, want %v", tc.name, err, tc.want)
		}
	}
}

func TestLocalJobValidate(t *testing.T) {
	t.Parallel()
	j := &LocalJob{}
	j.Command = " "
	if err := j.Validate(); !errors.Is(err, ErrEmptyCommand) {
		t.Errorf("blank command: Validate() = %v, want %v", err, ErrEmptyCommand)
	}
	j.Command = "true"
	if err := j.Validate(); err != nil {
		t.Errorf("valid: Validate() = %v", err)
	}
}

func TestComposeJobValidate(t *testing.T) {
	t.Parallel()
	cases := []struct {
		name, file, service string
		wantErr             bool
	}{
		{"valid", "compose.yml", "db", false},
		{"bad service", "compose.yml", "bad name", true},
		{"file in /etc", "/etc/compose.yml", "db", true},
	}
	for _, tc := range cases {
		j := &ComposeJob{}
		j.File, j.Service = tc.file, tc.service
		if err := j.Validate(); (err != nil) != tc.wantErr {
			t.Errorf("%s: Validate() = %v, want error %v", tc.name, err, tc.wantErr)
		}
	}
}

func TestValidate_RetryDelays(t *testing.T) {
	t.Parallel()
	for name, set := range map[string]func(j *BareJob, ms int){
		"retry-delay-ms":     func(j *BareJob, ms int) { j.RetryDelayMs = ms },
		"retry-max-delay-ms": func(j *BareJob, ms int) { j.RetryMaxDelayMs = ms },
	} {
		for _, ms := range []int{0, 1, -1} {
			bare := BareJob{Command: "true"}
			set(&bare, ms)
			for kind, j := range map[string]interface{ Validate() error }{
				"exec":    &ExecJob{BareJob: BareJob{Command: "true", RetryDelayMs: bare.RetryDelayMs, RetryMaxDelayMs: bare.RetryMaxDelayMs}, Container: "c"},
				"run":     &RunJob{BareJob: BareJob{RetryDelayMs: bare.RetryDelayMs, RetryMaxDelayMs: bare.RetryMaxDelayMs}, Image: "i"},
				"local":   &LocalJob{BareJob: BareJob{Command: "true", RetryDelayMs: bare.RetryDelayMs, RetryMaxDelayMs: bare.RetryMaxDelayMs}},
				"service": &RunServiceJob{BareJob: BareJob{RetryDelayMs: bare.RetryDelayMs, RetryMaxDelayMs: bare.RetryMaxDelayMs}, Image: "i"},
				"compose": &ComposeJob{BareJob: BareJob{RetryDelayMs: bare.RetryDelayMs, RetryMaxDelayMs: bare.RetryMaxDelayMs}, Service: "s", File: "compose.yml"},
			} {
				got := ""
				if err := j.Validate(); err != nil {
					got = err.Error()
				}
				want := ""
				if ms < 0 {
					want = name + " must not be negative: -1"
				}
				if got != want {
					t.Errorf("%s with %s = %d: Validate() = %q, want %q", kind, name, ms, got, want)
				}
			}
		}
	}
}
