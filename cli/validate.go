// Copyright (c) 2025-2026 Lufox Digital GmbH
// SPDX-License-Identifier: MIT

package cli

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"os"
	"sort"
	"strings"

	defaults "github.com/creasty/defaults"

	"github.com/netresearch/ofelia/config"
	"github.com/netresearch/ofelia/core"
)

// ValidateCommand validates the config file
type ValidateCommand struct {
	ConfigFile string `long:"config" env:"OFELIA_CONFIG" description:"configuration file"`
	// StateFile mirrors the daemon's option. Validation only checks whether one
	// is set: Compose jobs with missed_fires: one or concurrency: queue need it.
	StateFile string `long:"state-file" env:"OFELIA_STATE_FILE" description:"the daemon's state file; only checks whether one is set"`
	LogLevel  string `long:"log-level" env:"OFELIA_LOG_LEVEL" description:"Set log level (overrides config)"`
	Logger    *slog.Logger
	LevelVar  *slog.LevelVar
}

// ErrJobDefinitionInvalid is returned by validate for jobs the daemon refuses
// at load.
var ErrJobDefinitionInvalid = errors.New("jobs that cannot run")

// errEveryRunFails reports jobs that the daemon schedules and whose runs all
// fail because of a setting.
var errEveryRunFails = errors.New("jobs of which every run fails")

// checkJobs returns two groups of jobs with the reason, keyed by their section
// as the validator names it, such as job-run "backup". The daemon does not
// schedule the refused ones: job assembly refuses the definition, or the
// scheduler the schedule. It schedules the failing ones, and every run fails.
// The defaults must be applied.
func (c *Config) checkJobs() (refused, failing map[string]error) {
	refused, failing = make(map[string]error), make(map[string]error)
	scheduler := core.NewScheduler(c.logger)
	check := func(section, name string, j jobConfig) {
		if err := refusal(scheduler, j); err != nil {
			refused[jobSection(section, name)] = err
		} else if err := runFailure(j); err != nil {
			failing[jobSection(section, name)] = err
		}
	}
	for name, j := range c.ExecJobs {
		check(jobExec, name, j)
	}
	for name, j := range c.RunJobs {
		check(jobRun, name, j)
	}
	for name, j := range c.LocalJobs {
		check(jobLocal, name, j)
	}
	for name, j := range c.ServiceJobs {
		check(jobServiceRun, name, j)
	}
	for name, j := range c.ComposeJobs {
		check(jobCompose, name, j)
	}
	return refused, failing
}

// refusal returns why the daemon does not schedule j, or nil.
func refusal(scheduler *core.Scheduler, j jobConfig) error {
	if v, ok := j.(validatable); ok {
		if err := v.Validate(); err != nil {
			return err //nolint:wrapcheck // the message is complete
		}
	}
	return scheduler.ValidateSchedule(j.GetSchedule()) //nolint:wrapcheck // the message is complete
}

// runFailure returns why every run of j fails, or nil.
func runFailure(j jobConfig) error {
	if v, ok := j.(interface{ CheckRun() error }); ok {
		return v.CheckRun() //nolint:wrapcheck // the message is complete
	}
	return nil
}

// jobReasons lists jobs with their reasons in the order of the job names.
func jobReasons(jobs map[string]error) string {
	lines := make([]string, 0, len(jobs))
	for job, err := range jobs {
		lines = append(lines, fmt.Sprintf("[%s]: %v", job, err))
	}
	sort.Strings(lines)
	return strings.Join(lines, "; ")
}

// jobSection names a job like the fields of config.ValidationErrors do.
func jobSection(section, name string) string {
	return fmt.Sprintf("%s %q", section, name)
}

// validationErrors checks c, a config that parseConfigFiles returned, and
// returns the errors of every group, one per line, or nil. Each group says
// what the daemon does with it. logLevelStops says that the daemon does not
// start with the log level of the file.
func (c *Config) validationErrors(logLevelStops bool) error {
	// The validator reads the values of the file. The jobs are checked with
	// the defaults, as the daemon does.
	findings, _ := errors.AsType[config.ValidationErrors](config.NewConfigValidator(c).Validate())
	applyConfigDefaults(c)
	refused, failing := c.checkJobs()
	loaded := !c.Global.EnableStrictValidation || len(findings) == 0

	var groups []error
	if rejected := c.rejectedComposeProjects(); len(rejected) > 0 {
		groups = append(groups, fmt.Errorf("%w (the daemon schedules none of their jobs): %s",
			ErrComposeProjectRejected, strings.Join(rejected, ", ")))
	}
	if len(refused) > 0 {
		groups = append(groups, fmt.Errorf("%w (the daemon leaves them out): %s", ErrJobDefinitionInvalid, jobReasons(refused)))
	}
	if len(failing) > 0 {
		groups = append(groups, everyRunFails(failing, loaded))
	}

	if !loaded {
		groups = append(groups, fmt.Errorf(
			"configuration validation failed (enable-strict-validation is on, so the daemon does not load the file): %w", findings))
		return errors.Join(groups...)
	}
	var tolerated, enforced config.ValidationErrors
	for _, f := range findings {
		if c.daemonTolerates(f, logLevelStops) && !concernsJob(f, refused) && !concernsJob(f, failing) {
			tolerated = append(tolerated, f)
		} else {
			enforced = append(enforced, f)
		}
	}
	if len(enforced) > 0 {
		groups = append(groups, fmt.Errorf(
			"configuration validation failed (the job does not run or every run fails, or the daemon does not start): %w", enforced))
	}
	if len(tolerated) > 0 {
		groups = append(groups, fmt.Errorf(
			"configuration validation failed (tolerated by the daemon while enable-strict-validation is off): %w", tolerated))
	}
	return errors.Join(groups...)
}

