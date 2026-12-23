// Copyright (c) 2026 Lufox Digital GmbH
// SPDX-License-Identifier: MIT

package docker

import (
	"bytes"
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/netresearch/ofelia/core/domain"
)

// An exec that failed before the daemon started a process may be repeated; one
// whose process may still be running may not.
func TestExecServiceAdapter_Run_MarksUnrepeatableErrors(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name          string
		createStatus  int
		startStatus   int    // 101 upgrades the connection
		stream        string // sent after the upgrade
		inspectStatus int
		unrepeatable  bool
	}{
		{"create refused", http.StatusConflict, 0, "", 0, false},
		{"start refused, container paused", http.StatusCreated, http.StatusConflict, "", 0, false},
		{"start refused, exec gone", http.StatusCreated, http.StatusNotFound, "", 0, false},
		{"start failed", http.StatusCreated, http.StatusInternalServerError, "", 0, true},
		{"output stream broke", http.StatusCreated, http.StatusSwitchingProtocols, "\x09\x00\x00\x00\x00\x00\x00\x01x", http.StatusOK, true},
		{"exit code unknown", http.StatusCreated, http.StatusSwitchingProtocols, "", http.StatusInternalServerError, true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				w.Header().Set("Content-Type", "application/json")
				switch {
				case strings.HasSuffix(r.URL.Path, "/containers/c1/exec"):
					w.WriteHeader(tt.createStatus)
					_, _ = w.Write([]byte(`{"Id":"exec-123","message":"refused"}`))
				case strings.HasSuffix(r.URL.Path, "/exec/exec-123/start"):
					if tt.startStatus != http.StatusSwitchingProtocols {
						w.WriteHeader(tt.startStatus)
						_, _ = w.Write([]byte(`{"message":"refused"}`))
						return
					}
					conn, buf, err := w.(http.Hijacker).Hijack()
					if err != nil {
						t.Errorf("hijack: %v", err)
						return
					}
					_, _ = buf.WriteString("HTTP/1.1 101 UPGRADED\r\nContent-Type: application/vnd.docker.raw-stream\r\n" +
						"Connection: Upgrade\r\nUpgrade: tcp\r\n\r\n" + tt.stream)
					_ = buf.Flush()
					_ = conn.Close()
				default:
					w.WriteHeader(tt.inspectStatus)
					_, _ = w.Write([]byte(`{"ID":"exec-123","ExitCode":0}`))
				}
			}))
			t.Cleanup(srv.Close)

			adapter := &ExecServiceAdapter{client: newSDKClientForStubServer(t, srv)}
			var out bytes.Buffer
			_, err := adapter.Run(context.Background(), "c1", &domain.ExecConfig{Cmd: []string{"true"}, AttachStdout: true}, &out, &out)
			require.Error(t, err)
			assert.Equal(t, tt.unrepeatable, domain.IsUnrepeatable(err), "%v", err)
		})
	}
}
