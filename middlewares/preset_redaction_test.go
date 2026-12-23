// Copyright (c) 2026 Lufox Digital GmbH
// SPDX-License-Identifier: MIT

package middlewares

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// Whatever goes wrong with a preset URL, the error does not contain the
// credentials in it.
func TestPresetErrors_DoNotContainCredentials(t *testing.T) {
	// Not parallel: modifies the transport factory
	SetTransportFactoryForTest(func() *http.Transport { return http.DefaultTransport.(*http.Transport).Clone() })
	defer SetTransportFactoryForTest(NewSafeTransport)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/missing.yaml" {
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer server.Close()
	closed := httptest.NewServer(nil)
	closed.Close()
	withUser := func(url string) string {
		return strings.Replace(url, "http://", "http://user-secret:pass-secret@", 1)
	}

	for name, tc := range map[string]struct {
		preset string
		remote bool
		want   string
	}{
		"remote presets disabled": {"https://user-secret:pass-secret@example.com/a.yaml?token=query-secret", false, "example.com/a.yaml"},
		"connection refused":      {withUser(closed.URL) + "/a.yaml?token=query-secret", true, "fetch preset from"},
		"HTTP error":              {withUser(server.URL) + "/missing.yaml?query-secret", true, "HTTP 404"},
		"not a preset":            {withUser(server.URL) + "/a.yaml?token=query-secret", true, "parse preset from"},
		"invalid URL":             {"https://user-secret:pass-secret/@example.com/%zz?token=query-secret", true, "invalid"},
		"unknown scheme":          {"ftp://user-secret:pass-secret@example.com/a.yaml", true, "not found"},
		"untrusted GitHub source": {"gh:org/repo/a.yaml?token=query-secret", true, "gh:org/repo/a.yaml"},
	} {
		t.Run(name, func(t *testing.T) {
			global := DefaultWebhookGlobalConfig()
			global.AllowRemotePresets = tc.remote
			global.PresetCacheDir = t.TempDir()
			_, err := NewWebhook(&WebhookConfig{Name: "a", Preset: tc.preset, URL: "https://example.com"}, NewPresetLoader(global))
			require.Error(t, err)
			assert.Contains(t, err.Error(), tc.want)
			assert.NotContains(t, err.Error(), "-secret")
		})
	}
}
