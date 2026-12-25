// Copyright (c) 2026 Lufox Digital GmbH
// SPDX-License-Identifier: MIT

package web

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/netresearch/ofelia/metrics"
)

func newMetricsTestServer(t *testing.T) (*Server, *metrics.Collector) {
	t.Helper()
	srv, _ := newAuthTestServer(t)
	mc := metrics.NewCollector()
	mc.InitDefaultMetrics()
	srv.RegisterMetricsEndpoint(mc)
	return srv, mc
}

func TestMetricsEndpoint_ReadableWithoutLogin(t *testing.T) {
	t.Parallel()
	srv, _ := newMetricsTestServer(t)

	w := httptest.NewRecorder()
	srv.HTTPServer().Handler.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/metrics", nil))
	require.Equal(t, http.StatusOK, w.Code)
	assert.Contains(t, w.Body.String(), "# TYPE ofelia_up gauge\n")
}

func TestMetricsEndpoint_AddsOnePublicRoute(t *testing.T) {
	t.Parallel()
	srv, hc := newAuthTestServer(t)
	patterns := func() []string {
		var out []string
		for _, rt := range srv.routes(hc, nil) {
			if rt.public {
				out = append(out, rt.pattern)
			}
		}
		return out
	}
	before := patterns()
	assert.NotContains(t, before, "/metrics")

	srv.RegisterMetricsEndpoint(metrics.NewCollector())
	assert.ElementsMatch(t, append(before, "/metrics"), patterns())
}

func TestMetricsEndpoint_AbsentByDefault(t *testing.T) {
	t.Parallel()
	srv, _ := newAuthTestServer(t)
	assert.Equal(t, http.StatusNotFound, requestFrom(srv.HTTPServer().Handler, "/metrics", "192.0.2.20:1"))
}

// Either registration keeps what the other one added.
func TestMetricsEndpoint_RegistrationOrder(t *testing.T) {
	t.Parallel()
	srv, _ := newMetricsTestServer(t)
	for _, path := range []string{"/live", "/metrics"} {
		assert.Equal(t, http.StatusOK, requestFrom(srv.HTTPServer().Handler, path, "192.0.2.21:1"), path)
	}
	hc := NewHealthChecker(nil, nil, "test")
	t.Cleanup(hc.Stop)
	srv.RegisterHealthEndpoints(hc)
	for _, path := range []string{"/live", "/metrics"} {
		assert.Equal(t, http.StatusOK, requestFrom(srv.HTTPServer().Handler, path, "192.0.2.21:1"), path)
	}
}

// The rate limiter counts a scrape like a request of /health, and the request
// metrics include the requests that auth or the limiter answered.
func TestMetricsEndpoint_RateLimitAndRequestCount(t *testing.T) {
	t.Parallel()
	srv, mc := newMetricsTestServer(t)
	h := srv.HTTPServer().Handler
	const addr = "192.0.2.22:1"

	require.Equal(t, http.StatusUnauthorized, requestFrom(h, "/api/jobs", addr))
	for range 99 {
		require.Equal(t, http.StatusOK, requestFrom(h, "/metrics", addr))
	}
	require.Equal(t, http.StatusTooManyRequests, requestFrom(h, "/metrics", addr))

	out := mc.Export()
	assert.Contains(t, out, "\nofelia_http_requests_total 101.000000\n")
	assert.Contains(t, out, "\nofelia_http_request_duration_seconds_count 101\n")
}
