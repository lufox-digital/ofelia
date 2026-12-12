// Copyright (c) 2025-2026 Lufox Digital GmbH
// SPDX-License-Identifier: MIT

package cli

import (
	"log/slog"
	"net"
	"net/http"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/netresearch/ofelia/core"
	"github.com/netresearch/ofelia/web"
)

// When the web address is taken, start fails before the scheduler runs and
// gives back the pprof address it had already bound (#1024).
func TestStartWebBindFailureReleasesPprofAndKeepsSchedulerStopped(t *testing.T) {
	_, logger := newMemoryLogger(slog.LevelInfo)

	taken, err := net.Listen("tcp", "127.0.0.1:0")
	require.NoError(t, err)
	defer taken.Close()
	pprofAddr := getAvailableAddress()

	cmd := &DaemonCommand{
		Logger:      logger,
		EnablePprof: true,
		PprofAddr:   pprofAddr,
		EnableWeb:   true,
		WebAddr:     taken.Addr().String(),
		done:        make(chan struct{}),
	}
	cmd.scheduler = core.NewScheduler(logger)
	cmd.shutdownManager = core.NewShutdownManager(logger, time.Second)
	cmd.pprofServer = &http.Server{Addr: pprofAddr, ReadHeaderTimeout: 5 * time.Second}
	cmd.webServer = web.NewServer(cmd.WebAddr, cmd.scheduler, nil, nil)

	err = cmd.start()
	require.Error(t, err)
	assert.Contains(t, err.Error(), "web server startup failed")
	assert.False(t, cmd.scheduler.IsRunning(), "the scheduler started although the web bind failed")

	ln, err := net.Listen("tcp", pprofAddr)
	require.NoError(t, err, "the pprof address is still held after the failed start")
	_ = ln.Close()
}
