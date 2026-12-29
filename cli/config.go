// Copyright (c) 2025-2026 Lufox Digital GmbH
// SPDX-License-Identifier: MIT

package cli

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"maps"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"sort"
	"strings"
	"sync"
	"time"

	defaults "github.com/creasty/defaults"
	ini "gopkg.in/ini.v1"

	"github.com/netresearch/ofelia/config"
	"github.com/netresearch/ofelia/core"
	"github.com/netresearch/ofelia/middlewares"
)

const (
	jobExec       = "job-exec"
	jobRun        = "job-run"
	jobServiceRun = "job-service-run"
	jobLocal      = "job-local"
	jobCompose    = "job-compose"
)

// JobSource indicates where a job configuration originated from.
type JobSource = core.JobSource

// Every job carries one of these so a reload can reconcile the two sources:
// INI wins over labels — an INI job replaces a label-defined job of the same
// name, and a label-defined job is ignored when an INI job already owns that
// name. See reconcileParsedJob.
const (
	// JobSourceINI marks a job parsed from a [job-*] section of an INI file.
	JobSourceINI = core.JobSourceINI
	// JobSourceLabel marks a job built from a container's ofelia.* labels.
	JobSourceLabel = core.JobSourceLabel
)

// Config contains the configuration
type Config struct {
	Global struct {
		middlewares.SaveConfig          `mapstructure:",squash"`
		middlewares.MailConfig          `mapstructure:",squash"`
		middlewares.WebhookGlobalConfig `mapstructure:",squash"`
		LogLevel                        string        `gcfg:"log-level" mapstructure:"log-level" validate:"omitempty,oneof=debug info notice trace warn warning error fatal panic critical"` //nolint:revive
		EnableWeb                       bool          `gcfg:"enable-web" mapstructure:"enable-web" default:"false"`
		WebAddr                         string        `gcfg:"web-address" mapstructure:"web-address" default:":8081"`
		EnableMetrics                   bool          `gcfg:"enable-metrics" mapstructure:"enable-metrics" default:"false"`
		WebAuthEnabled                  bool          `gcfg:"web-auth-enabled" mapstructure:"web-auth-enabled" default:"false"`
		WebUsername                     string        `gcfg:"web-username" mapstructure:"web-username"`
		WebPasswordHash                 string        `gcfg:"web-password-hash" mapstructure:"web-password-hash" json:"-"`
		WebSecretKey                    string        `gcfg:"web-secret-key" mapstructure:"web-secret-key" json:"-"`
		WebTokenExpiry                  int           `gcfg:"web-token-expiry" mapstructure:"web-token-expiry" validate:"gte=1,lte=8760" default:"24"`           //nolint:revive
		WebMaxLoginAttempts             int           `gcfg:"web-max-login-attempts" mapstructure:"web-max-login-attempts" validate:"gte=1,lte=100" default:"5"` //nolint:revive
		WebTrustedProxies               []string      `gcfg:"web-trusted-proxies" mapstructure:"web-trusted-proxies,"`
		EnablePprof                     bool          `gcfg:"enable-pprof" mapstructure:"enable-pprof" default:"false"`
		PprofAddr                       string        `gcfg:"pprof-address" mapstructure:"pprof-address" default:"127.0.0.1:8080"`
		MaxRuntime                      time.Duration `gcfg:"max-runtime" mapstructure:"max-runtime" validate:"gte=0" default:"24h"`
		AllowHostJobsFromLabels         bool          `gcfg:"allow-host-jobs-from-labels" mapstructure:"allow-host-jobs-from-labels" default:"false"` //nolint:revive
		EnableStrictValidation          bool          `gcfg:"enable-strict-validation" mapstructure:"enable-strict-validation" default:"false"`       //nolint:revive
		// DefaultUser sets the default user for exec/run/service jobs when not specified per-job.
		// Set to empty string "" to use the container's default user.
		// Default: "nobody" (secure unprivileged user)
		DefaultUser string `gcfg:"default-user" mapstructure:"default-user" default:"nobody"`
		// NotificationCooldown sets the minimum time between duplicate error notifications.
		// When a job fails with the same error, notifications (email, webhooks) will be
		// suppressed until this cooldown period expires. Set to 0 to disable deduplication.
		// Default: 0 (disabled - all notifications sent)
		NotificationCooldown time.Duration `gcfg:"notification-cooldown" mapstructure:"notification-cooldown" validate:"gte=0" default:"0"`
		// MaxConcurrentJobs is how many jobs run at once, across all jobs of
		// the daemon. A fire that finds every slot taken does not run; it is
		// recorded as a skipped run. A value below 1 is refused with a warning
		// and the default (core.DefaultMaxConcurrentJobs) is kept.
		// INI-only (not exposed via container labels): the limit is shared by
		// every job, so a single container must not decide how many of every
		// other container's jobs run.
		MaxConcurrentJobs int `gcfg:"max-concurrent-jobs" mapstructure:"max-concurrent-jobs" validate:"gte=1" default:"10"`
		// JobExecLabelScope controls how label-defined job-exec job names are
		// scoped to avoid collisions when one daemon watches multiple Compose
		// projects. Values:
		//   - "service" (default): {service}.{job}, falling back to the
		//     container name when no com.docker.compose.service label is set.
		//     This is load-bearing for cross-container depends-on references
		//     (e.g. "database.backup") and so stays the default.
		//   - "container": {container}.{job} — collision-safe across stacks that
		//     reuse a service name (restores the #86/#114 protection).
		//   - "container-service": {container}.{service}.{job} — descriptive and
		//     collision-safe; falls back to {container}.{job} for non-Compose
		//     containers. See https://github.com/lufox-digital/ofelia/issues/734.
		//   - "project-service": {project}.{service}.{job} — tells apart Compose
		//     projects that reuse a service name; replicas of one scaled service
		//     still share the name. A container without both Compose labels is
		//     named as under "service". See
		//     https://github.com/lufox-digital/ofelia/issues/927.
		// INI-only (not exposed via container labels): it is a daemon-wide
		// naming policy and a single container must not redefine how every other
		// container's jobs are named.
		JobExecLabelScope string `gcfg:"job-exec-label-scope" mapstructure:"job-exec-label-scope" validate:"omitempty,oneof=service container container-service project-service" default:"service"` //nolint:revive
	}
	ExecJobs    map[string]*ExecJobConfig    `gcfg:"job-exec" mapstructure:"job-exec,squash"`
	RunJobs     map[string]*RunJobConfig     `gcfg:"job-run" mapstructure:"job-run,squash"`
	ServiceJobs map[string]*RunServiceConfig `gcfg:"job-service-run" mapstructure:"job-service-run,squash"`
	LocalJobs   map[string]*LocalJobConfig   `gcfg:"job-local" mapstructure:"job-local,squash"`
	ComposeJobs map[string]*ComposeJobConfig `gcfg:"job-compose" mapstructure:"job-compose,squash"`
	// ComposeProjects are the registered Compose projects ([compose-project]
	// sections, INI only). Their scheduled jobs are expanded into ComposeJobs.
	ComposeProjects map[string]*ComposeProjectConfig `json:"-" mapstructure:"-"`
	// composeFiles are the Compose and env files of the registered projects;
	// a change to one of them reloads the configuration like an INI change.
	composeFiles []string
	// composeRevisions are the revisions of the loaded projects by
	// registration name; a poll that loads a different revision reloads the
	// configuration, which covers files the registration does not name.
	composeRevisions map[string]string
	// composeRejected names the projects rejected by the last load.
	composeRejected map[string]bool
	// scheduleState says whether a state file can keep the schedule records
	// that missed_fires: one and concurrency: queue need (ADR-005).
	scheduleState scheduleStateMode
	Docker        DockerConfig
	mu            sync.RWMutex // protects job map access
	// disabledUnregistered holds names that were disabled when a reload
	// removed their job and the scheduler rejected the replacement; the next
	// definition that registers under such a name is registered disabled.
	disabledUnregistered map[string]bool
	disabledMu           sync.Mutex
	// refusedChanges holds, per job name, the hash of a changed definition
	// the scheduler refused while the previous definition keeps running.
	refusedChanges map[string]string
	// loadRefusals holds the definitions a reload refused to assemble and
	// reported in the health check, so the report goes when they are fixed
	// or removed. refusedMu guards it too.
	loadRefusals map[loadRefusalKey]struct{}
	refusedMu    sync.Mutex
	configPath   string
	// configLoaded is true for a config built from its file, and false for
	// the fallback boot runs with when the file does not load.
	configLoaded      bool
	configFiles       []string
	configModTime     time.Time
	sh                *core.Scheduler
	dockerHandler     *DockerHandler
	labelErrors       []labelValueError            // the labels whose values do not fit, when they were read last
	unreadable        map[jobKey][]labelValueError // the label jobs with such a value
	labelOwners       map[jobKey]string            // the container that defines each label job
	labelNames        map[string]bool              // the names of all jobs in the labels, as they were read
	noDocker          error                        // why the daemon runs without Docker, or nil; set by connectDocker only
	metricsRecorder   core.MetricsRecorder         // nil when metrics are off
	logger            *slog.Logger
	levelVar          *slog.LevelVar
	notificationDedup *middlewares.NotificationDedup
	// stopDedupCleanup stops the routine that drops expired entries of
	// notificationDedup; nil without a deduplicator.
	stopDedupCleanup func()
	// labelGlobals are the globals of the last read container labels, which
	// a reload of the INI file merges into the new [global] section.
	labelGlobals   map[string]any
	WebhookConfigs *WebhookConfigs
	// removedOptions are the removed options this config was parsed with.
	removedOptions []removedOptionUse
	// loggedINI and loggedLabels are the removed options already logged from
	// the INI file and from container labels.
	loggedINI    removedOptionLog
	loggedLabels removedOptionLog
	// loggedLabelsMu guards loggedLabels: the boot reads labels without c.mu
	// while the first container events are handled.
	loggedLabelsMu sync.Mutex
}

// RLock takes the read lock that guards the job maps, for a reader on
// another goroutine such as the web server; a reload holds it for writing.
func (c *Config) RLock() { c.mu.RLock() }

// RUnlock releases the read lock RLock took.
func (c *Config) RUnlock() { c.mu.RUnlock() }

// NewConfig returns a Config with empty job maps and every `default:` tag
// applied, ready to be populated from an INI file or from container labels. The
// webhook globals are seeded with their defaults and aliased into
// WebhookConfigs.Global, so keys omitted from the [global] section keep those
// defaults and later mutations of Global stay visible to the webhook subsystem.
// No scheduler and no Docker connection exist yet — InitializeApp creates those.
func NewConfig(logger *slog.Logger) *Config {
	c := &Config{
		ExecJobs:        make(map[string]*ExecJobConfig),
		RunJobs:         make(map[string]*RunJobConfig),
		ServiceJobs:     make(map[string]*RunServiceConfig),
		LocalJobs:       make(map[string]*LocalJobConfig),
		ComposeJobs:     make(map[string]*ComposeJobConfig),
		ComposeProjects: make(map[string]*ComposeProjectConfig),
		WebhookConfigs:  NewWebhookConfigs(),
		logger:          logger,
	}

	_ = defaults.Set(c)
	// Seed the embedded WebhookGlobalConfig with the same defaults that
	// NewWebhookConfigs() applied to c.WebhookConfigs.Global. This ensures
	// that keys omitted from the [global] INI section keep their defaults
	// (notably AllowedHosts="*", PresetCacheTTL=24h, PresetCacheDir).
	c.Global.WebhookGlobalConfig = *middlewares.DefaultWebhookGlobalConfig()
	// Alias c.WebhookConfigs.Global into the embedded struct so that
	// mapstructure-decoded values from the [global] INI section become
	// visible to the webhook subsystem without a hand-rolled field-by-field
	// copy. This closes the dual-store gap flagged in #620 for the INI
	// live-reload path: mutating Config.Global automatically refreshes what
	// c.WebhookConfigs.Global / WebhookManager.globalConfig dereference.
	//
	// NOTE: the Docker label sync path builds a scratch parsed Config via
	// newScratchConfig, which mirrors this same alias so mapstructure-decoded
	// label values land in the live WebhookConfigs.Global store too (#641).
	// mergeWebhookConfigs / syncWebhookConfigs then forward the
	// operator-tunable, non-SSRF globals (webhook-webhooks,
	// webhook-preset-cache-ttl) into the live config. The SSRF-sensitive
	// globals (webhook-allowed-hosts and friends) stay INI-only by design —
	// see #486, #640 and the comment above globalLabelAllowList.
	c.WebhookConfigs.Global = &c.Global.WebhookGlobalConfig
	return c
}

