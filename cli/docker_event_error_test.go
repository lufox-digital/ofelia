// Copyright (c) 2026 Lufox Digital GmbH
// SPDX-License-Identifier: MIT

package cli

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/netresearch/ofelia/core/domain"
	"github.com/netresearch/ofelia/metrics"
	"github.com/netresearch/ofelia/test"
)

// The Docker adapter buffers a stream error and then closes both channels, so
// both are ready at once and select picks either. The error counts each time,
// and the reconnect waits longer after it.
func TestProcessEventStream_ErrorWithClosedEventChannel(t *testing.T) {
	t.Parallel()
	const streams = 100
	collector := metrics.NewCollector()
	collector.InitDefaultMetrics()
	h := &DockerHandler{ctx: context.Background(), logger: test.NewTestLogger(), metrics: collector}
	h.recordMonitorMethod(true)

	for range streams {
		eventCh, errCh := make(chan domain.Event), make(chan error, 1)
		errCh <- errors.New("connection lost")
		close(errCh)
		close(eventCh)
		reconnect, backoff := h.processEventStream(eventCh, errCh, time.Microsecond, time.Second, 2)
		require.True(t, reconnect)
		require.Equal(t, 2*time.Microsecond, backoff)
	}
	out := collector.Export()
	require.Contains(t, out, "\nofelia_docker_errors_total 100.000000\n")
	require.Contains(t, out, "\nofelia_container_monitor_method 0.000000\n")
}

// A stream that ends without an error reconnects at once and is no failure.
func TestProcessEventStream_CleanEnd(t *testing.T) {
	t.Parallel()
	collector := metrics.NewCollector()
	collector.InitDefaultMetrics()
	h := &DockerHandler{ctx: context.Background(), logger: test.NewTestLogger(), metrics: collector}
	for _, closeErrCh := range []bool{true, false} {
		eventCh, errCh := make(chan domain.Event), make(chan error)
		if closeErrCh {
			close(errCh)
		}
		close(eventCh)
		reconnect, backoff := h.processEventStream(eventCh, errCh, time.Hour, time.Hour, 2)
		require.True(t, reconnect)
		require.Equal(t, time.Hour, backoff)
	}
	require.Contains(t, collector.Export(), "\nofelia_docker_errors_total 0.000000\n")
}
