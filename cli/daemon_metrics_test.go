// Copyright (c) 2026 Lufox Digital GmbH
// SPDX-License-Identifier: MIT

package cli

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	flags "github.com/jessevdk/go-flags"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/netresearch/ofelia/core"
	"github.com/netresearch/ofelia/core/domain"
	"github.com/netresearch/ofelia/metrics"
	"github.com/netresearch/ofelia/test"
)

// bootWithConfig boots cmd with an INI file holding ini and a Docker handler
// that uses a mock provider.
func bootWithConfig(t *testing.T, cmd *DaemonCommand, ini string) {
	t.Helper()
	orig := newDockerHandler
	t.Cleanup(func() { newDockerHandler = orig })
	newDockerHandler = func(ctx context.Context, notifier dockerContainersUpdate, logger *slog.Logger,
		cfg *DockerConfig, _ core.DockerProvider,
	) (*DockerHandler, error) {
		return orig(ctx, notifier, logger, cfg, &mockDockerProviderForHandler{})
	}

	cmd.ConfigFile = filepath.Join(t.TempDir(), "config.ini")
	require.NoError(t, os.WriteFile(cmd.ConfigFile, []byte(ini), 0o600))
	require.NoError(t, cmd.boot())
	t.Cleanup(func() {
		_ = cmd.dockerHandler.Shutdown(context.Background())
		if cmd.webServer != nil {
			_ = cmd.webServer.Shutdown(context.Background())
		}
	})
}

func getMetrics(cmd *DaemonCommand) *httptest.ResponseRecorder {
	w := httptest.NewRecorder()
	cmd.webServer.HTTPServer().Handler.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/metrics", nil))
	return w
}

func TestDaemonMetrics_EnabledInConfigFile(t *testing.T) {
	cmd := &DaemonCommand{Logger: test.NewTestLogger(), WebAddr: defaultWebAddr}
	bootWithConfig(t, cmd, "[global]\nenable-web = true\nenable-metrics = true\n")

	w := getMetrics(cmd)
	require.Equal(t, http.StatusOK, w.Code)
	assert.Contains(t, w.Header().Get("Content-Type"), "text/plain; version=0.0.4")
	assert.Contains(t, w.Body.String(), "\nofelia_up 1.000000\n")
}

func TestDaemonMetrics_OffByDefault(t *testing.T) {
	cmd := &DaemonCommand{Logger: test.NewTestLogger(), WebAddr: defaultWebAddr}
	bootWithConfig(t, cmd, "[global]\nenable-web = true\n")

	assert.Equal(t, http.StatusNotFound, getMetrics(cmd).Code)
	assert.Nil(t, cmd.metrics)
	assert.Nil(t, cmd.config.metricsRecorder)
	assert.Nil(t, cmd.dockerHandler.metrics)
}

func TestDaemonMetrics_FlagAndEnvironment(t *testing.T) {
	parse := func(t *testing.T, args ...string) *DaemonCommand {
		t.Helper()
		cmd := &DaemonCommand{Logger: test.NewTestLogger()}
		_, err := flags.NewParser(cmd, flags.None).ParseArgs(args)
		require.NoError(t, err)
		return cmd
	}

	t.Run("flag over config file", func(t *testing.T) {
		cmd := parse(t, "--enable-metrics")
		bootWithConfig(t, cmd, "[global]\nenable-web = true\nenable-metrics = false\n")
		assert.Equal(t, http.StatusOK, getMetrics(cmd).Code)
		assert.True(t, cmd.config.Global.EnableMetrics)
	})
	t.Run("environment", func(t *testing.T) {
		t.Setenv("OFELIA_ENABLE_METRICS", "true")
		cmd := parse(t)
		bootWithConfig(t, cmd, "[global]\nenable-web = true\n")
		assert.Equal(t, http.StatusOK, getMetrics(cmd).Code)
	})
}

func TestDaemonMetrics_NeedsTheWebServer(t *testing.T) {
	logger, handler := test.NewTestLoggerWithHandler()
	cmd := &DaemonCommand{Logger: logger, WebAddr: defaultWebAddr}
	bootWithConfig(t, cmd, "[global]\nenable-metrics = true\n")

	assert.Nil(t, cmd.metrics)
	assert.True(t, handler.HasWarning("enable-metrics has no effect"))
}

// The web server stays off when the config file that may require a login did
// not load; then nothing records metrics either.
func TestDaemonMetrics_UnreadableConfig(t *testing.T) {
	cmd := &DaemonCommand{Logger: test.NewTestLogger(), WebAddr: defaultWebAddr, EnableWeb: true, EnableMetrics: true}
	bootWithConfig(t, cmd, "[global\n")

	assert.Nil(t, cmd.webServer)
	assert.Nil(t, cmd.metrics)
}

