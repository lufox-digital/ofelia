// Copyright (c) 2026 Lufox Digital GmbH
// SPDX-License-Identifier: MIT

package core

import (
	"fmt"

	"github.com/distribution/reference"

	"github.com/netresearch/ofelia/config"
)

// The CheckRun methods return the error with which every run of a job fails
// because of its settings, whatever the host and the containers look like, or
// nil. Such a job passes Validate and is scheduled. ExecJob and LocalJob have
// no such setting: they run every command.

// CheckRun reports a command that buildCommand refuses.
func (j *ComposeJob) CheckRun() error {
	_, err := j.commandArgs(config.NewCommandValidator())
	return err
}

// CheckRun reports an image name that Docker refuses. A job with a container
// does not use its image.
func (j *RunJob) CheckRun() error {
	if j.Container != "" {
		return nil
	}
	return checkImageName(j.Image)
}

// CheckRun reports an image name that Docker refuses and a malformed volume.
func (j *RunServiceJob) CheckRun() error {
	if err := checkImageName(j.Image); err != nil {
		return err
	}
	for _, v := range j.Volume {
		if _, err := parseVolumeMount(v); err != nil {
			return err
		}
	}
	return nil
}

// checkImageName reports a name that is neither an image reference nor an ID.
func checkImageName(image string) error {
	if _, err := reference.ParseAnyReference(image); err != nil {
		return fmt.Errorf("image %q: %w", image, err)
	}
	return nil
}
