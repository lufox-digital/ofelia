// Copyright (c) 2025-2026 Lufox Digital GmbH
// SPDX-License-Identifier: MIT

package cli

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"net/netip"
	"os"
	"runtime"
	"slices"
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
	startErrs := c.startErrors()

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
	groups = append(groups, startGroups(startErrs, findings, loaded)...)

	if !loaded {
		groups = append(groups, fmt.Errorf(
			"configuration validation failed (enable-strict-validation is on, so the daemon does not load the file): %w", findings))
		return errors.Join(groups...)
	}
	var tolerated, enforced config.ValidationErrors
	for _, f := range findings {
		if daemonTolerates(f, startErrs, logLevelStops) && !concernsJob(f, refused) && !concernsJob(f, failing) {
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

// startGroups returns an error for each of startErrs, without those of a
// setting that the validator reports in findings. loaded says whether the
// daemon loads the file; without it the daemon starts.
func startGroups(startErrs []startError, findings config.ValidationErrors, loaded bool) []error {
	effect := "the daemon does not start"
	if !loaded {
		effect = "the daemon will not start once it loads the file"
	}
	var groups []error
	for _, e := range startErrs {
		if !slices.ContainsFunc(findings, func(f config.ValidationError) bool { return f.Field == e.setting }) {
			groups = append(groups, fmt.Errorf("%s, unless a flag or environment variable changes this: %w", effect, e.err))
		}
	}
	return groups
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
// counts is whether it can start.
func daemonTolerates(f config.ValidationError, startErrs []startError, logLevelStops bool) bool {
	if f.Field == "log-level" {
		return !logLevelStops
	}
	return !slices.ContainsFunc(startErrs, func(e startError) bool { return f.Field == e.setting })
}

// startError is an error in a [global] setting that keeps the daemon from
// starting. setting is empty for an error in more than one.
type startError struct {
	setting string
	err     error
}

// errListenAddress reports an address of the web UI or of pprof that cannot be
// bound.
var errListenAddress = errors.New("invalid listen address")

// errSharedPort reports that the web UI and pprof cannot both be bound.
var errSharedPort = errors.New("web-address and pprof-address use the same port")

// startErrors returns why the daemon does not start the web UI and pprof with
// these settings, and so does not start at all: the checks of
// DaemonCommand.buildWebAuthConfig and the addresses that it binds. Flags and
// environment variables of the daemon are not known here.
func (c *Config) startErrors() []startError {
	var errs []startError
	g := &c.Global
	webAddr, pprofAddr := cmp.Or(g.WebAddr, defaultWebAddr), cmp.Or(g.PprofAddr, defaultPprofAddr)
	if g.EnableWeb && g.WebAuthEnabled {
		if g.WebUsername == "" {
			errs = append(errs, startError{"web-username", ErrWebAuthUsername})
		}
		if g.WebPasswordHash == "" {
			errs = append(errs, startError{"web-password-hash", ErrWebAuthPassword})
		}
	}
	webBinds := g.EnableWeb && canListenOn(webAddr)
	if g.EnableWeb && !webBinds {
		errs = append(errs, startError{"web-address", fmt.Errorf("%w: web-address = %s", errListenAddress, webAddr)})
	}
	pprofBinds := g.EnablePprof && canListenOn(pprofAddr)
	if g.EnablePprof && !pprofBinds {
		errs = append(errs, startError{"pprof-address", fmt.Errorf("%w: pprof-address = %s", errListenAddress, pprofAddr)})
	}
	if webBinds && pprofBinds && sharePort(webAddr, pprofAddr) {
		errs = append(errs, startError{"", fmt.Errorf("%w: %s and %s", errSharedPort, webAddr, pprofAddr)})
	}
	return errs
}

// sharePort reports whether a and b, which canListenOn accepts, cannot both be
// bound: they have the same port, and the same address or one that stands for
// all addresses. Only Linux is known to refuse the second case. No host name is
// looked up, because the daemon can run where it has another address: two
// different names, or a name and an address, count as different.
func sharePort(a, b string) bool {
	hostA, portA, errA := splitListenAddr(a)
	hostB, portB, errB := splitListenAddr(b)
	// Port 0 takes any free port.
	if errA != nil || errB != nil || portA != portB || portA == 0 {
		return false
	}
	ipA, ipB := listenIP(hostA), listenIP(hostB)
	// net.Listen binds 0.0.0.0 for IPv6 as well.
	allA, allB := hostA == "" || ipA.IsUnspecified(), hostB == "" || ipB.IsUnspecified()
	switch {
	case allA && allB:
		return true
	case allA || allB:
		return runtime.GOOS == "linux"
	case ipA.IsValid() && ipB.IsValid():
		return ipA == ipB
	default:
		return hostA == hostB
	}
}

// splitListenAddr returns the host and the port number of addr.
func splitListenAddr(addr string) (host string, port int, err error) {
	host, service, err := net.SplitHostPort(addr)
	if err != nil {
		return "", 0, fmt.Errorf("split listen address: %w", err)
	}
	port, err = net.DefaultResolver.LookupPort(context.Background(), "tcp", service)
	if err != nil {
		return "", 0, fmt.Errorf("port of listen address: %w", err)
	}
	return host, port, nil
}

// listenIP returns the address that host stands for without a lookup, or the
// zero Addr for a host name. For localhost that is 127.0.0.1, because net.Listen
// takes the first IPv4 address of a name. The zone stays only where it tells two
// addresses apart: for link-local ones.
func listenIP(host string) netip.Addr {
	if host == "localhost" {
		host = "127.0.0.1"
	}
	ip, err := netip.ParseAddr(host)
	if err != nil {
		return netip.Addr{}
	}
	ip = ip.Unmap()
	if !ip.IsLinkLocalUnicast() {
		ip = ip.WithZone("")
	}
	return ip
}

// canListenOn reports whether addr has the form net.Listen accepts, which
// allows more than the validator, such as an IPv6 address. A host name is not
// looked up: the daemon can run where it is known.
func canListenOn(addr string) bool {
	host, port, err := net.SplitHostPort(addr)
	if err != nil {
		return false
	}
	if strings.Contains(host, ":") {
		if _, err := netip.ParseAddr(host); err != nil {
			return false
		}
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