// newScratchConfig builds a transient Config used by the Docker label sync
// path. It carries the live config's logger and Global settings (so gating
// flags like AllowHostJobsFromLabels keep applying) and re-establishes the
// same WebhookConfigs.Global pointer alias that NewConfig sets up for the
// live Config — without this, mapstructure decoding into Global.WebhookGlobalConfig
// from container labels would never reach WebhookConfigs.Global, silently
// dropping any future label-forwarded fields (#641, prerequisite for #640).
//
// The scratch instance intentionally allocates fresh job maps via the
// zero-value Config: dockerContainersUpdate / mergeJobsFromDockerContainers
// merge those back into the live config under c.mu. The optional globals get
// storage of their own, because the decoder writes through a non-nil pointer.
func newScratchConfig(c *Config) *Config {
	scratch := &Config{
		logger:         c.logger,
		Global:         c.Global, // value-copy: scratch mutations do not bleed into c
		WebhookConfigs: NewWebhookConfigs(),
	}
	g := &scratch.Global
	g.MailOnlyOnError = clonePointer(g.MailOnlyOnError)
	g.MailOutputInBody = clonePointer(g.MailOutputInBody)
	g.SaveOnlyOnError = clonePointer(g.SaveOnlyOnError)
	g.RestoreHistory = clonePointer(g.RestoreHistory)
	g.DefaultPreset = clonePointer(g.DefaultPreset)
	// Mirror the NewConfig invariant so decodeWithMetadata writes into the
	// embedded WebhookGlobalConfig become visible to the webhook subsystem
	// (which always reads through WebhookConfigs.Global).
	scratch.WebhookConfigs.Global = &scratch.Global.WebhookGlobalConfig
	return scratch
}

// clonePointer returns a pointer to a copy of what p points to, or nil.
func clonePointer[T any](p *T) *T {
	if p == nil {
		return nil
	}
	return new(*p)
}

// resolveConfigFiles returns files matching the given pattern. If no file
// matches, the pattern itself is treated as a literal path. A directory the
// pattern reaches but cannot list is an error, not a partial match: the
// files it holds may be the ones that turn web auth on, so loading the rest
// would start the web UI without a login. filepath.Glob drops that error,
// which is why the pattern is walked here instead.
func resolveConfigFiles(pattern string) ([]string, error) {
	files, err := globConfigPattern(pattern)
	if errors.Is(err, filepath.ErrBadPattern) {
		//nolint:revive // Error message intentionally verbose for UX (actionable troubleshooting hints)
		return nil, fmt.Errorf("invalid glob pattern %q: %w\n  → Check pattern syntax (wildcards: *, ?, [abc])\n  → Example valid patterns: '/etc/ofelia/*.ini', '/etc/ofelia/config-*.ini'\n  → Escape special characters if using literal brackets\n  → Verify directory path exists before the pattern", pattern, err)
	}
	if err != nil {
		//nolint:revive // Error message intentionally verbose for UX (actionable troubleshooting hints)
		return nil, fmt.Errorf("failed to resolve config pattern %q: %w\n  → Check the directories the pattern reaches are readable and enterable: ls -ld <directory>\n  → A config file in a directory that cannot be listed would be skipped silently", pattern, err)
	}
	if len(files) == 0 {
		files = []string{pattern}
	}
	sort.Strings(files)
	return files, nil
}

// globConfigPattern is filepath.Glob with the I/O errors kept: a directory
// that cannot be listed fails the match instead of contributing nothing.
// A path that simply is not there still matches nothing.
func globConfigPattern(pattern string) ([]string, error) {
	if !strings.ContainsAny(pattern, globMeta) {
		return nil, nil
	}
	dir, segments, err := splitGlobPattern(pattern)
	if err != nil {
		return nil, err
	}
	var files []string
	if err := globWalk(dir, segments, false, &files); err != nil {
		return nil, err
	}
	return files, nil
}

// splitGlobPattern splits pattern into the directory the walk starts in and
// the segments below it. Segments are split on os.IsPathSeparator, like
// filepath.Glob, so a Windows pattern may use '/' as well as '\'. On Unix
// only '/' separates, so a backslash keeps escaping the next character.
func splitGlobPattern(pattern string) (string, []string, error) {
	volume := filepath.VolumeName(pattern)
	rest := pattern[len(volume):]
	dir := "."
	if len(rest) > 0 && os.IsPathSeparator(rest[0]) {
		dir = volume + string(filepath.Separator)
		rest = strings.TrimLeftFunc(rest, func(r rune) bool {
			return r == '/' || r == rune(filepath.Separator)
		})
	} else if volume != "" {
		dir = volume
	}

	var segments []string
	for _, segment := range splitPathSegments(rest) {
		if segment == "" || segment == "." {
			continue
		}
		if err := validateGlobSegment(segment); err != nil {
			return "", nil, err
		}
		segments = append(segments, segment)
	}
	return dir, segments, nil
}

// splitPathSegments splits rest at every path separator the operating
// system accepts.
func splitPathSegments(rest string) []string {
	var segments []string
	start := 0
	for i := range len(rest) {
		if os.IsPathSeparator(rest[i]) {
			segments = append(segments, rest[start:i])
			start = i + 1
		}
	}
	return append(segments, rest[start:])
}

// validateGlobSegment reports a malformed glob segment before the walk
// starts, so matching a directory entry cannot fail later.
func validateGlobSegment(segment string) error {
	if !strings.ContainsAny(segment, globMeta) {
		return nil
	}
	if _, err := filepath.Match(segment, ""); err != nil {
		return fmt.Errorf("invalid glob segment %q: %w", segment, err)
	}
	return nil
}

// appendPathSegment joins name onto dir by concatenation, not filepath.Join:
// Join would resolve a ".." in the literal prefix lexically, so
// "missing/../*.ini" would match files the old filepath.Glob never reached
// and "link/../*.ini" could load from a different directory than the
// symlink points into.
func appendPathSegment(dir, name string) string {
	if dir == "." {
		return name
	}
	if last := dir[len(dir)-1]; os.IsPathSeparator(last) || dir == filepath.VolumeName(dir) {
		return dir + name
	}
	return dir + string(filepath.Separator) + name
}

// globWalk matches segments below dir, appending the paths that match.
// afterMeta mirrors filepath.Glob: once a segment has matched by listing a
// directory, every later segment is matched that way too, even a literal
// one, so a directory that cannot be listed hides the files under it from
// the glob — and here that failure is returned instead of dropped.
func globWalk(dir string, segments []string, afterMeta bool, files *[]string) error {
	if len(segments) == 0 {
		*files = append(*files, dir)
		return nil
	}
	segment, rest := segments[0], segments[1:]
	if !afterMeta && !strings.ContainsAny(segment, globMeta) {
		return globWalk(appendPathSegment(dir, segment), rest, false, files)
	}
	return globWalkListed(dir, segment, rest, files)
}

// globWalkListed matches one segment against the entries of dir and walks
// on from each match. A dir that is not there, or is not a directory,
// matches nothing; a dir that cannot be listed is an error.
func globWalkListed(dir, segment string, rest []string, files *[]string) error {
	entries, err := listGlobDir(dir)
	if err != nil || entries == nil {
		return err
	}
	for _, entry := range entries {
		// The segment was validated in splitGlobPattern, so Match
		// cannot report a malformed pattern here.
		if matched, _ := filepath.Match(segment, entry.Name()); matched {
			if err := globWalk(appendPathSegment(dir, entry.Name()), rest, true, files); err != nil {
				return err
			}
		}
	}
	return nil
}

// listGlobDir lists dir for globWalkListed. It returns no entries and no
// error when dir does not exist or is not a directory: such a pattern
// simply matches nothing, and the caller falls back to the literal path.
func listGlobDir(dir string) ([]os.DirEntry, error) {
	info, err := os.Stat(dir)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil, nil
		}
		return nil, fmt.Errorf("cannot check directory %q: %w", dir, err)
	}
	if !info.IsDir() {
		return nil, nil
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil, fmt.Errorf("cannot list directory %q: %w", dir, err)
	}
	return entries, nil
}

// iniLoadOptions is how every INI config is read. A # or ; starts an inline
// comment only after a space, so a value such as the schedule "0 12 * * FRI#3"
// or the command "echo a;echo b" is kept whole, as labels and the web API
// keep it; "key = value # note" still ends at the comment. A tab before the
// # or ; does not start a comment. Read a config with loadINI, which also
// empties a value that is only a comment.
var iniLoadOptions = ini.LoadOptions{AllowShadows: true, InsensitiveKeys: true, SpaceBeforeInlineComment: true}

// loadConfigFile reads one INI config file, parses it into c, reports removed
// options and unknown keys, and updates latest with the file mod-time. Returns
// an error only when the file cannot be read or parsed.
func loadConfigFile(f string, c *Config, logger *slog.Logger, latest *time.Time) error {
	data, err := os.ReadFile(f) // #nosec G304 -- file path from user config flag, not external input
	if err != nil {
		//nolint:revive // Error message intentionally verbose for UX (actionable troubleshooting hints)
		return fmt.Errorf("failed to load config file %q: %w\n  → Check file exists and is readable: ls -l %q\n  → Verify file path is correct\n  → Check file permissions (should be readable)", f, err, f)
	}
	cfg, err := loadINI(data)
	if err != nil {
		//nolint:revive // Error message intentionally verbose for UX (actionable troubleshooting hints)
		return fmt.Errorf("failed to parse config file %q: %w\n  → Check INI syntax is valid\n  → Verify environment variable substitutions resolve correctly", f, err)
	}
	parseRes, parseErr := parseIni(cfg, c)
	if parseErr != nil {
		//nolint:revive // Error message intentionally verbose for UX (actionable troubleshooting hints)
		return fmt.Errorf("failed to parse config file %q: %w\n  → Check INI syntax is valid (sections in [brackets], key=value pairs)\n  → Look for syntax errors near line mentioned in error\n  → Use 'ofelia validate --config=%q' to validate syntax", f, parseErr, f)
	}

	c.reportUnusedKeys(logger, f, parseRes)

	if info, statErr := os.Stat(f); statErr == nil && info.ModTime().After(*latest) {
		*latest = info.ModTime()
	}
	logger.Debug("loaded config file", "file", f)
	return nil
}

// BuildFromFile builds a scheduler using the config from one or multiple files.
// The filename may include glob patterns. When multiple files are matched,
// they are parsed in lexical order and merged.
func BuildFromFile(filename string, logger *slog.Logger) (*Config, error) {
	return buildFromFile(filename, logger, scheduleStateUnchecked)
}

// buildFromFile is BuildFromFile for a caller that knows whether a state file
// is configured; a Compose project that needs one is rejected without it.
func buildFromFile(filename string, logger *slog.Logger, state scheduleStateMode) (*Config, error) {
	return buildFromFileLogging(filename, logger, state, removedOptionLog{})
}

// buildFromFileLogging is buildFromFile for a caller that reads the file more
// than once: it logs a removed option only if it is not in logged, and adds it
// there also when the file does not load.
func buildFromFileLogging(filename string, logger *slog.Logger, state scheduleStateMode, logged removedOptionLog) (*Config, error) {
	c, err := parseConfigFiles(filename, logger, state, logged)
	if err != nil {
		return nil, err
	}

	// Validate the loaded configuration (if enabled)
	if c.Global.EnableStrictValidation {
		validator := config.NewConfigValidator(c)
		if err := validator.Validate(); err != nil {
			//nolint:revive // Error message intentionally verbose for UX (actionable troubleshooting hints)
			return nil, fmt.Errorf("configuration validation failed: %w\n  → Review validation errors above for specific issues\n  → Check job schedules are valid cron expressions\n  → Verify required fields are set for all jobs\n  → Use 'ofelia validate --config=%q' for detailed validation", err, filename)
		}
	}

	return c, nil
}

