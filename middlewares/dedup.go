// Copyright (c) 2025-2026 Lufox Digital GmbH
// SPDX-License-Identifier: MIT

package middlewares

import (
	"crypto/sha256"
	"encoding/hex"
	"maps"
	"strings"
	"sync"
	"time"

	"github.com/netresearch/ofelia/core"
)

// NotificationDedup provides deduplication of error notifications.
// It tracks recent error notifications and suppresses duplicates within
// a configurable cooldown period to prevent notification spam.
type NotificationDedup struct {
	cooldown time.Duration
	entries  map[string]time.Time
	mu       sync.RWMutex
}

// NewNotificationDedup creates a new notification deduplicator with the
// specified cooldown period. If cooldown is 0, deduplication is disabled
// and all notifications are allowed.
func NewNotificationDedup(cooldown time.Duration) *NotificationDedup {
	return &NotificationDedup{
		cooldown: cooldown,
		entries:  make(map[string]time.Time),
	}
}

// ShouldNotify returns true if the notification should be sent, false if it
// should be suppressed as a duplicate. Successful executions always return
// true (no deduplication for success). Failed executions are deduplicated
// based on job name, command, and error message.
func (d *NotificationDedup) ShouldNotify(ctx *core.Context) bool {
	_, ok := d.reserve("", ctx)
	return ok
}

// reserve is ShouldNotify for one of several channels that share the
// deduplicator, such as the webhooks of a job. Each channel has a cooldown of
// its own: a failure that one webhook reported is still new to the next one.
// It also returns the time of the reservation, which release takes.
func (d *NotificationDedup) reserve(channel string, ctx *core.Context) (time.Time, bool) {
	// Disabled dedup - always notify
	if d == nil || d.cooldown == 0 {
		return time.Time{}, true
	}

	// Always notify for successful executions
	if !ctx.Execution.Failed {
		return time.Time{}, true
	}

	key := d.generateKey(ctx) + channel

	d.mu.Lock()
	defer d.mu.Unlock()

	lastNotified, exists := d.entries[key]
	now := time.Now()

	// First occurrence or cooldown expired
	if !exists || now.Sub(lastNotified) >= d.cooldown {
		d.entries[key] = now
		return now, true
	}

	// Within cooldown period - suppress notification
	return time.Time{}, false
}

// release takes back the reservation made at the given time for a notification
// that was not delivered, so that the next failure is reported. A reservation
// that a later run made since stays.
func (d *NotificationDedup) release(channel string, ctx *core.Context, reserved time.Time) {
	if d == nil {
		return
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	if key := d.generateKey(ctx) + channel; d.entries[key].Equal(reserved) {
		delete(d.entries, key)
	}
}

// endAfterSuccess ends the cooldown of every error of the job, on all
// channels, when its run succeeded: a failure after a success is news. A
// skipped run says nothing about the job and ends nothing. An error reported
// after the run ended, by a later run, keeps its cooldown.
func (d *NotificationDedup) endAfterSuccess(ctx *core.Context) {
	if d == nil || ctx.Execution.Failed || ctx.Execution.Skipped {
		return
	}
	prefix := d.jobKey(ctx)
	end := ctx.Execution.Date.Add(ctx.Execution.Duration)
	d.mu.Lock()
	defer d.mu.Unlock()
	maps.DeleteFunc(d.entries, func(key string, reserved time.Time) bool {
		return strings.HasPrefix(key, prefix) && !reserved.After(end)
	})
}

// jobKey identifies the job by name and command.
func (d *NotificationDedup) jobKey(ctx *core.Context) string {
	h := sha256.New()
	h.Write([]byte(ctx.Job.GetName()))
	h.Write([]byte(ctx.Job.GetCommand()))
	return hex.EncodeToString(h.Sum(nil))
}

// generateKey creates a unique key for deduplication based on job name,
// command, and error message. This ensures that different errors from
// the same job or same errors from different jobs are tracked separately.
// It starts with the jobKey, by which endAfterSuccess finds the entries.
func (d *NotificationDedup) generateKey(ctx *core.Context) string {
	h := sha256.New()
	if ctx.Execution.Error != nil {
		h.Write([]byte(ctx.Execution.Error.Error()))
	}
	return d.jobKey(ctx) + hex.EncodeToString(h.Sum(nil))
}

// Cleanup removes expired entries from the deduplication map.
// This should be called periodically to prevent memory leaks for
// jobs that no longer fail.
func (d *NotificationDedup) Cleanup() {
	d.mu.Lock()
	defer d.mu.Unlock()

	now := time.Now()
	for key, lastNotified := range d.entries {
		if now.Sub(lastNotified) >= d.cooldown {
			delete(d.entries, key)
		}
	}
}

// Len returns the number of entries in the deduplication map.
// Useful for testing and monitoring.
func (d *NotificationDedup) Len() int {
	d.mu.RLock()
	defer d.mu.RUnlock()
	return len(d.entries)
}

// DefaultNotificationDedup is the global deduplicator instance used by
// notification middlewares. It's initialized when configuration is loaded.
var DefaultNotificationDedup *NotificationDedup

// InitNotificationDedup initializes the global deduplicator with the
// specified cooldown period. Call this during configuration loading.
func InitNotificationDedup(cooldown time.Duration) {
	DefaultNotificationDedup = NewNotificationDedup(cooldown)
}

// StartCleanupRoutine starts a background goroutine that periodically
// cleans up expired entries. Returns a stop function to cancel the routine.
func (d *NotificationDedup) StartCleanupRoutine(interval time.Duration) func() {
	ticker := time.NewTicker(interval)
	done := make(chan struct{})

	go func() {
		for {
			select {
			case <-ticker.C:
				d.Cleanup()
			case <-done:
				ticker.Stop()
				return
			}
		}
	}()

	return func() {
		close(done)
	}
}
