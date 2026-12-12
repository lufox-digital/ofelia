//go:build e2e && unix

// Copyright (c) 2025-2026 Lufox Digital GmbH
// SPDX-License-Identifier: MIT

package e2e

import "testing"

// Parallel web UI tests each start a daemon on an address from
// reserveLoopbackAddr; a repeated address lets one test's browser reach
// another test's daemon (#1021). The kernel returns a released port again
// within a few hundred reservations, so this many calls in a row find a
// repeat unless the helper prevents it.
func TestReserveLoopbackAddrNeverRepeats(t *testing.T) {
	t.Parallel()
	seen := map[string]bool{}
	for range 500 {
		addr := reserveLoopbackAddr(t)
		if seen[addr] {
			t.Fatalf("reserveLoopbackAddr returned %s twice", addr)
		}
		seen[addr] = true
	}
}
