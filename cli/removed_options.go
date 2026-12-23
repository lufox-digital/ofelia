// Copyright (c) 2025-2026 Lufox Digital GmbH
// SPDX-License-Identifier: MIT

package cli

import (
	"errors"
	"fmt"
	"log/slog"
	"os"
	"slices"
	"strings"
)

// configurationDoc holds one "Options removed in <version>" section per
// release that removed an option.
const configurationDoc = "https://github.com/lufox-digital/ofelia/blob/main/docs/CONFIGURATION.md"

// removedInV2 is the release that removed the options deprecated in v1.
const removedInV2 = "v2.0.0"

// ErrRemovedFlag is returned for a command-line flag an earlier release
// accepted and this one does not.
var ErrRemovedFlag = errors.New("removed command-line flag")

// removedOption is a configuration option that an earlier release accepted.
// It is still recognized, so that a configuration holding it gets a message
// with the replacement instead of a typo warning or no message at all.
type removedOption struct {
	name      string // key in the INI file and in container labels
	flag      string // daemon flag that set the same value, without dashes
	env       string // environment variable that set the same value
	removedIn string
	migration string // what the option no longer does and what replaces it
}

// guide is the link to the migration guide of the release that removed o.
func (o removedOption) guide() string {
	return configurationDoc + "#options-removed-in-" + strings.ReplaceAll(o.removedIn, ".", "")
}

var removedOptions = []removedOption{
	{
		name:      "slack-webhook",
		removedIn: removedInV2,
		migration: "No Slack message is sent for it. Define a [webhook \"slack\"] section with preset = slack, " +
			"id, secret and trigger, and name it in webhook-webhooks ([global]) or webhooks (job)",
	},
	{
		name:      "slack-only-on-error",
		removedIn: removedInV2,
		migration: "Set trigger = error (for true) or trigger = always (for false) in the [webhook \"name\"] section",
	},
	{
		name:      "poll-interval",
		flag:      "docker-poll-interval",
		env:       "OFELIA_POLL_INTERVAL",
		removedIn: removedInV2,
		migration: "If it was 0, delete it. Otherwise set config-poll-interval and polling-fallback to its value " +
			"in the [docker] section, with events = false also docker-poll-interval, " +
			"unless they are already set to something other than the default, and restart the daemon",
	},
	{
		name:      "no-poll",
		flag:      "docker-no-poll",
		env:       "OFELIA_DOCKER_NO_POLL",
		removedIn: removedInV2,
		migration: "If it was true, set docker-poll-interval = 0 and polling-fallback = 0 in the [docker] section " +
			"and restart the daemon; if it was false, delete it",
	},
}

// removedOptionUse is one place where a removed option is still set.
type removedOptionUse struct {
	option removedOption
	where  string // such as "[global] of /etc/ofelia/config.ini"
}

// String is the message for the operator. It never contains the value, which
// for slack-webhook is a credential.
func (u removedOptionUse) String() string {
	return fmt.Sprintf("Option '%s' (%s) was removed in %s and is ignored. %s. See %s",
		u.option.name, u.where, u.option.removedIn, u.option.migration, u.option.guide())
}

// findRemovedOption looks up a configuration key the way the decoder matches
// keys: regardless of case, dashes and underscores.
func findRemovedOption(key string) (removedOption, bool) {
	for _, o := range removedOptions {
		if normalizeKey(o.name) == normalizeKey(key) {
			return o, true
		}
	}
	return removedOption{}, false
}

// RemovedFlagError returns the error for a daemon flag that an earlier
// release accepted, given without dashes, and nil for any other flag.
func RemovedFlagError(flag string) error {
	for _, o := range removedOptions {
		if o.flag != "" && o.flag == flag {
			return fmt.Errorf("%w: --%s was removed in %s. %s. See %s",
				ErrRemovedFlag, flag, o.removedIn, o.migration, o.guide())
		}
	}
	return nil
}

// removedEnvironment returns the removed options that are still set through
// their environment variable.
func removedEnvironment() []removedOptionUse {
	var uses []removedOptionUse
	for _, o := range removedOptions {
		if o.env != "" && os.Getenv(o.env) != "" {
			uses = append(uses, removedOptionUse{option: o, where: "environment variable " + o.env})
		}
	}
	return uses
}

// logRemovedOptions logs one message per use. The level is error, not the
// warning an unknown key gets: that a job sends no notification must be
// visible with log-level = error too.
func logRemovedOptions(logger *slog.Logger, uses []removedOptionUse) {
	if logger == nil {
		return
	}
	for _, u := range uses {
		logger.Error(u.String())
	}
}

// removedOptionLog remembers the uses that were logged, so that reading the
// same configuration again does not repeat them.
type removedOptionLog map[removedOptionUse]struct{}

// unseen returns the uses that are not in l yet and adds them.
func (l removedOptionLog) unseen(uses []removedOptionUse) []removedOptionUse {
	var added []removedOptionUse
	for _, u := range uses {
		if _, seen := l[u]; !seen {
			l[u] = struct{}{}
			added = append(added, u)
		}
	}
	return added
}

// takeRemovedOptions moves the removed options out of the unknown keys of a
// parsed INI file, so that they are not reported as typos as well.
func (r *parseResult) takeRemovedOptions(filename string) []removedOptionUse {
	var uses []removedOptionUse
	take := func(section string, keys []string) []string {
		where := section
		if filename != "" {
			where += " of " + filename
		}
		var unknown []string
		for _, key := range keys {
			if o, ok := findRemovedOption(key); ok {
				uses = append(uses, removedOptionUse{option: o, where: where})
			} else {
				unknown = append(unknown, key)
			}
		}
		return unknown
	}
	r.unknownGlobal = take("[global]", r.unknownGlobal)
	r.unknownDocker = take("[docker]", r.unknownDocker)
	for i, job := range r.unknownJobs {
		r.unknownJobs[i].UnknownKeys = take(fmt.Sprintf("[%s %q]", job.JobType, job.JobName), job.UnknownKeys)
	}
	return uses
}

// reportRemovedLabels logs the removed options found in container labels.
// Labels are read again on every container event and poll, so each label of a
// container is logged once while the daemon runs, also when the container
// stops and starts again.
func (c *Config) reportRemovedLabels(uses []removedOptionUse) {
	c.loggedLabelsMu.Lock()
	if c.loggedLabels == nil {
		c.loggedLabels = removedOptionLog{}
	}
	added := c.loggedLabels.unseen(uses)
	c.loggedLabelsMu.Unlock()
	slices.SortFunc(added, func(a, b removedOptionUse) int { return strings.Compare(a.where, b.where) })
	logRemovedOptions(c.logger, added)
}

// noteRemovedLabel records a removed option set by the label of a container
// and reports whether key is one.
func (c *Config) noteRemovedLabel(container, label, key string) bool {
	o, ok := findRemovedOption(key)
	if ok {
		c.removedOptions = append(c.removedOptions,
			removedOptionUse{option: o, where: fmt.Sprintf("label %q on container %q", label, container)})
	}
	return ok
}