// The scheduler and the Docker handler created at boot stay in use after a
// reload, so a job the reload adds is counted; switching the setting takes a
// restart, like enable-web.
func TestDaemonMetrics_SurviveReload(t *testing.T) {
	cmd := &DaemonCommand{Logger: test.NewTestLogger(), WebAddr: defaultWebAddr}
	bootWithConfig(t, cmd, "[global]\nenable-web = true\nenable-metrics = true\n")
	require.NoError(t, cmd.scheduler.Start())
	t.Cleanup(func() { _ = cmd.scheduler.Stop() })

	reloaded := "[global]\nenable-web = true\nenable-metrics = false\nmax-runtime = 1h\n" +
		"[job-local \"added-by-reload\"]\nschedule = @triggered\ncommand = true\n"
	require.NoError(t, os.WriteFile(cmd.ConfigFile, []byte(reloaded), 0o600))
	later := time.Now().Add(time.Minute)
	require.NoError(t, os.Chtimes(cmd.ConfigFile, later, later))
	require.NoError(t, cmd.config.iniConfigUpdate())
	require.False(t, cmd.config.Global.EnableMetrics, "the file was not reloaded")

	require.NoError(t, cmd.scheduler.RunJob(context.Background(), "added-by-reload"))
	require.Eventually(t, func() bool {
		return strings.Contains(getMetrics(cmd).Body.String(), "\nofelia_jobs_total 1.000000\n")
	}, 5*time.Second, 10*time.Millisecond)
	assert.NotContains(t, getMetrics(cmd).Body.String(), "added-by-reload")
}

func TestEnableMetrics_NotSettableByContainerLabel(t *testing.T) {
	assert.NotContains(t, globalLabelAllowList, "enable-metrics")
}

// recorderProvider is a provider that takes a recorder, as the SDK provider.
type recorderProvider struct {
	mockDockerProviderForHandler
	recorder core.MetricsRecorder
}

func (p *recorderProvider) SetMetricsRecorder(r core.MetricsRecorder) { p.recorder = r }

func TestDockerHandler_HandsRecorderToSDKProvider(t *testing.T) {
	stub := &recorderProvider{}
	original := newSDKDockerProvider
	t.Cleanup(func() { newSDKDockerProvider = original })
	newSDKDockerProvider = func() (core.DockerProvider, error) { return stub, nil }

	cfg := newBaseConfig()
	cfg.metricsRecorder = metrics.NewCollector()
	h, err := NewDockerHandler(context.Background(), cfg, test.NewTestLogger(), &DockerConfig{}, nil)
	require.NoError(t, err)
	defer func() { _ = h.Shutdown(context.Background()) }()
	assert.Same(t, cfg.metricsRecorder, stub.recorder)
}

// reconnectProvider fails the first event subscription; the second one
// delivers what the test sends on events.
type reconnectProvider struct {
	mockDockerProviderForHandler
	subscriptions atomic.Int32
	events        chan domain.Event
}

func (p *reconnectProvider) SubscribeEvents(context.Context, domain.EventFilter) (<-chan domain.Event, <-chan error) {
	errCh := make(chan error, 1)
	if p.subscriptions.Add(1) == 1 {
		errCh <- errors.New("connection lost")
	}
	return p.events, errCh
}

func TestDockerHandler_MonitorMetricsAcrossReconnect(t *testing.T) {
	provider := &reconnectProvider{events: make(chan domain.Event)}
	cfg := newBaseConfig()
	collector := metrics.NewCollector()
	collector.InitDefaultMetrics()
	cfg.metricsRecorder = collector
	h, err := NewDockerHandler(context.Background(), cfg, test.NewTestLogger(),
		&DockerConfig{UseEvents: true, PollingFallback: time.Hour}, provider)
	require.NoError(t, err)
	defer func() { _ = h.Shutdown(context.Background()) }()

	has := func(lines ...string) func() bool {
		return func() bool {
			out := collector.Export()
			for _, line := range lines {
				if !strings.Contains(out, "\n"+line+"\n") {
					return false
				}
			}
			return true
		}
	}
	require.Eventually(t, has(
		"ofelia_container_monitor_method 0.000000",
		"ofelia_container_monitor_fallbacks_total 1.000000",
		"ofelia_docker_errors_total 1.000000",
	), 5*time.Second, 5*time.Millisecond)

	provider.events <- domain.Event{}
	provider.events <- domain.Event{}
	require.Eventually(t, has(
		"ofelia_container_monitor_method 1.000000",
		"ofelia_container_monitor_events_total 2.000000",
		"ofelia_container_monitor_fallbacks_total 1.000000",
	), 5*time.Second, 5*time.Millisecond)
}

func TestDockerHandler_MonitorMethodWithoutEvents(t *testing.T) {
	cfg := newBaseConfig()
	collector := metrics.NewCollector()
	collector.InitDefaultMetrics()
	collector.SetGauge("ofelia_container_monitor_method", 1)
	cfg.metricsRecorder = collector
	h, err := NewDockerHandler(context.Background(), cfg, test.NewTestLogger(), &DockerConfig{}, &mockDockerProviderForHandler{})
	require.NoError(t, err)
	defer func() { _ = h.Shutdown(context.Background()) }()
	assert.Contains(t, collector.Export(), "\nofelia_container_monitor_method 0.000000\n")
}