// parseConfigFiles is buildFromFileLogging without strict validation, for
// ofelia validate, which reports those errors together with others.
func parseConfigFiles(filename string, logger *slog.Logger, state scheduleStateMode, logged removedOptionLog) (*Config, error) {
	files, err := resolveConfigFiles(filename)
	if err != nil {
		return nil, err
	}

	c := NewConfig(logger)
	c.scheduleState = state
	c.loggedINI = logged
	var latest time.Time

	for _, f := range files {
		if err := loadConfigFile(f, c, logger, &latest); err != nil {
			return nil, err
		}
	}
	c.expandComposeProjects()
	// Compose files are watched with the INI files; count their mod times so
	// the first poll does not see them as changed.
	for _, f := range c.composeFiles {
		if info, statErr := os.Stat(f); statErr == nil && info.ModTime().After(latest) {
			latest = info.ModTime()
		}
	}
	c.configPath = filename
	c.configLoaded = true
	c.configFiles = files
	c.configModTime = latest

	return c, nil
}

// reportUnusedKeys logs the keys of a parsed INI config that set nothing:
// removed options, which it also records in c, and unknown keys. filename is
// empty for a config that does not come from a file.
func (c *Config) reportUnusedKeys(logger *slog.Logger, filename string, res *parseResult) {
	removed := res.takeRemovedOptions(filename)
	c.removedOptions = append(c.removedOptions, removed...)
	if c.loggedINI == nil && len(removed) > 0 {
		c.loggedINI = removedOptionLog{}
	}
	logRemovedOptions(logger, c.loggedINI.unseen(removed))
	logUnknownKeyWarnings(logger, filename, res)
}

// logUnknownKeyWarnings logs warnings for unknown configuration keys
func logUnknownKeyWarnings(logger *slog.Logger, filename string, res *parseResult) {
	if res == nil {
		return
	}

	if len(res.unknownGlobal) > 0 {
		logSectionUnknownKeyWarnings(logger, "global", res.unknownGlobal, globalKnownKeys(), filename)
	}
	if len(res.unknownDocker) > 0 {
		logSectionUnknownKeyWarnings(logger, "docker", res.unknownDocker, dockerKnownKeys(), filename)
	}

	// Log warnings for unknown keys in job sections
	logJobUnknownKeyWarnings(logger, res.unknownJobs, filename)
}

// logSectionUnknownKeyWarnings emits a "Unknown configuration key … in [section]"
// warning for each key, with a "did you mean?" suggestion when a close match is
// found in knownKeys. Used by [global] and [docker] sections so the suggestion
// behavior is at parity with the job-section path (issue #678).
func logSectionUnknownKeyWarnings(logger *slog.Logger, section string, unknownKeys, knownKeys []string, filename string) {
	for _, key := range unknownKeys {
		key, suggestion := describeUnknownKey(key, knownKeys)
		var msg string
		switch {
		case suggestion != "" && filename != "":
			msg = fmt.Sprintf("Unknown configuration key '%s' in [%s] section of %s (did you mean '%s'?)",
				key, section, filename, suggestion)
		case suggestion != "":
			msg = fmt.Sprintf("Unknown configuration key '%s' in [%s] section (did you mean '%s'?)", key, section, suggestion)
		case filename != "":
			msg = fmt.Sprintf("Unknown configuration key '%s' in [%s] section of %s (typo?)", key, section, filename)
		default:
			msg = fmt.Sprintf("Unknown configuration key '%s' in [%s] section (typo?)", key, section)
		}
		// Drop the "file" structured attr for string-based configs (filename
		// is empty) so JSON logs don't carry a noisy file="" field for the
		// BuildFromString path.
		if filename != "" {
			logger.Warn(msg, "key", key, "file", filename)
		} else {
			logger.Warn(msg, "key", key)
		}
	}
}

// describeUnknownKey returns how to show an unknown key in the log, and the
// known key it resembles, or "". A key with white space in it is usually a line
// without its "=", and the text after the white space is the value, which can be
// a secret. Of such a key only a known key that it starts with is shown.
func describeUnknownKey(key string, knownKeys []string) (shown, suggestion string) {
	words := strings.Fields(key)
	if len(words) < 2 {
		return key, findClosestMatch(key, knownKeys)
	}
	if known := findClosestMatch(words[0], knownKeys); known != "" {
		return known + " (rest hidden)", ""
	}
	return "(hidden, contains white space)", ""
}

// globalKnownKeys returns the list of valid mapstructure keys for the [global]
// INI section. Derived from Config{}.Global so the suggestion list cannot
// drift from the actual decoded struct.
func globalKnownKeys() []string {
	return extractMapstructureKeys(Config{}.Global)
}

// dockerKnownKeys returns the list of valid mapstructure keys for the [docker]
// INI section. Derived from DockerConfig{} so the suggestion list cannot drift
// from the actual decoded struct.
func dockerKnownKeys() []string {
	return extractMapstructureKeys(DockerConfig{})
}

// jobUnknownKeyMessage builds the warning text for a single unknown key in a job
// section. The shape is identical to logSectionUnknownKeyWarnings but includes
// the job name in the section label.
func jobUnknownKeyMessage(key, jobType, jobName, filename, suggestion string) string {
	switch {
	case suggestion != "" && filename != "":
		return fmt.Sprintf("Unknown configuration key '%s' in [%s \"%s\"] of %s (did you mean '%s'?)",
			key, jobType, jobName, filename, suggestion)
	case suggestion != "":
		return fmt.Sprintf("Unknown configuration key '%s' in [%s \"%s\"] (did you mean '%s'?)",
			key, jobType, jobName, suggestion)
	case filename != "":
		return fmt.Sprintf("Unknown configuration key '%s' in [%s \"%s\"] of %s (typo?)",
			key, jobType, jobName, filename)
	default:
		return fmt.Sprintf("Unknown configuration key '%s' in [%s \"%s\"] (typo?)",
			key, jobType, jobName)
	}
}

// logJobUnknownKeyWarnings logs warnings for unknown keys in job sections with
// "did you mean?" suggestions. If filename is non-empty, it is included in the message.
func logJobUnknownKeyWarnings(logger *slog.Logger, unknownJobs []jobUnknownKeys, filename string) {
	for _, job := range unknownJobs {
		knownKeys := getKnownKeysForJobType(job.JobType)
		for _, key := range job.UnknownKeys {
			key, suggestion := describeUnknownKey(key, knownKeys)
			logger.Warn(jobUnknownKeyMessage(key, job.JobType, job.JobName, filename, suggestion))
		}
	}
}

// getKnownKeysForJobType returns the list of valid configuration keys for a given job type.
// It extracts all mapstructure keys from the corresponding job config struct.
func getKnownKeysForJobType(jobType string) []string {
	switch jobType {
	case jobExec:
		return extractMapstructureKeys(ExecJobConfig{})
	case jobRun:
		return extractMapstructureKeys(RunJobConfig{})
	case jobServiceRun:
		return extractMapstructureKeys(RunServiceConfig{})
	case jobLocal:
		return extractMapstructureKeys(LocalJobConfig{})
	case jobCompose:
		return extractMapstructureKeys(ComposeJobConfig{})
	case composeProjectSection:
		return extractMapstructureKeys(ComposeProjectConfig{})
	default:
		return nil
	}
}

// newDockerHandler allows overriding Docker handler creation (e.g., for testing)
var newDockerHandler = NewDockerHandler

// BuildFromString is the in-memory counterpart of BuildFromFile: it parses
// configStr as INI, reports removed options and unknown keys and, when strict
// validation is enabled, rejects an invalid configuration.
// Jobs parsed here are marked JobSourceINI. It neither talks to Docker nor
// creates a scheduler — call InitializeApp on the result for that.
func BuildFromString(configStr string, logger *slog.Logger) (*Config, error) {
	c := NewConfig(logger)
	cfg, err := loadINI([]byte(configStr))
	if err != nil {
		return nil, fmt.Errorf("load ini from string: %w", err)
	}
	parseRes, parseErr := parseIni(cfg, c)
	if parseErr != nil {
		return nil, fmt.Errorf("parse ini from string: %w", parseErr)
	}
	c.expandComposeProjects()

	c.reportUnusedKeys(logger, "", parseRes)

	// Validate the loaded configuration (if enabled)
	if c.Global.EnableStrictValidation {
		validator := config.NewConfigValidator(c)
		if err := validator.Validate(); err != nil {
			return nil, fmt.Errorf("configuration validation failed: %w", err)
		}
	}

	return c, nil
}

// InitializeApp turns a parsed Config into a runnable daemon: it creates the
// scheduler, sets up notification deduplication, connects to Docker and merges
// the label-defined jobs (or runs without it, see connectDocker), initializes the webhook manager once both sources are
// known, then attaches the middlewares and registers every job. Returns an
// error when a needed Docker connection or the webhook manager cannot be set up.
// Call this only once at app init.
func (c *Config) InitializeApp() error {
	c.sh = core.NewSchedulerWithOptions(c.logger, c.metricsRecorder, 0)

	// Initialize notification deduplication if cooldown is set
	c.initNotificationDedup()

	// Init Docker and merge labels BEFORE webhook manager, so label-defined
	// webhooks are collected into WebhookConfigs before InitManager runs.
	if err := c.connectDocker(); err != nil {
		return err
	}

	// Initialize webhook manager after all sources (INI + labels) are collected
	if c.WebhookConfigs.inUse() {
		if err := c.initWebhookManager(); err != nil {
			return fmt.Errorf("initialize webhook manager: %w", err)
		}
		c.logger.Info("Webhook notification system initialized", "count", len(c.WebhookConfigs.Webhooks))
	}

	c.buildSchedulerMiddlewares(c.sh)
	c.registerAllJobs()
	return nil
}

// initNotificationDedup initializes the deduplicator and injects it into middleware configs
func (c *Config) initNotificationDedup() {
	if c.Global.NotificationCooldown <= 0 {
		return // Dedup disabled
	}

	if c.stopDedupCleanup != nil {
		c.stopDedupCleanup()
	}
	c.notificationDedup = middlewares.NewNotificationDedup(c.Global.NotificationCooldown)
	// An entry is of no use after the cooldown; a shorter interval than a
	// minute would only cost time.
	c.stopDedupCleanup = c.notificationDedup.StartCleanupRoutine(max(c.Global.NotificationCooldown, time.Minute))
	middlewares.InitNotificationDedup(c.Global.NotificationCooldown)

	// Inject dedup into global middleware configs
	c.Global.MailConfig.Dedup = c.notificationDedup
	if wm := c.getWebhookManager(); wm != nil {
		wm.SetDedup(c.notificationDedup)
	}

	c.logger.Info(fmt.Sprintf("Notification deduplication enabled with cooldown: %s", c.Global.NotificationCooldown))
}

// getWebhookManager returns the webhook manager if initialized, nil otherwise
func (c *Config) getWebhookManager() *middlewares.WebhookManager {
	if c.WebhookConfigs != nil {
		return c.WebhookConfigs.Manager
	}
	return nil
}

// initWebhookManager builds the webhook manager from the current webhooks and
// gives it the deduplicator of notification-cooldown.
func (c *Config) initWebhookManager() error {
	if err := c.WebhookConfigs.InitManager(); err != nil {
		return err
	}
	c.WebhookConfigs.Manager.SetDedup(c.notificationDedup)
	return nil
}

// refreshWebhookManager re-initializes the webhook manager so that
// snapshotted state (URL validator wired up via SetGlobalSecurityConfig, preset
// loader) picks up new values from the embedded WebhookGlobalConfig. The data
// store itself is already live thanks to the c.WebhookConfigs.Global pointer
// alias set up in NewConfig() (#620). A daemon that started without a webhook
// gets its manager here when a reload adds the first one; without any webhook,
// defined or named in webhook-webhooks, there is nothing to do.
func (c *Config) refreshWebhookManager() {
	if c.getWebhookManager() == nil && !c.WebhookConfigs.inUse() {
		return
	}
	if err := c.initWebhookManager(); err != nil {
		c.logger.Error("Failed to re-initialize webhook manager during live-reload", "error", err)
	}
}

