// Copyright (c) 2025-2026 Lufox Digital GmbH
// SPDX-License-Identifier: MIT

//go:build windows

package config

// filePathPattern lists the characters a compose file path may contain once
// ValidateFilePath has turned its backslashes into forward slashes: those
// allowed on other systems, a leading drive letter such as C:/, and ~, which
// is part of 8.3 short names such as C:/Users/RUNNER~1, the form %TEMP% often
// takes.
const filePathPattern = `^(?:[a-zA-Z]:/[a-zA-Z0-9_\-\./~]*|[a-zA-Z0-9_\-\./~]+)$`
