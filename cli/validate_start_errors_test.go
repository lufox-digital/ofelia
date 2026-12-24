// Copyright (c) 2026 Lufox Digital GmbH
// SPDX-License-Identifier: MIT

package cli

import (
	"net"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/netresearch/ofelia/core"
)

// startServers does what the daemon does with the web UI and pprof settings of
// cfg before its scheduler starts, and returns the error that stops it.
func startServers(t *testing.T, cfg *Config) error {
	t.Helper()
	c := newDaemonForPersistTest(t)
	c.config, c.scheduler = cfg, core.NewScheduler(c.Logger)
	c.shutdownManager = core.NewShutdownManager(c.Logger, time.Second)
	c.WebAddr, c.PprofAddr = defaultWebAddr, defaultPprofAddr
	c.applyConfigDefaults(cfg)
	defer c.releaseListeners()
	if c.EnableWeb {
		if err := c.setupWebServer(); err != nil {
			return err
		}
	}
	if err := c.bindPprofServer(); err != nil {
		return err
	}
	return c.bindWebServer()
}

// validate reports the settings with which the web UI or pprof, and so the
// daemon, does not start. Each case also starts the servers of a daemon.
func TestValidateExecute_ReportsWhatKeepsTheDaemonFromStarting(t *testing.T) {
	// Not parallel: the cases bind the same port.
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	require.NoError(t, err)
	_, port, err := net.SplitHostPort(ln.Addr().String())
	require.NoError(t, err)
	require.NoError(t, ln.Close())

	const (
		web   = "enable-web = true\nweb-address = 127.0.0.1:0\n"
		pprof = "enable-pprof = true\npprof-address = 127.0.0.1:0\n"
		auth  = "web-auth-enabled = true\n"
	)
	for name, tc := range map[string]struct {
		global string
		want   string // "" if the daemon starts
	}{
		"no user name":              {web + auth + "web-password-hash = x\n", "web-username"},
		"no password hash":          {web + auth + "web-username = a\n", "web-password-hash"},
		"user name and hash":        {web + auth + "web-username = a\nweb-password-hash = x\n", ""},
		"no user name, web off":     {auth + "web-password-hash = x\n", ""},
		"no user name, auth off":    {web, ""},
		"web port out of range":     {"enable-web = true\nweb-address = 127.0.0.1:70000\n", "web-address"},
		"web port off, web off":     {"web-address = 127.0.0.1:70000\n", ""},
		"pprof port out of range":   {"enable-pprof = true\npprof-address = 127.0.0.1:-1\n", "pprof-address"},
		"pprof port off, pprof off": {"pprof-address = 127.0.0.1:-1\n", ""},
		"no IPv6 address, web":      {"enable-web = true\nweb-address = [fe80::g]:0\n", "web-address"},
		"no IPv6 address, pprof":    {"enable-pprof = true\npprof-address = [fe80::g]:0\n", "pprof-address"},
		"any free port for both":    {web + pprof, ""},
		"one address for both": {
			"enable-web = true\nweb-address = 127.0.0.1:" + port + "\nenable-pprof = true\npprof-address = 127.0.0.1:" + port + "\n",
			"pprof-address",
		},
		"one port, all addresses": {
			"enable-web = true\nweb-address = :" + port + "\nenable-pprof = true\npprof-address = 127.0.0.1:" + port + "\n",
			"pprof-address",
		},
		"one port, all IPv4 addresses": {
			"enable-web = true\nweb-address = 0.0.0.0:" + port + "\nenable-pprof = true\npprof-address = 127.0.0.1:" + port + "\n",
			"pprof-address",
		},
		"one port, all addresses and IPv6": {
			"enable-web = true\nweb-address = 0.0.0.0:" + port + "\nenable-pprof = true\npprof-address = [::1]:" + port + "\n",
			"pprof-address",
		},
		"one port, localhost": {
			"enable-web = true\nweb-address = localhost:" + port + "\nenable-pprof = true\npprof-address = 127.0.0.1:" + port + "\n",
			"pprof-address",
		},
		"one port, IPv4 and IPv6": {
			"enable-web = true\nweb-address = [::1]:" + port + "\nenable-pprof = true\npprof-address = 127.0.0.1:" + port + "\n",
			"",
		},
		"one port, localhost in brackets": {
			"enable-web = true\nweb-address = [localhost]:" + port + "\nenable-pprof = true\npprof-address = 127.0.0.1:" + port + "\n",
			"pprof-address",
		},
		"one port, localhost in brackets and IPv6": {
			"enable-web = true\nweb-address = [localhost]:" + port + "\nenable-pprof = true\npprof-address = [::1]:" + port + "\n",
			"",
		},
	} {
		t.Run(name, func(t *testing.T) {
			if strings.HasPrefix(name, "one port, all") && runtime.GOOS != "linux" {
				t.Skip("only Linux is known to refuse this")
			}
			if tc.want == "" && strings.Contains(tc.global, "[::1]") {
				ln, err := net.Listen("tcp", "[::1]:0")
				if err != nil {
					t.Skipf("no IPv6 loopback address: %v", err)
				}
				require.NoError(t, ln.Close())
			}
			body := "[global]\n" + tc.global
			cfg, err := BuildFromString(body, newDaemonForPersistTest(t).Logger)
			require.NoError(t, err)
			startErr := startServers(t, cfg)

			err = validateText(t, body)
			if tc.want == "" {
				require.NoError(t, startErr)
				if err != nil {
					assert.NotContains(t, err.Error(), "does not start", "%v", err)
				}
				return
			}
			require.Error(t, startErr, "the daemon starts")
			line := lineWith(t, err, tc.want)
			assert.Contains(t, line, "does not start")
			assert.NotContains(t, line, tolerated)
			assert.Equal(t, 1, strings.Count(err.Error(), "does not start"), "reported once: %v", err)
		})
	}
}

