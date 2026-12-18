// Copyright (c) 2025-2026 Lufox Digital GmbH
// SPDX-License-Identifier: MIT

//go:build !windows

package config

// filePathPattern lists the characters a compose file path may contain:
// alphanumeric, underscore, hyphen, dot and forward slash.
const filePathPattern = `^[a-zA-Z0-9_\-\./]+$`
