// Copyright (c) 2025-2026 Lufox Digital GmbH
// SPDX-License-Identifier: MIT

package cli

// Windows has no system time zone database. Without this import a named
// time zone (CRON_TZ=Europe/Berlin, a Compose timezone:) works only on a
// host with a Go installation, and the released binary rejects it.
import _ "time/tzdata"
