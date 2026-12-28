// Copyright (c) 2025-2026 Lufox Digital GmbH
// SPDX-License-Identifier: MIT

package cli

import (
	"fmt"

	defaults "github.com/creasty/defaults"

	"github.com/netresearch/ofelia/core"
)

// assembleJob turns a job definition into a job: it applies Ofelia's
// struct-tag defaults and the global settings every job of that kind takes.
// The kind-specific rules live in the switch, so a rule added here reaches
// boot, INI reload, label reload and BuildAPIJob (web API and state file) at
// once. Last it checks the job with its own Validate, so a job that can never
// run is rejected the same way from every source. Middlewares and
// registration are left to the caller.
func (c *Config) assembleJob(name string, j jobConfig) error {
	if _, local := j.(*LocalJobConfig); c.noDocker != nil && !local {
		return errNeedsDocker
	}
	_ = defaults.Set(j)
	switch j := j.(type) {
	case *ExecJobConfig:
		c.applyDefaultUser(&j.User)
		j.Provider = c.dockerProvider()
		j.InitializeRuntimeFields()
		j.Name = name
	case *RunJobConfig:
		c.applyDefaultUser(&j.User)
		j.Provider = c.dockerProvider()
		j.InitializeRuntimeFields()
		j.Name = name
	case *RunServiceConfig:
		c.applyDefaultUser(&j.User)
		j.Provider = c.dockerProvider()
		j.InitializeRuntimeFields()
		j.Name = name
	case *LocalJobConfig:
		j.Name = name
	case *ComposeJobConfig:
		c.dropComposeExecMaxRuntime(name, &j.ComposeJob)
		c.dropComposeExecRetries(name, &j.ComposeJob)
		j.Provider = c.dockerProvider()
		j.Name = name
	default:
		panic(fmt.Sprintf("assembleJob: unknown job config type %T", j))
	}
	cfg := j.middlewareConfigs()
	c.mergeNotificationDefaults(cfg.Mail, cfg.Save)
	c.injectDedup(cfg.Mail)
	if v, ok := j.(validatable); ok {
		if err := v.Validate(); err != nil {
			return fmt.Errorf("invalid job configuration: %w", err)
		}
	}
	return nil
}

// dockerProvider returns the Docker provider jobs are assembled with, or nil
// when the daemon has no Docker handler.
func (c *Config) dockerProvider() core.DockerProvider {
	if c.dockerHandler == nil {
		return nil
	}
	return c.dockerHandler.GetDockerProvider()
}

// assembleAs adapts assembleJob to the prep callback that syncJobMap,
// addNewJob and replaceIfChanged take for one job kind.
func assembleAs[J jobConfig](c *Config) func(string, J) error {
	return func(name string, j J) error { return c.assembleJob(name, j) }
}

// middlewareConfigs returns the job's own overlap, save and mail settings. An
// empty save or mail setting inherits from [global].
func (c *ExecJobConfig) middlewareConfigs() jobMiddlewareConfigs {
	return jobMiddlewareConfigs{&c.OverlapConfig, &c.SaveConfig, &c.MailConfig}
}

// middlewareConfigs: see ExecJobConfig.middlewareConfigs.
func (c *RunJobConfig) middlewareConfigs() jobMiddlewareConfigs {
	return jobMiddlewareConfigs{&c.OverlapConfig, &c.SaveConfig, &c.MailConfig}
}

// middlewareConfigs: see ExecJobConfig.middlewareConfigs.
func (c *RunServiceConfig) middlewareConfigs() jobMiddlewareConfigs {
	return jobMiddlewareConfigs{&c.OverlapConfig, &c.SaveConfig, &c.MailConfig}
}

// middlewareConfigs: see ExecJobConfig.middlewareConfigs.
func (c *LocalJobConfig) middlewareConfigs() jobMiddlewareConfigs {
	return jobMiddlewareConfigs{&c.OverlapConfig, &c.SaveConfig, &c.MailConfig}
}

// middlewareConfigs: see ExecJobConfig.middlewareConfigs.
func (c *ComposeJobConfig) middlewareConfigs() jobMiddlewareConfigs {
	return jobMiddlewareConfigs{&c.OverlapConfig, &c.SaveConfig, &c.MailConfig}
}