// mergeReloadedWebhookSections copies new and changed [webhook "name"] sections
// from the reloaded INI's parsed config into the live config, also over a
// label-defined webhook of the same name, as at boot. Returns true when it
// copied one, so the caller re-initializes the webhook manager and rebuilds
// the middlewares. A changed section that cannot be built does not replace the
// previous one of the file: the jobs would lose that notification. It does replace
// a label-defined webhook, as the INI file has precedence. A section that is gone from the file stays registered until
// a restart: a rename is a separate add. See #640.
func (c *Config) mergeReloadedWebhookSections(parsed *Config) bool {
	if parsed == nil || parsed.WebhookConfigs == nil {
		return false
	}
	if c.WebhookConfigs == nil {
		c.WebhookConfigs = NewWebhookConfigs()
	}
	if c.WebhookConfigs.iniWebhookNames == nil {
		c.WebhookConfigs.iniWebhookNames = make(map[string]struct{})
	}
	// A manager of its own, because a build checks the URL of a remote preset
	// against the global settings of the last manager created.
	probe := sync.OnceValue(func() *middlewares.WebhookManager {
		return middlewares.NewWebhookManager(c.WebhookConfigs.Global)
	})
	merged := false
	for name, wh := range parsed.WebhookConfigs.Webhooks {
		_, isINI := c.WebhookConfigs.iniWebhookNames[name]
		existing, exists := c.WebhookConfigs.Webhooks[name]
		if exists && isINI && !webhookConfigChanged(existing, wh) {
			continue
		}
		if isINI && exists {
			if err := checkWebhook(probe(), wh); err != nil {
				c.logger.Error("changed webhook cannot be built, the previous definition stays in use until a later reload",
					"webhook", name, "error", err)
				continue
			}
		}
		c.WebhookConfigs.Webhooks[name] = wh
		c.WebhookConfigs.iniWebhookNames[name] = struct{}{}
		merged = true
	}
	return merged
}

func (c *Config) initDockerHandler() error {
	var err error
	c.dockerHandler, err = newDockerHandler(context.Background(), c, c.logger, &c.Docker, nil)
	return err
}

func (c *Config) mergeJobsFromDockerContainers() {
	dockerContainers, err := c.dockerHandler.GetDockerContainers()
	if err != nil {
		return
	}
	// The handler already watches the containers, and reads their labels too.
	c.mu.Lock()
	defer c.mu.Unlock()
	parsed, ok := c.readLabels(dockerContainers)
	if !ok {
		return
	}
	c.reportLabelErrors(parsed)
	c.labelOwners = parsed.labelOwners

	mergeJobs(c, c.ExecJobs, parsed.ExecJobs, "exec")
	mergeJobs(c, c.RunJobs, parsed.RunJobs, "run")
	mergeJobs(c, c.LocalJobs, parsed.LocalJobs, "local")
	mergeJobs(c, c.ComposeJobs, parsed.ComposeJobs, "compose")
	mergeJobs(c, c.ServiceJobs, parsed.ServiceJobs, "service")

	// Merge webhook configs from labels (INI takes precedence)
	mergeWebhookConfigs(c, parsed.WebhookConfigs)

	// Forward every other allow-listed global key (Mail, Save,
	// log-level, max-runtime, notification-cooldown, enable-strict-validation)
	// from the label-decoded scratch into the live c.Global. Boot path runs
	// before registerAllJobs, so subsequent mergeNotificationDefaults() calls
	// will inherit fresh values for every job. See #652 (sibling fix to #650).
	//
	// Snapshot LogLevel + NotificationCooldown BEFORE the merge: the daemon
	// already called ApplyLogLevel and the upcoming InitializeApp body called
	// initNotificationDedup with the INI-only values. If a label sets either,
	// we must re-run the corresponding side effect here so the daemon doesn't
	// silently ignore label-supplied values for the entire process — same
	// shape as the headline #652 regression but for the process-wide knobs
	// rather than per-job middleware fields.
	prevLogLevel := c.Global.LogLevel
	prevCooldown := c.Global.NotificationCooldown
	_ = c.applyAllowListedGlobals(parsed)
	c.labelGlobals = parsed.labelGlobals
	c.refreshRuntimeKnobsAfterGlobalMerge(prevLogLevel, prevCooldown)
}

// mergeJobs copies jobs from src into dst while respecting INI precedence.
func mergeJobs[T jobConfig](c *Config, dst map[string]T, src map[string]T, kind string) {
	for name, j := range src {
		if existing, ok := dst[name]; ok && existing.GetJobSource() == JobSourceINI {
			c.logger.Warn(fmt.Sprintf("ignoring label-defined %s job %q because an INI job with the same name exists", kind, name))
			continue
		}
		dst[name] = j
	}
}

// registerJob hands a job to the scheduler and reports whether it was
// accepted.
//
// A rejection means the job will never run — an unparsable schedule, a
// duplicate name — so it is logged at error level and named. It used to be
// discarded with `_ =`, leaving only the scheduler's own warning behind while
// startup continued and the job count still included it.
func (c *Config) registerJob(name string, j core.Job) bool {
	return c.registerJobAs(name, j, false)
}

// registerJobAs is registerJob with the choice to register the job disabled,
// used when a reload replaces a disabled job. Its cron entry is then added
// paused, so it cannot start before the pause, not even for run-on-startup.
// If the scheduler rejects a disabled job, the name is remembered, so that
// the corrected definition of the next reload is registered disabled too.
func (c *Config) registerJobAs(name string, j core.Job, disabled bool) bool {
	add := c.sh.AddJob
	if disabled {
		add = c.sh.AddJobDisabled
	}
	if err := add(j); err != nil {
		c.logger.Error("job will not run: the scheduler rejected it",
			"job", name, "error", err)
		if disabled {
			c.rememberDisabledUnregistered(name)
		}
		return false
	}
	c.forgetDisabledName(name)
	return true
}

// loadRefusalKey names a definition of one job kind and source that a reload
// refused to assemble.
type loadRefusalKey struct {
	kind   string
	source JobSource
	name   string
}

// reportLoadRefusals wraps prep so that a definition it refuses is reported
// in the health check, as boot reports it, unless a job from the state file
// or the web API runs under the name. A definition it accepts drops an
// earlier report of the same definition.
func reportLoadRefusals[J jobConfig](c *Config, prep func(string, J) error, kind string, source JobSource) func(string, J) error {
	return func(name string, j J) error {
		key := loadRefusalKey{kind: kind, source: source, name: name}
		err := prep(name, j)
		report := err != nil && !c.heldByAPIJob(name)
		c.refusedMu.Lock()
		_, had := c.loadRefusals[key]
		delete(c.loadRefusals, key)
		if report {
			if c.loadRefusals == nil {
				c.loadRefusals = make(map[loadRefusalKey]struct{})
			}
			c.loadRefusals[key] = struct{}{}
		}
		refusedElsewhere := c.loadRefusedLocked(name)
		c.refusedMu.Unlock()
		switch {
		case report:
			c.sh.RecordRefusal(name, err)
		// Only a running job settles the report here; a new job settles it
		// when the scheduler accepts or refuses it.
		case err == nil && had && !refusedElsewhere && c.sh.GetAnyJob(name) != nil:
			c.sh.DiscardRefusal(name)
		}
		return err
	}
}

// dropLoadRefusalsNotIn drops the reports of refused definitions of kind and
// source that the configuration no longer has.
func (c *Config) dropLoadRefusalsNotIn(kind string, source JobSource, defined func(string) bool) {
	c.refusedMu.Lock()
	var gone []string
	for key := range c.loadRefusals {
		if key.kind == kind && key.source == source && !defined(key.name) {
			gone = append(gone, key.name)
			delete(c.loadRefusals, key)
		}
	}
	// The scheduler keeps one report per name: a definition of another kind
	// or source that is still refused keeps it.
	gone = slices.DeleteFunc(gone, c.loadRefusedLocked)
	c.refusedMu.Unlock()
	for _, name := range gone {
		c.sh.DiscardRefusal(name)
	}
}

// forgetLoadRefusals drops the reports of the refused definitions of name. The
// caller settles the report that the scheduler keeps for the name.
func (c *Config) forgetLoadRefusals(name string) {
	c.refusedMu.Lock()
	defer c.refusedMu.Unlock()
	maps.DeleteFunc(c.loadRefusals, func(key loadRefusalKey, _ struct{}) bool { return key.name == name })
}

// loadRefusedLocked reports whether a refused definition of any kind or
// source is called name. The caller holds refusedMu.
func (c *Config) loadRefusedLocked(name string) bool {
	for key := range c.loadRefusals {
		if key.name == name {
			return true
		}
	}
	return false
}

// msgJobConfigError is logged for a job whose definition does not assemble or
// validate.
const msgJobConfigError = "Job configuration error"

// rememberDisabledUnregistered remembers name as disabled for when a job of
// that name is registered later, such as a job the scheduler did not accept.
func (c *Config) rememberDisabledUnregistered(name string) {
	c.disabledMu.Lock()
	defer c.disabledMu.Unlock()
	if c.disabledUnregistered == nil {
		c.disabledUnregistered = make(map[string]bool)
	}
	c.disabledUnregistered[name] = true
}

// rememberRefusedChange records that the scheduler refused the definition
// with hash newHash for the running job name, and reports whether that
// definition is new, i.e. not refused on an earlier reload already.
func (c *Config) rememberRefusedChange(name, newHash string) bool {
	c.refusedMu.Lock()
	defer c.refusedMu.Unlock()
	if c.refusedChanges[name] == newHash {
		return false
	}
	if c.refusedChanges == nil {
		c.refusedChanges = make(map[string]string)
	}
	c.refusedChanges[name] = newHash
	return true
}

// reportRefusedChange logs that the scheduler refused the definition with hash
// newHash that was to replace oldJob. A label reload runs on every container
// event; the same refused definition is logged once.
func (c *Config) reportRefusedChange(name, newHash string, oldJob core.Job, err error) {
	if !c.rememberRefusedChange(name, newHash) {
		return
	}
	msg := "the changed job is refused; the previous definition keeps running"
	if c.sh.GetAnyJob(name) != oldJob {
		msg = "the changed job is refused; nothing runs under its name"
	}
	c.logger.Error(msg, "job", name, "error", err)
}

// forgetRefusedChange drops the refused change of name and reports whether
// there was one.
func (c *Config) forgetRefusedChange(name string) bool {
	c.refusedMu.Lock()
	defer c.refusedMu.Unlock()
	_, ok := c.refusedChanges[name]
	delete(c.refusedChanges, name)
	return ok
}

// RegisterConfiguredJob registers the INI or label job called name when no
// job holds that name, for example after the API job that had taken the name
// was deleted. Such a job stays in the config unregistered while the API job
// runs, and an unchanged definition is not registered again by a reload.
// disabled carries the pause of the job that held the name: the persisted
// pause is kept by name and applies to the configured job after a restart.
func (c *Config) RegisterConfiguredJob(name string, disabled bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.sh == nil || c.sh.GetAnyJob(name) != nil {
		return
	}
	disabled = disabled || c.wasDisabled(name)
	// The order of registerAllJobs, so a name defined by two kinds gets the
	// job boot would have registered.
	_ = registerConfigured(c, c.ExecJobs, name, disabled) ||
		registerConfigured(c, c.RunJobs, name, disabled) ||
		registerConfigured(c, c.LocalJobs, name, disabled) ||
		registerConfigured(c, c.ServiceJobs, name, disabled) ||
		registerConfigured(c, c.ComposeJobs, name, disabled)
}

// registerConfigured registers the job called name from m and reports
// whether it did. A job that does not validate, which boot rejected, stays
// unregistered, and the next job kind is tried, as boot does.
func registerConfigured[J jobConfig](c *Config, m map[string]J, name string, disabled bool) bool {
	j, ok := m[name]
	if !ok {
		return false
	}
	if v, ok := any(j).(interface{ Validate() error }); ok {
		if err := v.Validate(); err != nil {
			c.logger.Error(msgJobConfigError, "job", name, "error", err)
			c.sh.RecordRefusal(name, err)
			// The pause must hold when the job is fixed and registered.
			if disabled {
				c.rememberDisabledUnregistered(name)
			}
			return false
		}
	}
	j.buildMiddlewares(c.logger, c.getWebhookManager())
	return c.registerJobAs(name, j, disabled)
}

