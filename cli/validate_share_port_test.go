// Copyright (c) 2026 Lufox Digital GmbH
// SPDX-License-Identifier: MIT

package cli

import (
	"runtime"
	"testing"

	"github.com/stretchr/testify/assert"
)

// Two listen addresses are compared without a lookup, so the result does not
// depend on the host that validates.
func TestSharePort(t *testing.T) {
	t.Parallel()
	linux := runtime.GOOS == "linux"
	for _, tc := range []struct {
		a, b string
		want bool
	}{
		{"127.0.0.1:8081", "127.0.0.1:8081", true},
		{"127.0.0.1:8081", "127.0.0.1:8082", false},
		{"127.0.0.1:0", "127.0.0.1:0", false},
		{"127.0.0.1:80", "127.0.0.1:http", true},
		{"127.0.0.1:8081", "127.0.0.2:8081", false},
		{"127.0.0.1:8081", "[::ffff:127.0.0.1]:8081", true},
		{":8081", "0.0.0.0:8081", true},
		{":8081", "[::]:8081", true},
		{":8081", "127.0.0.1:8081", linux},
		// The zone tells link-local addresses apart, and only those.
		{"[fe80::1%eth0]:8081", "[fe80::1%eth1]:8081", false},
		{"[fe80::1%eth0]:8081", "[fe80::1%eth0]:8081", true},
		{"[::1%lo]:8081", "[::1%eth0]:8081", true},
		// A host name is the same only as itself. It is not looked up:
		// localhost.localdomain and names under .invalid resolve differently
		// or not at all, depending on the host.
		{"ofelia.invalid:8081", "ofelia.invalid:8081", true},
		{"ofelia.invalid:8081", "pprof.invalid:8081", false},
		{"ofelia.invalid:8081", "127.0.0.1:8081", false},
		{"ofelia.invalid:8081", ":8081", linux},
		{"localhost:8081", "localhost.localdomain:8081", false},
		{"localhost:8081", "127.0.0.1:8081", true},
	} {
		assert.Equal(t, tc.want, sharePort(tc.a, tc.b), "%s and %s", tc.a, tc.b)
		assert.Equal(t, tc.want, sharePort(tc.b, tc.a), "%s and %s", tc.b, tc.a)
	}
}