// An error of the job definitions does not hide one of the start conditions,
// and callers can tell which one it is.
func TestValidateExecute_ReportsStartErrorsWithOthers(t *testing.T) {
	t.Parallel()
	err := validateText(t, "[global]\nenable-web = true\nweb-auth-enabled = true\nweb-password-hash = x\n"+refusedJob)
	require.ErrorIs(t, err, ErrJobDefinitionInvalid)
	require.ErrorIs(t, err, ErrWebAuthUsername)
}

// With strict validation the daemon runs without a file that has a validation
// error, so no line says that it does not start.
func TestValidateExecute_StrictValidationAndStartErrors(t *testing.T) {
	t.Parallel()
	const noUser = "enable-web = true\nweb-auth-enabled = true\nweb-password-hash = x\n"
	err := validateText(t, strictOn+noUser+pipedJob)
	require.ErrorIs(t, err, ErrWebAuthUsername)
	assert.NotContains(t, err.Error(), "does not start")
	assert.Contains(t, lineWith(t, err, "web-username"), "once it loads the file")

	err = validateText(t, strictOn+noUser)
	assert.Contains(t, lineWith(t, err, "web-username"), "does not start", "no validation error: the daemon loads the file")
}

// The form of an address is checked without a DNS request: a host name can be
// known where the daemon runs.
func TestCanListenOn(t *testing.T) {
	t.Parallel()
	for addr, want := range map[string]bool{
		":8081":                   true,
		"127.0.0.1:8081":          true,
		"localhost:8081":          true,
		"unknown.invalid:8081":    true,
		"[localhost]:8081":        true, // net.Listen accepts it
		"[::1]:8081":              true,
		"[fe80::1%eth0]:8081":     true,
		"[::ffff:127.0.0.1]:http": true,
		"[fe80::g]:8081":          false,
		"[1:2:3]:8081":            false,
		"[::1]:70000":             false,
		"::1:8081":                false,
		"nowhere":                 false,
	} {
		assert.Equal(t, want, canListenOn(addr), addr)
	}
}