// heldByAPIJob reports whether a job that does not come from the INI file or
// from labels, such as a job from the state file or the web API, holds name.
func (c *Config) heldByAPIJob(name string) bool {
	holder := c.sh.GetAnyJob(name)
	if holder == nil {
		return false
	}
	if s, ok := holder.(interface{ GetJobSource() JobSource }); ok {
		src := s.GetJobSource()
		return src != JobSourceINI && src != JobSourceLabel
	}
	return true
}

// applyMaxConcurrentJobs hands [global] max-concurrent-jobs to the scheduler.
// A value below 1 would let no job run, so it is refused with a warning and the
// default is kept. The scheduler is only resized when the limit changes: a
// resize while jobs run lets them finish under the previous limit.
func (c *Config) applyMaxConcurrentJobs() {
	limit := c.Global.MaxConcurrentJobs
	if limit < 1 {
		c.logger.Warn(fmt.Sprintf("[global] max-concurrent-jobs = %d is refused: it must be at least 1; using %d",
			limit, core.DefaultMaxConcurrentJobs))
		limit = core.DefaultMaxConcurrentJobs
	}
	if c.sh.MaxConcurrentJobs() != limit {
		c.sh.SetMaxConcurrentJobs(limit)
	}
}

// registerAllJobs materializes every configured job and hands it to the
// scheduler. The kinds are processed in the order below; within a kind
// the order is Go's map iteration order, i.e. unspecified — nothing here
// depends on it.
//
// The five loops stay in one function on purpose. Their prologues really
// do differ (only the Docker-backed kinds take a provider and initialize
// runtime fields; only compose jobs drop an exec-mode max-runtime),
// and the config types embed different core jobs, so splitting them into
// five methods only relocates the similarity into five signatures. What
// they genuinely share is the tail, and that now lives in finishJob.
func (c *Config) registerAllJobs() {
	// Jobs without a max-runtime of their own read this at run time.
	c.sh.SetGlobalMaxRuntime(c.Global.MaxRuntime)
	c.applyMaxConcurrentJobs()
	rejected := 0

	wm := c.getWebhookManager()

	for name, j := range c.ExecJobs {
		rejected += c.finishJob(name, j, wm)
	}
	for name, j := range c.RunJobs {
		rejected += c.finishJob(name, j, wm)
	}
	for name, j := range c.LocalJobs {
		rejected += c.finishJob(name, j, wm)
	}
	for name, j := range c.ServiceJobs {
		rejected += c.finishJob(name, j, wm)
	}
	for name, j := range c.ComposeJobs {
		rejected += c.finishJob(name, j, wm)
	}

	// One line an operator can act on. Without it the only trace of a rejected
	// job is a message among the startup noise, while the daemon reports
	// itself healthy.
	if rejected > 0 {
		c.logger.Error("some jobs were not scheduled and will never run",
			"rejected", rejected, "scheduled", registeredJobCount(c.sh))
	}
}

// finishJob assembles a job (see assembleJob), builds its middleware chain,
// registers it, and reports 1 when assembly rejected the job or the scheduler
// refused it, so callers can accumulate without a branch of their own.
func (c *Config) finishJob(name string, j jobConfig, wm *middlewares.WebhookManager) int {
	if err := c.assembleJob(name, j); err != nil {
		c.logger.Error(msgJobConfigError, "job", name, "error", err)
		// A job of another kind may already run under the name.
		if c.sh.GetAnyJob(name) == nil {
			c.sh.RecordRefusal(name, err)
		}
		return 1
	}
	j.buildMiddlewares(c.logger, wm)
	if c.registerJob(name, j) {
		return 0
	}
	return 1
}

func (c *Config) injectDedup(mail *middlewares.MailConfig) {
	if c.notificationDedup == nil {
		return
	}
	mail.Dedup = c.notificationDedup
}

// mergeNotificationDefaults copies global notification settings to job-level configs
// when the job-level field has its zero value. This allows partial overrides where
// a job can specify only `mail-only-on-error: true` while inheriting SMTP settings.
func (c *Config) mergeNotificationDefaults(mail *middlewares.MailConfig, save *middlewares.SaveConfig) {
	c.mergeMailDefaults(mail)
	c.mergeSaveDefaults(save)
}

// mergeMailDefaults copies global Mail settings to job config where job has zero values
func (c *Config) mergeMailDefaults(job *middlewares.MailConfig) {
	global := &c.Global.MailConfig
	if job.SMTPHost == "" {
		job.SMTPHost = global.SMTPHost
	}
	if job.SMTPPort == 0 {
		job.SMTPPort = global.SMTPPort
	}
	if job.SMTPUser == "" {
		job.SMTPUser = global.SMTPUser
	}
	if job.SMTPPassword == "" {
		job.SMTPPassword = global.SMTPPassword
	}
	// SMTPTLSSkipVerify is a bool field with inherent Go limitation:
	// We cannot distinguish "not explicitly set" (zero value) from "explicitly set to false".
	// Inheritance behavior:
	//   - Global=true,  Job=false  → Job gets true  (inherits global's insecure setting)
	//   - Global=false, Job=false  → Job stays false (secure default, no change needed)
	//   - Global=true,  Job=true   → Job stays true  (already insecure)
	//   - Global=false, Job=true   → Job stays true  (job explicitly set insecure - CANNOT override)
	// The last case means a job CANNOT be forced to use TLS verification if it was
	// explicitly configured with smtp-tls-skip-verify=true. This is acceptable since
	// per-job security settings should be explicit, not silently inherited.
	if global.SMTPTLSSkipVerify && !job.SMTPTLSSkipVerify {
		job.SMTPTLSSkipVerify = global.SMTPTLSSkipVerify
	}
	// SMTPTLSPolicy inherits when the job didn't explicitly set it. The
	// empty string is the documented "use default (mandatory)" sentinel,
	// so this preserves operator intent: a job that omits the key inherits
	// from [global], a job that explicitly sets it (including to "none"
	// for a test fixture) keeps that value. See #653.
	if job.SMTPTLSPolicy == "" {
		job.SMTPTLSPolicy = global.SMTPTLSPolicy
	}
	if job.EmailTo == "" {
		job.EmailTo = global.EmailTo
	}
	if job.EmailFrom == "" {
		job.EmailFrom = global.EmailFrom
	}
	if job.EmailSubject == "" {
		job.EmailSubject = global.EmailSubject
	}
	// MailOnlyOnError: inherit from global only when the job didn't explicitly set it (nil).
	if job.MailOnlyOnError == nil && global.MailOnlyOnError != nil {
		job.MailOnlyOnError = new(*global.MailOnlyOnError)
	}
	// MailOutputInBody: same nil-means-unset rule, so a job can set 0 to keep
	// attachments while the global puts output in the body.
	if job.MailOutputInBody == nil && global.MailOutputInBody != nil {
		job.MailOutputInBody = new(*global.MailOutputInBody)
	}
}

// mergeSaveDefaults copies global Save settings to job config where job has zero values
func (c *Config) mergeSaveDefaults(job *middlewares.SaveConfig) {
	global := &c.Global.SaveConfig
	if job.SaveFolder == "" {
		job.SaveFolder = global.SaveFolder
	}
	// SaveOnlyOnError: inherit from global only when the job didn't explicitly set it (nil).
	if job.SaveOnlyOnError == nil && global.SaveOnlyOnError != nil {
		job.SaveOnlyOnError = new(*global.SaveOnlyOnError)
	}
	if job.SaveMode == "" {
		job.SaveMode = global.SaveMode
	}
	if job.SaveFolderMode == "" {
		job.SaveFolderMode = global.SaveFolderMode
	}
}

// UserContainerDefault is the sentinel value that explicitly requests the container's default user,
// overriding any global default-user setting.
const UserContainerDefault = "default"

// applyDefaultUser sets the job's User field to the global default if not explicitly configured.
// This allows per-job override while respecting the global default-user setting.
// The sentinel "default" (UserContainerDefault) explicitly requests the
// container's default user (empty string) and is honored whether it originates
// from the per-job value or from the global default-user setting — the two
// checks are deliberately separate (not else-if) so that
// `[global] default-user = default` resolves to the container default, matching
// the documented per-job behavior.
func (c *Config) applyDefaultUser(user *string) {
	if *user == "" {
		*user = c.Global.DefaultUser
	}
	if *user == UserContainerDefault {
		*user = "" // Use container's default user
	}
}

func (c *Config) buildSchedulerMiddlewares(sh *core.Scheduler) {
	sh.Use(middlewares.NewSave(&c.Global.SaveConfig))
	sh.Use(middlewares.NewMail(&c.Global.MailConfig))

	// Note: global webhooks are intentionally NOT attached to the scheduler
	// chain. core.Scheduler.AddJobWithTags() calls j.Use(s.Middlewares()...)
	// to propagate scheduler middlewares to each job, and
	// core.middlewareContainer.Use() would dedup the scheduler's
	// *WebhookMiddleware against the per-job one (same type), silently
	// dropping every global webhook. Instead, attachJobWebhookMiddlewares
	// merges the global names into each job's webhook list at attach time
	// so a single per-job composite carries both sets. See #670.
}

// attachJobWebhookMiddlewares resolves the union of global + per-job webhook
// names to middlewares and attaches them through use, wrapped in a single
// middlewares.NewWebhookMiddleware composite. Wrapping is required because
// core.middlewareContainer.Use() deduplicates by reflect type — adding
// individual *middlewares.Webhook instances would lose every webhook past
// the first. A webhook that cannot be resolved (unknown name, preset load,
// missing required variable) is logged and left out; the others are attached.
// Without a manager no webhook is defined, and every name is unknown.
//
// jobName is used only in the error log so operators can locate the offending
// job from a multi-job daemon.
//
// See https://github.com/lufox-digital/ofelia/issues/670.
func attachJobWebhookMiddlewares(
	logger *slog.Logger,
	jobName string,
	wm *middlewares.WebhookManager,
	perJobNames []string,
	use func(...core.Middleware),
) {
	names := perJobNames
	if wm == nil {
		wm = &middlewares.WebhookManager{}
	} else {
		names = unionWebhookNames(wm.GlobalWebhookNames(), perJobNames)
	}
	if len(names) == 0 {
		return
	}
	if logger == nil {
		logger = slog.Default()
	}
	var mws []core.Middleware
	for _, name := range names {
		mw, err := wm.GetMiddlewares([]string{name})
		if err != nil {
			const msg = "webhook middleware attach failed; this webhook is " +
				"disabled for this job until config changes trigger a rebuild " +
				"(or daemon restart). enable log-level=debug for resolution details."
			logger.Error(msg, "job", jobName, "webhook", name, "error", err)
			continue
		}
		mws = append(mws, mw...)
	}
	if composite := middlewares.NewWebhookMiddleware(mws); composite != nil {
		use(composite)
	}
}

// unionWebhookNames returns the deduplicated union of global and per-job
// webhook names, in global-first order. Duplicates (where a per-job entry
// names a webhook already in the global list) are silently dropped so each
// webhook resolves and fires exactly once per execution.
func unionWebhookNames(global, perJob []string) []string {
	if len(global) == 0 {
		return perJob
	}
	if len(perJob) == 0 {
		return global
	}
	seen := make(map[string]struct{}, len(global)+len(perJob))
	out := make([]string, 0, len(global)+len(perJob))
	for _, n := range global {
		if _, dup := seen[n]; dup {
			continue
		}
		seen[n] = struct{}{}
		out = append(out, n)
	}
	for _, n := range perJob {
		if _, dup := seen[n]; dup {
			continue
		}
		seen[n] = struct{}{}
		out = append(out, n)
	}
	return out
}

// jobConfig is implemented by all job configuration types that can be
// scheduled. It allows handling job maps in a generic way.
//
// The logger parameter on buildMiddlewares is used for webhook-attachment
// error logging so it reaches the daemon's configured handler/level rather
// than slog.Default(); nil falls back to slog.Default() for tests that don't
// care about log capture.
//
// buildMiddlewares replaces the chain of the job in one step, because a run may
// read it: the job's own middlewares, then the scheduler's, which registering
// the job adds and only a job that is registered already needs here.
type jobConfig interface {
	core.Job
	buildMiddlewares(logger *slog.Logger, wm *middlewares.WebhookManager, scheduler ...core.Middleware)
	webhookConfig() *JobWebhookConfig
	Hash() (string, error)
	GetJobSource() JobSource
	SetJobSource(JobSource)
	ResetMiddlewares(...core.Middleware)
	middlewareConfigs() jobMiddlewareConfigs
}

