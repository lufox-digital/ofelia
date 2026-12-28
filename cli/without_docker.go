// Copyright (c) 2026 Lufox Digital GmbH
// SPDX-License-Identifier: MIT

package cli

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"log/slog"
	"os"

	"github.com/netresearch/ofelia/core/persist"
)

// errNeedsDocker refuses a job on a daemon that started without Docker.
var errNeedsDocker = errors.New("the job needs Docker, and the daemon started without it; restart the daemon once Docker is available")

// connectDocker connects to Docker and merges the jobs of container labels. If
// that fails and mayRunWithoutDocker allows it, the daemon starts without
// Docker.
func (c *Config) connectDocker() error {
	err := c.initDockerHandler()
	if err == nil {
		c.mergeJobsFromDockerContainers()
		return nil
	}
	if !c.mayRunWithoutDocker(err) {
		return err
	}
	c.logger.Warn("No Docker socket found, and the config file has only local jobs: starting without Docker. "+
		"Jobs in container labels are not loaded, and jobs that need Docker are refused, until a restart with Docker.",
		"error", err)
	c.noDocker = err
	c.dockerHandler = newConfigWatcher(c, c.logger, &c.Docker)
	return nil
}

// mayRunWithoutDocker reports whether the daemon can start although the
// connection to Docker failed with err. Only Docker knows the jobs of container
// labels, so a daemon without it may miss jobs. That is acceptable only if the
// config file has local jobs alone, there is no socket, and no setting says
// that Docker should be there.
func (c *Config) mayRunWithoutDocker(err error) bool {
	return errors.Is(err, fs.ErrNotExist) &&
		os.Getenv("DOCKER_HOST") == "" &&
		!c.hasDockerSettings() &&
		c.hasOnlyLocalJobs()
}

// hasDockerSettings reports whether a setting is used that says that Docker
// should be there: it selects containers or their jobs, or waits for Docker.
func (c *Config) hasDockerSettings() bool {
	return len(c.Docker.Filters) > 0 ||
		c.Docker.IncludeStopped ||
		c.Docker.DockerPollInterval > 0 ||
		c.Docker.StartupRetryCount > 0 ||
		c.Global.AllowHostJobsFromLabels ||
		(c.Global.JobExecLabelScope != "" && c.Global.JobExecLabelScope != jobExecScopeService)
}

// hasOnlyLocalJobs reports whether the configuration has a local job, and no
// job or Compose project that needs Docker.
func (c *Config) hasOnlyLocalJobs() bool {
	return len(c.LocalJobs) > 0 &&
		len(c.ExecJobs)+len(c.RunJobs)+len(c.ServiceJobs)+len(c.ComposeJobs) == 0 &&
		len(c.ComposeProjects) == 0
}

// checkStateWithoutDocker returns the error of the connection to Docker if the
// daemon started without it and the state file has a job that needs it.
func (c *Config) checkStateWithoutDocker(jobs map[string]*persist.Job) error {
	if c.noDocker == nil {
		return nil
	}
	for name, job := range jobs {
		// A job without a type is a local job, see assembleAPIJob.
		if job.Type != persist.JobTypeLocal && job.Type != "" {
			return fmt.Errorf("job %q of the state file needs Docker: %w", name, c.noDocker)
		}
	}
	return nil
}

// newConfigWatcher returns a handler without a Docker connection. It only
// reloads the config file when that changes.
func newConfigWatcher(notifier dockerContainersUpdate, logger *slog.Logger, cfg *DockerConfig) *DockerHandler {
	ctx, cancel := context.WithCancel(context.Background())
	c := &DockerHandler{
		ctx:                ctx,
		cancel:             cancel,
		notifier:           notifier,
		logger:             logger,
		configPollInterval: cfg.ConfigPollInterval,
	}
	c.startConfigWatcher()
	return c
}