// everyRunFails returns the error for the failing jobs. loaded says whether the
// daemon loads the file, and so schedules them.
func everyRunFails(failing map[string]error, loaded bool) error {
	if !loaded {
		return fmt.Errorf("%w: %s", errEveryRunFails, jobReasons(failing))
	}
	return fmt.Errorf("%w (the daemon schedules them): %s", errEveryRunFails, jobReasons(failing))
}

// concernsJob reports whether f is an error in a setting of one of jobs.
func concernsJob(f config.ValidationError, jobs map[string]error) bool {
	for job := range jobs {
		// "<job>.<setting>", or "<job>: <setting>" for a missing one.
		if strings.HasPrefix(f.Field, job+".") || strings.HasPrefix(f.Field, job+":") {
			return true
		}
	}
	return false
}

// daemonTolerates reports whether the daemon starts in spite of f when strict
// validation is off. It then does not look for such an error itself; what
// counts is whether a server that [global] enables can start. Flags and
// environment variables of the daemon are not known here.
func (c *Config) daemonTolerates(f config.ValidationError, logLevelStops bool) bool {
	g := &c.Global
	switch f.Field {
	case "log-level":
		return !logLevelStops
	case "web-address":
		return !g.EnableWeb || canListenOn(g.WebAddr)
	case "pprof-address":
		return !g.EnablePprof || canListenOn(g.PprofAddr)
	case "web-password-hash":
		return !g.EnableWeb || !g.WebAuthEnabled
	default:
		return true
	}
}

// canListenOn reports whether addr has the form net.Listen accepts, which
// allows more than the validator, such as an IPv6 address.
func canListenOn(addr string) bool {
	_, port, err := net.SplitHostPort(addr)
	if err != nil {
		return false
	}
	_, err = net.DefaultResolver.LookupPort(context.Background(), "tcp", port)
	return err == nil
}

// Execute runs the validation command
func (c *ValidateCommand) Execute(_ []string) error {
	// main passes the level of the file when no flag sets one and the config
	// is a single file, so this can be an error of the file: the others are
	// reported with it. The daemon gets its level the same way and does not
	// start with an invalid one.
	var levelErr error
	if err := ApplyLogLevel(c.LogLevel, c.LevelVar); err != nil {
		c.Logger.Error(fmt.Sprintf("Failed to apply log level: %v", err))
		levelErr = fmt.Errorf("invalid log level configuration (the daemon does not start): %w", err)
	}

	c.Logger.Debug(fmt.Sprintf("Validating %q ... ", c.ConfigFile))
	conf, err := parseConfigFiles(c.ConfigFile, c.Logger, scheduleStateFor(c.StateFile), removedOptionLog{})
	if err != nil {
		c.Logger.Error("ERROR")
		return errors.Join(levelErr, err)
	}
	if c.LogLevel == "" {
		if err := ApplyLogLevel(conf.Global.LogLevel, c.LevelVar); err != nil {
			c.Logger.Warn(fmt.Sprintf("Failed to apply config log level (using default): %v", err))
		}
	}

	// Validate regardless of enable-strict-validation. That flag decides
	// whether the *daemon* refuses to load a questionable config; running
	// this command is itself the request to have the config checked, so
	// answering "looks fine" because a runtime toggle is off would make the
	// one command whose purpose is validation the one that does not validate.
	if err := errors.Join(levelErr, conf.validationErrors(levelErr != nil)); err != nil {
		c.Logger.Error("ERROR")
		return err
	}

	out, err := json.MarshalIndent(conf, "", "  ")
	if err != nil {
		return fmt.Errorf("marshal config: %w", err)
	}
	_, _ = fmt.Fprintln(os.Stdout, string(out))

	c.Logger.Debug("OK")
	return nil
}

func applyConfigDefaults(conf *Config) {
	for _, j := range conf.ExecJobs {
		_ = defaults.Set(j)
	}
	for _, j := range conf.RunJobs {
		_ = defaults.Set(j)
	}
	for _, j := range conf.LocalJobs {
		_ = defaults.Set(j)
	}
	for _, j := range conf.ServiceJobs {
		_ = defaults.Set(j)
	}
	for _, j := range conf.ComposeJobs {
		_ = defaults.Set(j)
	}
}