// reconcileParsedJob decides whether a parsed job should be added to current.
// Returns true when the caller should proceed to addNewJob (the existing entry,
// if any, has already been removed from the scheduler). Returns false when the
// job should be skipped (e.g. INI takes precedence over a label-defined entry).
func reconcileParsedJob[J jobConfig](c *Config, name string, cur J, curOK bool, source JobSource, jobKind string) bool {
	if !curOK {
		return true // no existing entry — always add
	}
	switch {
	case cur.GetJobSource() == source:
		return false // same source, already updated in the first loop
	case source == JobSourceINI && cur.GetJobSource() == JobSourceLabel:
		c.logger.Warn(fmt.Sprintf("overriding label-defined %s job %q with INI job", jobKind, name))
		_ = c.sh.RemoveJob(cur)
		return true
	case source == JobSourceLabel && cur.GetJobSource() == JobSourceINI:
		c.logger.Warn(fmt.Sprintf("ignoring label-defined %s job %q because an INI job with the same name exists", jobKind, name))
		return false
	default:
		return false
	}
}

// syncJobMap updates the scheduler and the provided job map based on the parsed
// configuration. The prep function is called on each job before comparison or
// registration to set fields such as Name or Client and apply defaults; a job
// it returns an error for is not registered. The jobs in settled stay as they
// are, see replaceRetypedJobs.
func syncJobMap[J jobConfig](
	c *Config, current, parsed map[string]J, prep func(string, J) error, source JobSource, jobKind string,
	settled map[jobKey]bool,
) {
	prep = reportLoadRefusals(c, prep, jobKind, source)
	defer c.dropLoadRefusalsNotIn(jobKind, source, func(name string) bool { _, ok := parsed[name]; return ok })
	for name, j := range current {
		if settled[jobKey{jobKind, name}] || (source != "" && j.GetJobSource() != source && j.GetJobSource() != "") {
			continue
		}
		newJob, ok := parsed[name]
		if !ok {
			_ = c.sh.RemoveJob(j)
			c.forgetRefusedChange(name)
			delete(current, name)
			c.forgetDisabledName(name)
			continue
		}
		if replaceIfChanged(c, name, j, newJob, prep, source) {
			current[name] = newJob
		}
	}

	for name, j := range parsed {
		if settled[jobKey{jobKind, name}] {
			continue
		}
		cur, curOK := current[name]
		// reconcileParsedJob may replace an existing job through RemoveJob,
		// which forgets that the name was disabled.
		wasDisabled := c.pauseOf(name, cur)
		if reconcileParsedJob(c, name, cur, curOK, source, jobKind) {
			addNewJob(c, name, j, prep, source, current, wasDisabled)
		}
	}
}

func replaceIfChanged[J jobConfig](c *Config, name string, oldJob, newJob J, prep func(string, J) error, source JobSource) bool {
	if err := prep(name, newJob); err != nil {
		c.logger.Error(msgJobConfigError, "job", name, "error", err)
		return false
	}
	newJob.SetJobSource(source)

	newHash, err1 := newJob.Hash()
	if err1 != nil {
		c.logger.Error(fmt.Sprintf("hash calculation failed: %v", err1))
		return false
	}
	oldHash, err2 := oldJob.Hash()
	if err2 != nil {
		c.logger.Error(fmt.Sprintf("hash calculation failed: %v", err2))
		return false
	}
	if newHash == oldHash {
		// A change the scheduler refused was taken back: the running job is
		// the configured one again.
		if c.forgetRefusedChange(name) && c.sh.GetAnyJob(name) == core.Job(oldJob) {
			c.sh.DiscardRefusal(name)
		}
		c.takeOverMiddlewareSettings(oldJob, newJob)
		return false
	}
	// Another job holds the name, such as a job from the state file, which
	// takes precedence over the INI and label job it replaced at boot. The
	// new definition is kept in the config, unregistered, as at boot.
	if holder := c.sh.GetAnyJob(name); holder != nil && holder != core.Job(oldJob) {
		c.logger.Info("the changed job is not registered: another job holds its name", "job", name)
		return true
	}
	// A replacement the scheduler would refuse leaves the running job in
	// place; the old definition stays in the config, so the next reload
	// compares against it again.
	if err := c.sh.Precheck(name, newJob.GetSchedule()); err != nil {
		c.reportRefusedChange(name, newHash, oldJob, err)
		return false
	}
	c.forgetRefusedChange(name)
	// RemoveJob forgets that the job was disabled, so read it first and
	// register the replacement disabled.
	wasDisabled := c.wasDisabled(name)
	_ = c.sh.RemoveJob(oldJob)
	newJob.buildMiddlewares(c.logger, c.getWebhookManager())
	// Precheck above catches the refusals of the schedule; a rejection that
	// still happens here leaves no job, because the old one is removed.
	c.registerJobAs(name, newJob, wasDisabled)
	// caller updates current map entry
	return true
}

// takeOverMiddlewareSettings gives oldJob the overlap, save, mail and webhook
// settings of its reloaded definition. The hash does not cover them: a new
// value needs another middleware chain, not another registration.
func (c *Config) takeOverMiddlewareSettings(oldJob, newJob jobConfig) {
	old, parsed := oldJob.middlewareConfigs(), newJob.middlewareConfigs()
	oldWebhooks, webhooks := oldJob.webhookConfig(), newJob.webhookConfig()
	if old.same(parsed) && oldWebhooks.Webhooks == webhooks.Webhooks {
		return
	}
	oldWebhooks.mu.Lock()
	*old.Overlap, *old.Save, *old.Mail = *parsed.Overlap, *parsed.Save, *parsed.Mail
	oldWebhooks.Webhooks = webhooks.Webhooks
	oldWebhooks.mu.Unlock()
	c.rebuildMiddlewares(oldJob)
}

// wasDisabled reports whether name is disabled in the scheduler, or was
// disabled when a reload removed it and the scheduler rejected its replacement.
func (c *Config) wasDisabled(name string) bool {
	if c.sh.IsJobDisabled(name) {
		return true
	}
	c.disabledMu.Lock()
	defer c.disabledMu.Unlock()
	_, ok := c.disabledUnregistered[name]
	return ok
}

// keepDisabledIfConfigured remembers name as disabled when the configuration
// defines a job of that name that the scheduler does not hold, such as one
// boot rejected. A persisted pause then still applies when that job is
// registered later, as for a replacement the scheduler rejected. It reports
// whether the name was kept.
func (c *Config) keepDisabledIfConfigured(name string) bool {
	c.mu.RLock()
	_, run := c.RunJobs[name]
	_, exec := c.ExecJobs[name]
	_, svc := c.ServiceJobs[name]
	_, local := c.LocalJobs[name]
	_, compose := c.ComposeJobs[name]
	c.mu.RUnlock()
	if !run && !exec && !svc && !local && !compose {
		return false
	}
	c.disabledMu.Lock()
	defer c.disabledMu.Unlock()
	if c.disabledUnregistered == nil {
		c.disabledUnregistered = make(map[string]bool)
	}
	c.disabledUnregistered[name] = true
	return true
}

// forgetDisabledName drops a name remembered by registerJobAs, once the job is
// registered again or removed from the configuration.
func (c *Config) forgetDisabledName(name string) {
	c.disabledMu.Lock()
	defer c.disabledMu.Unlock()
	delete(c.disabledUnregistered, name)
}

// dropComposeExecMaxRuntime removes a max-runtime from a compose job in exec
// mode: its command cannot be stopped. The value is dropped with a warning
// rather than failing the configuration, because the key loaded (without
// effect) before compose jobs honored it. A run-mode job keeps its own value;
// without one it runs under the scheduler's [global] max-runtime.
func (c *Config) dropComposeExecMaxRuntime(name string, j *core.ComposeJob) {
	if j.Exec && j.MaxRuntime != 0 {
		c.logger.Warn("max-runtime is ignored for a compose job with exec = true: an exec'd command cannot be stopped",
			"job", name, "max-runtime", j.MaxRuntime)
		j.MaxRuntime = 0
	}
}

// dropComposeExecRetries removes max-retries from a compose job in exec mode:
// nothing tells whether its command has ended, see core.ComposeJob.GetRetryConfig.
func (c *Config) dropComposeExecRetries(name string, j *core.ComposeJob) {
	if j.Exec && j.MaxRetries > 0 {
		c.logger.Warn("max-retries is ignored for a compose job with exec = true: after a failure Ofelia cannot tell "+
			"whether the command still runs", "job", name, "max-retries", j.MaxRetries)
		j.MaxRetries = 0
	}
}

// validatable is an optional interface for jobs that support validation
type validatable interface {
	Validate() error
}

// addNewJob registers j and records it in current. disabled registers it
// disabled, for a job that replaces a disabled one of the same name.
func addNewJob[J jobConfig](
	c *Config, name string, j J, prep func(string, J) error, source JobSource, current map[string]J, disabled bool,
) {
	if source != "" {
		j.SetJobSource(source)
	}
	if err := prep(name, j); err != nil {
		c.logger.Error(fmt.Sprintf("Job %q configuration error: %v", name, err))
		return
	}
	// A job from the state file or the web API takes precedence over the
	// INI and label job of its name, as at boot: the new job is kept in the
	// config, unregistered, instead of being refused as a duplicate.
	if c.heldByAPIJob(name) {
		c.logger.Info("the job is not registered: a job from the state file or the web API holds its name", "job", name)
		current[name] = j
		return
	}

	j.buildMiddlewares(c.logger, c.getWebhookManager())
	c.registerJobAs(name, j, disabled)
	current[name] = j
}

func (c *Config) dockerContainersUpdate(containers []DockerContainerInfo) {
	c.logger.Debug("dockerContainersUpdate started")

	// An INI reload replaces c.Global under c.mu on its own goroutine. The
	// labels are parsed against a copy of it and merged back in the same
	// locked section, so a [global] change in between is not undone.
	c.mu.Lock()
	// First, so that no job is kept that the present settings forbid.
	c.removeForbiddenLabelJobs()
	parsedLabelConfig, ok := c.readLabels(containers)
	if !ok {
		c.mu.Unlock()
		return
	}

	// Security: Log consolidated warning when syncing host-based jobs from container labels
	if c.Global.AllowHostJobsFromLabels {
		localCount := len(parsedLabelConfig.LocalJobs)
		composeCount := len(parsedLabelConfig.ComposeJobs)
		if localCount > 0 || composeCount > 0 {
			c.logger.Warn(fmt.Sprintf("SECURITY WARNING: Syncing host-based jobs from container labels (%d local, %d compose). "+
				"This allows containers to execute arbitrary commands on the host system.", localCount, composeCount))
		}
	}

	// Forward allow-listed non-webhook globals (Mail, Save,
	// log-level, max-runtime, notification-cooldown, enable-strict-validation)
	// BEFORE syncJobMap so job assembly — which calls
	// mergeNotificationDefaults — naturally picks
	// up fresh label values for any new or changed job. See #652.
	//
	// LIMITATION (documented in cli/config_global_merge.go header): only the
	// label jobs are assembled again here; INI jobs and jobs from the web API
	// keep the values they inherited.
	prevLogLevel := c.Global.LogLevel
	prevCooldown := c.Global.NotificationCooldown
	_ = c.applyAllowListedGlobals(parsedLabelConfig)
	c.labelGlobals = parsedLabelConfig.labelGlobals
	// Re-apply process-wide knobs (log level, notification deduplicator)
	// BEFORE syncJobMap so job assembly (which injects the dedup pointer
	// into per-job middlewares via c.injectDedup) sees the freshly-rebuilt
	// dedup state. Otherwise a label changing notification-cooldown 0 → >0
	// rebuilds the dedup AFTER assembly had already snapshotted
	// the stale dedup pointer for the new job — Copilot review of #661.
	// Held under c.mu to mirror the INI live-reload path; ApplyLogLevel
	// and initNotificationDedup do not re-enter c.mu. No deadlock risk.
	c.refreshRuntimeKnobsAfterGlobalMerge(prevLogLevel, prevCooldown)
	c.syncAllJobMaps(parsedLabelConfig, JobSourceLabel)
	c.labelOwners = parsedLabelConfig.labelOwners
	c.reportLabelErrors(parsedLabelConfig)
	c.forgetPausesWithoutJob(parsedLabelConfig)
	// Sync webhook configs from labels. Under c.mu like the job maps: the web
	// server serializes WebhookConfigs under the read lock.
	c.syncWebhookConfigs(parsedLabelConfig.WebhookConfigs)
	c.mu.Unlock()
}

