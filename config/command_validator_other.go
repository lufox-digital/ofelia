// Copyright (c) 2025-2026 Lufox Digital GmbH
// SPDX-License-Identifier: MIT

//go:build !windows

package config

// filePathPattern lists the characters a compose file path may contain:
// alphanumeric, underscore, hyphen, dot and forward slash.
const filePathPattern = `^[a-zA-Z0-9_\-\./]+$`

// isRemoteOrDevicePath reports false: a Unix path has no volume name.
func isRemoteOrDevicePath(string) bool { return false }

// hasReservedDeviceName reports false: only Windows reserves device names.
func hasReservedDeviceName(string) bool { return false }

// isSystemSensitivePath adds nothing to the Unix prefixes that
// isSensitivePath checks on every system.
func isSystemSensitivePath(string) bool { return false }