// rebuildAfterGlobalChange re-wires scheduler middlewares and per-job
// middleware chains when the [global] section or a webhook changed on
// live-reload.
func (c *Config) rebuildAfterGlobalChange() {
	c.refreshWebhookManager()
	c.rebuildAllMiddlewares()
	if err := ApplyLogLevel(c.Global.LogLevel, c.levelVar); err != nil {
		c.logger.Warn(fmt.Sprintf("Failed to apply global log level (using default): %v", err))
	}
}

// syncAllJobMaps propagates the job maps parsed from the INI file or from
// container labels into the live job maps: first the jobs that changed their
// kind, then each of the five kinds via syncJobMap.
func (c *Config) syncAllJobMaps(parsed *Config, source JobSource) {
	settled := c.replaceRetypedJobs(parsed, source)
	maps.Copy(settled, c.formerLabelJobs(parsed))
	syncJobMap(c, c.ExecJobs, parsed.ExecJobs, assembleAs[*ExecJobConfig](c), source, "exec", settled)
	syncJobMap(c, c.RunJobs, parsed.RunJobs, assembleAs[*RunJobConfig](c), source, "run", settled)
	syncJobMap(c, c.LocalJobs, parsed.LocalJobs, assembleAs[*LocalJobConfig](c), source, "local", settled)
	syncJobMap(c, c.ServiceJobs, parsed.ServiceJobs, assembleAs[*RunServiceConfig](c), source, "service", settled)
	syncJobMap(c, c.ComposeJobs, parsed.ComposeJobs, assembleAs[*ComposeJobConfig](c), source, "compose", settled)
}

func (c *Config) iniConfigUpdate() error {
	if c.configPath == "" {
		return nil
	}

	files, err := resolveConfigFiles(c.configPath)
	if err != nil {
		return err
	}

	// The Compose files of registered projects count as configuration: a
	// change to one reloads it, and changed jobs are replaced (ADR-004).
	watched := append(append([]string{}, files...), c.composeFiles...)
	latest, changed, err := latestChanged(watched, c.configModTime)
	if err != nil {
		return err
	}
	for _, f := range files {
		c.logger.Debug(fmt.Sprintf("checking config file %s", f))
	}
	if !changed && c.composeProjectsChanged() {
		c.logger.Debug("a registered compose project changed")
		changed = true
	}
	if !changed {
		c.logger.Debug("config not changed")
		return nil
	}
	c.logger.Debug(fmt.Sprintf("reloading config files from %s", strings.Join(files, ", ")))

	if c.loggedINI == nil {
		c.loggedINI = removedOptionLog{}
	}
	parsed, err := buildFromFileLogging(c.configPath, c.logger, c.scheduleState, c.loggedINI)
	if err != nil {
		return err
	}
	// An option that is gone from the file is logged again if it comes back.
	c.loggedINI = removedOptionLog{}
	c.loggedINI.unseen(parsed.removedOptions)
	c.mu.Lock()
	defer c.mu.Unlock()

	c.keepLastLoadedComposeJobs(parsed)
	// The deduplicator is not read from the file: without it here, the reload
	// would drop it from the global settings and count that as a change.
	c.injectDedup(&parsed.Global.MailConfig)
	// Neither are the globals from container labels.
	parsed.mergeLabelGlobals(c.labelGlobals)
	globalChanged := !reflect.DeepEqual(parsed.Global, c.Global)
	c.configFiles = files
	c.configModTime = latest
	c.composeFiles = parsed.composeFiles
	c.composeRevisions = parsed.composeRevisions
	c.composeRejected = parsed.composeRejected
	// The registrations must match the revisions, or the poll compares a
	// stale project with a new revision and reloads on every tick.
	c.ComposeProjects = parsed.ComposeProjects
	c.logger.Debug(fmt.Sprintf("applied config files from %s", strings.Join(files, ", ")))
	if globalChanged {
		c.Global = parsed.Global
		c.removeForbiddenLabelJobs()
		c.sh.SetGlobalMaxRuntime(c.Global.MaxRuntime)
		c.applyMaxConcurrentJobs()
	}

	// Take new and changed [webhook "name"] sections over before the rebuild,
	// so that the running jobs get them without a restart. See #640.
	if c.mergeReloadedWebhookSections(parsed) || globalChanged {
		c.rebuildAfterGlobalChange()
	}

	c.syncAllJobMaps(parsed, JobSourceINI)
	c.pruneScheduleRecords()
	return nil
}

// ExecJobConfig contains all configuration params needed to build a ExecJob:
// the core job fields plus the per-job notification and webhook middleware
// settings, decoded as one flat key space from a [job-exec "name"] INI section
// or from the ofelia.job-exec.<name>.* labels of a container.
type ExecJobConfig struct {
	core.ExecJob              `mapstructure:",squash"`
	middlewares.OverlapConfig `mapstructure:",squash"`
	middlewares.SaveConfig    `mapstructure:",squash"`
	middlewares.MailConfig    `mapstructure:",squash"`
	JobWebhookConfig          `mapstructure:",squash"`
	JobSource                 JobSource `json:"-" mapstructure:"-"`
}

// jobMiddlewareConfigs points to the middleware settings of a job, without its
// webhooks (see JobWebhookConfig).
type jobMiddlewareConfigs struct {
	Overlap *middlewares.OverlapConfig
	Save    *middlewares.SaveConfig
	Mail    *middlewares.MailConfig
}

// same reports whether a and b hold the same settings.
func (a jobMiddlewareConfigs) same(b jobMiddlewareConfigs) bool {
	return *a.Overlap == *b.Overlap &&
		reflect.DeepEqual(a.Save, b.Save) &&
		middlewares.SameMailSettings(a.Mail, b.Mail)
}

// buildJobMiddlewares replaces the middlewares of job j by the standard
// per-job stack (Overlap, Save, Mail), the webhook composite resolved
// from per-job names unioned with the global selector, and the scheduler's
// middlewares, if given. Extracted from five
// identical per-type buildMiddlewares methods because core.Job already
// promotes GetName() and Use(...) from the embedded BareJob, so there's no
// remaining per-type variation worth duplicating.
func buildJobMiddlewares(
	logger *slog.Logger,
	j apiJob,
	cfg jobMiddlewareConfigs,
	wm *middlewares.WebhookManager,
	webhookNames []string,
	scheduler []core.Middleware,
) {
	chain := []core.Middleware{
		middlewares.NewOverlap(cfg.Overlap),
		middlewares.NewSave(cfg.Save),
		middlewares.NewMail(cfg.Mail),
	}
	attachJobWebhookMiddlewares(logger, j.GetName(), wm, webhookNames,
		func(add ...core.Middleware) { chain = append(chain, add...) })
	j.ResetMiddlewares(append(chain, scheduler...)...)
}

func (c *ExecJobConfig) buildMiddlewares(logger *slog.Logger, wm *middlewares.WebhookManager, scheduler ...core.Middleware) {
	buildJobMiddlewares(logger, &c.ExecJob,
		c.middlewareConfigs(), wm, c.GetWebhookNames(), scheduler)
}

// GetJobSource reports where this job was defined, INI or container labels.
// Reload reconciliation reads it to apply INI-over-label precedence; the zero
// value means the origin was never recorded and no precedence rule applies.
func (c *ExecJobConfig) GetJobSource() JobSource { return c.JobSource }

// SetJobSource records where this job was defined. It is set by the parser
// (INI) or by markJobSource (labels), never by the operator: the field is
// excluded from mapstructure decoding, so no config key can spoof an origin.
func (c *ExecJobConfig) SetJobSource(s JobSource) { c.JobSource = s }

// RunServiceConfig contains all configuration params needed to build a
// RunServiceJob — a one-off Swarm service created from Image for each run and
// (unless delete=false) removed again afterwards. Populated from a
// [job-service-run "name"] INI section or the ofelia.job-service-run.<name>.*
// container labels, together with the per-job middleware settings.
type RunServiceConfig struct {
	core.RunServiceJob        `mapstructure:",squash"`
	middlewares.OverlapConfig `mapstructure:",squash"`
	middlewares.SaveConfig    `mapstructure:",squash"`
	middlewares.MailConfig    `mapstructure:",squash"`
	JobWebhookConfig          `mapstructure:",squash"`
	JobSource                 JobSource `json:"-" mapstructure:"-"`
}

// GetJobSource reports where this job was defined, INI or container labels.
func (c *RunServiceConfig) GetJobSource() JobSource { return c.JobSource }

// SetJobSource records where this job was defined; see
// ExecJobConfig.SetJobSource for who calls it and why it is not operator-settable.
func (c *RunServiceConfig) SetJobSource(s JobSource) { c.JobSource = s }

// RunJobConfig contains all configuration params needed to build a RunJob —
// a container started for each run: created from Image and removed afterwards
// (delete=true by default), or, when container is set, an existing container
// that is started but neither created nor removed. Populated from a
// [job-run "name"] INI section or the ofelia.job-run.<name>.* container labels,
// together with the per-job middleware settings.
type RunJobConfig struct {
	core.RunJob               `mapstructure:",squash"`
	middlewares.OverlapConfig `mapstructure:",squash"`
	middlewares.SaveConfig    `mapstructure:",squash"`
	middlewares.MailConfig    `mapstructure:",squash"`
	JobWebhookConfig          `mapstructure:",squash"`
	JobSource                 JobSource `json:"-" mapstructure:"-"`
}

func (c *RunJobConfig) buildMiddlewares(logger *slog.Logger, wm *middlewares.WebhookManager, scheduler ...core.Middleware) {
	buildJobMiddlewares(logger, &c.RunJob,
		c.middlewareConfigs(), wm, c.GetWebhookNames(), scheduler)
}

// GetJobSource reports where this job was defined, INI or container labels.
func (c *RunJobConfig) GetJobSource() JobSource { return c.JobSource }

// SetJobSource records where this job was defined; see
// ExecJobConfig.SetJobSource for who calls it and why it is not operator-settable.
func (c *RunJobConfig) SetJobSource(s JobSource) { c.JobSource = s }

// Hash overrides BareJob.Hash() to include RunJob-specific fields
func (c *RunJobConfig) Hash() (string, error) {
	var hash string
	if err := core.GetHash(reflect.TypeFor[core.RunJob](), reflect.ValueOf(&c.RunJob).Elem(), &hash); err != nil {
		return "", fmt.Errorf("failed to generate hash for RunJob config: %w", err)
	}
	return hash, nil
}

// LocalJobConfig contains all configuration params needed to build a LocalJob
// — a command run directly on the host Ofelia runs on, outside any container.
// Populated from a [job-local "name"] INI section, or from
// ofelia.job-local.<name>.* container labels only when the daemon opts in via
// [global] allow-host-jobs-from-labels, since a labeled container could
// otherwise make Ofelia execute arbitrary commands on the host.
type LocalJobConfig struct {
	core.LocalJob             `mapstructure:",squash"`
	middlewares.OverlapConfig `mapstructure:",squash"`
	middlewares.SaveConfig    `mapstructure:",squash"`
	middlewares.MailConfig    `mapstructure:",squash"`
	JobWebhookConfig          `mapstructure:",squash"`
	JobSource                 JobSource `json:"-" mapstructure:"-"`
}

// GetJobSource reports where this job was defined, INI or container labels.
func (c *LocalJobConfig) GetJobSource() JobSource { return c.JobSource }

// SetJobSource records where this job was defined; see
// ExecJobConfig.SetJobSource for who calls it and why it is not operator-settable.
func (c *LocalJobConfig) SetJobSource(s JobSource) { c.JobSource = s }

// ComposeJobConfig contains all configuration params needed to build a
// ComposeJob — a `docker compose -f <file> run --rm <service>` invocation, or
// `exec <service>` when exec=true, shelled out on the host Ofelia runs on.
// Populated from a [job-compose "name"] INI section, or from
// ofelia.job-compose.<name>.* container labels only when the daemon opts in via
// [global] allow-host-jobs-from-labels, for the same reason as LocalJobConfig.
type ComposeJobConfig struct {
	core.ComposeJob           `mapstructure:",squash"`
	middlewares.OverlapConfig `mapstructure:",squash"`
	middlewares.SaveConfig    `mapstructure:",squash"`
	middlewares.MailConfig    `mapstructure:",squash"`
	JobWebhookConfig          `mapstructure:",squash"`
	JobSource                 JobSource `json:"-" mapstructure:"-"`
	// composeRegistration names the [compose-project] a job was expanded
	// from, or "" for a [job-compose]. Job names are "<registration>.<job>",
	// and registrations may contain dots, so the name alone cannot tell.
	composeRegistration string
}

// GetJobSource reports where this job was defined, INI or container labels.
func (c *ComposeJobConfig) GetJobSource() JobSource { return c.JobSource }

// SetJobSource records where this job was defined; see
// ExecJobConfig.SetJobSource for who calls it and why it is not operator-settable.
func (c *ComposeJobConfig) SetJobSource(s JobSource) { c.JobSource = s }

func (c *LocalJobConfig) buildMiddlewares(logger *slog.Logger, wm *middlewares.WebhookManager, scheduler ...core.Middleware) {
	buildJobMiddlewares(logger, &c.LocalJob,
		c.middlewareConfigs(), wm, c.GetWebhookNames(), scheduler)
}

func (c *ComposeJobConfig) buildMiddlewares(logger *slog.Logger, wm *middlewares.WebhookManager, scheduler ...core.Middleware) {
	buildJobMiddlewares(logger, &c.ComposeJob,
		c.middlewareConfigs(), wm, c.GetWebhookNames(), scheduler)
}

func (c *RunServiceConfig) buildMiddlewares(logger *slog.Logger, wm *middlewares.WebhookManager, scheduler ...core.Middleware) {
	buildJobMiddlewares(logger, &c.RunServiceJob,
		c.middlewareConfigs(), wm, c.GetWebhookNames(), scheduler)
}

// DockerConfig holds the daemon's Docker-side settings: which containers are
// scanned for ofelia.* labels, how changes to them are detected (events,
// polling, or both), how often the INI files are re-read, and how hard startup
// tries to reach the daemon. Decoded from the [docker] INI section; most fields
// are also settable via the daemon flags and OFELIA_DOCKER_* environment
// variables named in the per-field comments. Consumed by NewDockerHandler.
type DockerConfig struct {
	Filters []string `mapstructure:"filters"`

	// IncludeStopped when true lists stopped containers when reading Docker labels (only for job-run).
	// When false, only running containers are considered. Can be set via --docker-include-stopped or OFELIA_DOCKER_INCLUDE_STOPPED.
	IncludeStopped bool `mapstructure:"include-stopped" default:"false"`

	// ConfigPollInterval controls how often to check for INI config file changes.
	// This is independent of container detection. Set to 0 to disable config file watching.
	ConfigPollInterval time.Duration `mapstructure:"config-poll-interval" validate:"gte=0" default:"10s"`

	// UseEvents enables Docker event-based container detection (recommended).
	// When enabled, Ofelia reacts immediately to container start/stop events.
	UseEvents bool `mapstructure:"events" default:"true"`

	// DockerPollInterval enables periodic polling for container changes.
	// This is a fallback for environments where Docker events don't work reliably.
	// Set to 0 (default) to disable explicit container polling.
	// WARNING: If both events and polling are enabled, this is usually wasteful.
	DockerPollInterval time.Duration `mapstructure:"docker-poll-interval" validate:"gte=0" default:"0"`

	// PollingFallback auto-enables container polling if event subscription fails.
	// This provides backwards compatibility and resilience.
	// Set to 0 to disable auto-fallback (will only log errors on event failure).
	// Default is 10s for backwards compatibility.
	PollingFallback time.Duration `mapstructure:"polling-fallback" validate:"gte=0" default:"10s"`

	// StartupRetryCount sets the number of EXTRA Docker connection attempts
	// at daemon startup beyond the initial ping. The total attempt budget is
	// StartupRetryCount + 1; 0 (the default) preserves the pre-#523 behavior
	// of a single ping that exits the daemon on failure. Useful with TCP-based
	// Docker hosts (socket proxies, remote daemons, Docker-in-Docker) where
	// the daemon may briefly be unreachable on startup before health checks
	// settle. Per attempt the call is bounded by dockerStartupPingTimeout
	// (10s) so the worst-case startup budget is
	// (count+1) × dockerStartupPingTimeout + Σ backoffs.
	// Can be set via --docker-startup-retry-count or
	// OFELIA_DOCKER_STARTUP_RETRY_COUNT. See
	// https://github.com/lufox-digital/ofelia/issues/523.
	StartupRetryCount int `mapstructure:"startup-retry-count" validate:"gte=0,lte=20" default:"0"`

	// StartupRetryInterval is the base interval between Docker connection
	// retry attempts at daemon startup. Backoff is exponential
	// (interval × 2^(attempt-1)) and is honored only when StartupRetryCount > 0.
	// Defaults to 1s so the issue's suggested 5-retry budget produces a
	// 1s → 2s → 4s → 8s → 16s spacing (≈31s total). Capped at 5min per
	// step to bound the daemon's startup delay on a wedged Docker host.
	StartupRetryInterval time.Duration `mapstructure:"startup-retry-interval" validate:"gte=0,lte=5m" default:"1s"`
}

// decodeJobSection dispatches a single INI section to the appropriate decodeJob
// call based on the section name prefix. Returns an error only when decoding
// fails; sections that don't match a known job type are silently ignored.
func decodeJobSection(section *ini.Section, name string, c *Config, unknownJobs *[]jobUnknownKeys) error {
	switch {
	case strings.HasPrefix(name, jobExec):
		return decodeJob(section, &ExecJobConfig{JobSource: JobSourceINI},
			func(n string, j *ExecJobConfig) { c.ExecJobs[n] = j }, jobExec, unknownJobs)
	case strings.HasPrefix(name, jobServiceRun):
		return decodeJob(section, &RunServiceConfig{JobSource: JobSourceINI},
			func(n string, j *RunServiceConfig) { c.ServiceJobs[n] = j }, jobServiceRun, unknownJobs)
	case strings.HasPrefix(name, jobRun):
		return decodeJob(section, &RunJobConfig{JobSource: JobSourceINI},
			func(n string, j *RunJobConfig) { c.RunJobs[n] = j }, jobRun, unknownJobs)
	case strings.HasPrefix(name, jobLocal):
		return decodeJob(section, &LocalJobConfig{JobSource: JobSourceINI},
			func(n string, j *LocalJobConfig) { c.LocalJobs[n] = j }, jobLocal, unknownJobs)
	case strings.HasPrefix(name, jobCompose):
		return decodeJob(section, &ComposeJobConfig{JobSource: JobSourceINI},
			func(n string, j *ComposeJobConfig) { c.ComposeJobs[n] = j }, jobCompose, unknownJobs)
	case strings.HasPrefix(name, composeProjectSection):
		return decodeComposeProjectSection(section, c, unknownJobs)
	default:
		return nil
	}
}

func parseIni(cfg *ini.File, c *Config) (*parseResult, error) {
	parseRes, err := parseGlobalAndDocker(cfg, c)
	if err != nil {
		return nil, err
	}
	// Parse webhook sections
	if err := parseWebhookSections(cfg, c); err != nil {
		return nil, err
	}

	// Collector for unknown keys in job sections
	var unknownJobs []jobUnknownKeys

	for _, section := range cfg.Sections() {
		name := strings.TrimSpace(section.Name())
		if err := decodeJobSection(section, name, c, &unknownJobs); err != nil {
			return nil, err
		}
	}

	parseRes.unknownJobs = unknownJobs
	return parseRes, nil
}

func latestChanged(files []string, prev time.Time) (time.Time, bool, error) {
	var latest time.Time
	for _, f := range files {
		info, err := os.Stat(f)
		if err != nil {
			return time.Time{}, false, fmt.Errorf("stat %q: %w", f, err)
		}
		if info.ModTime().After(latest) {
			latest = info.ModTime()
		}
	}
	return latest, latest.After(prev), nil
}

// parseResult holds the results from parsing global, docker, and job sections
type parseResult struct {
	unknownGlobal []string
	unknownDocker []string
	unknownJobs   []jobUnknownKeys
}

// jobUnknownKeys tracks unknown keys found in a job section
type jobUnknownKeys struct {
	JobType     string   // e.g., "job-exec", "job-run"
	JobName     string   // The job name from the section header
	UnknownKeys []string // Keys that didn't match any struct field
}

// decodeIniSection decodes a named INI section into dst and returns the slice
// of unrecognized keys.
// Returns a nil slice and no error when the section is absent.
func decodeIniSection(cfg *ini.File, name string, dst any) ([]string, error) {
	// ini.HasSection avoids the error-on-absent pattern that triggers nilerr.
	if !cfg.HasSection(name) {
		return nil, nil
	}
	sec, _ := cfg.GetSection(name) // HasSection guard above makes this safe
	input := sectionToMap(sec)
	decResult, decErr := decodeWithMetadata(input, dst)
	if decErr != nil {
		return nil, fmt.Errorf("decode [%s]: %w", name, decErr)
	}
	return decResult.UnusedKeys, nil
}

func parseGlobalAndDocker(cfg *ini.File, c *Config) (*parseResult, error) {
	result := &parseResult{}

	var err error
	// c.WebhookConfigs.Global aliases &c.Global.WebhookGlobalConfig (set in
	// NewConfig), so mapstructure-decoded webhook-* keys are visible to the
	// webhook subsystem without an explicit copy. The embedded struct was
	// pre-seeded with defaults in NewConfig(), so unset keys retain them.
	result.unknownGlobal, err = decodeIniSection(cfg, "global", &c.Global)
	if err != nil {
		return nil, err
	}
	result.unknownDocker, err = decodeIniSection(cfg, "docker", &c.Docker)
	if err != nil {
		return nil, err
	}
	return result, nil
}

func decodeJob[T jobConfig](section *ini.Section, job T, set func(string, T), prefix string, unknownCollector *[]jobUnknownKeys) error {
	jobName := parseJobName(strings.TrimSpace(section.Name()), prefix)
	input := sectionToMap(section)

	result, err := decodeWithMetadata(input, job)
	if err != nil {
		//nolint:revive // Error message intentionally verbose for UX (actionable troubleshooting hints)
		return fmt.Errorf("failed to decode job %q configuration: %w\n  → Check job section syntax in config file\n  → Verify all required fields are set (schedule, command, container, etc.)\n  → Check for typos in configuration keys\n  → Use 'ofelia validate --config=<file>' to validate configuration\n  → Review job type requirements (job-exec, job-run, job-local, job-service-run)", jobName, err)
	}

	// Collect unknown keys for this job section
	if len(result.UnusedKeys) > 0 && unknownCollector != nil {
		*unknownCollector = append(*unknownCollector, jobUnknownKeys{
			JobType:     prefix,
			JobName:     jobName,
			UnknownKeys: result.UnusedKeys,
		})
	}

	// A job that fails its own validation is not an error of the file: job
	// assembly validates it again and leaves it unregistered with a log
	// entry, as for labels and the web API, so one broken section does not
	// take the other jobs and [global] down with it.
	set(jobName, job)
	return nil
}

func parseJobName(section, prefix string) string {
	s := strings.TrimPrefix(section, prefix)
	s = strings.TrimSpace(s)
	s = strings.Trim(s, "\"")
	return ExpandEnvVars(s)
}

func sectionToMap(section *ini.Section) map[string]any {
	m := make(map[string]any)
	for _, key := range section.Keys() {
		vals := key.ValueWithShadows()
		switch {
		case len(vals) > 1:
			cp := make([]string, len(vals))
			for i, v := range vals {
				cp[i] = ExpandEnvVars(v)
			}
			m[key.Name()] = cp
		case len(vals) == 1:
			m[key.Name()] = ExpandEnvVars(vals[0])
		default:
			// Handle empty values
			m[key.Name()] = ""
		}
	}
	return m
}
