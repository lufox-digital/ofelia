// Copyright (c) 2026 Lufox Digital GmbH
// SPDX-License-Identifier: MIT

package cli

import (
	"bytes"
	"encoding/json"
	"log/slog"
	"net/http"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// A preset can be a URL that holds credentials. Neither the web API nor the
// log shows them; the rest of the URL and a plain preset name stay visible.
func TestPresetURL_CredentialsAreNotShown(t *testing.T) {
	const url = "https://user-secret:pass-secret@presets.example.com/a.yaml?token=query-secret"
	cfg, reload := bootConfig(t, iniJob("ini", succeedingCommand))
	var logged bytes.Buffer
	cfg.logger = slog.New(slog.NewTextHandler(&logged, nil))
	reload("[global]\nwebhook-webhooks = remote, plain\nwebhook-default-preset = " + url +
		"\nwebhook-trusted-preset-sources = gh:org/*, gh:org/repo/a.yaml?token=query-secret , " + url + "\n" +
		"[webhook \"remote\"]\npreset = " + url + "\n[webhook \"plain\"]\npreset = json-post\nurl = https://example.com/\n" +
		iniJob("ini", succeedingCommand))

	c := daemonFor(t, cfg)
	outputs := map[string]string{"log": logged.String()}
	for _, path := range []string{"/api/config", "/api/dashboard"} {
		rec := request(c, http.MethodGet, path, "")
		require.Equal(t, http.StatusOK, rec.Code, path)
		outputs[path] = rec.Body.String()
		assert.Contains(t, outputs[path], `"json-post"`, path)
		assert.Contains(t, outputs[path],
			`"gh:org/*, gh:org/repo/a.yaml?redacted , https://presets.example.com/a.yaml?redacted"`, path)
	}
	for name, out := range outputs {
		assert.Contains(t, out, "presets.example.com/a.yaml", name)
		for _, secret := range []string{"user-secret", "pass-secret", "query-secret"} {
			assert.NotContains(t, out, secret, name)
		}
	}
	assert.Equal(t, url, cfg.WebhookConfigs.Webhooks["remote"].Preset, "the configuration keeps the URL")
	assert.Equal(t, url, *cfg.Global.DefaultPreset)
}

// Without a preset URL the encoding is that of the plain structure.
func TestConfigJSON_ChangesPresetURLsOnly(t *testing.T) {
	cfg, _ := bootConfig(t, "[global]\nwebhook-default-preset = slack\nwebhook-trusted-preset-sources = gh:a/*, gh:b/*\n"+
		"[webhook \"a\"]\npreset = discord\nid = i\nsecret = s\n"+iniJob("ini", succeedingCommand))
	want, err := json.Marshal((*plainConfig)(cfg))
	require.NoError(t, err)
	got, err := json.Marshal(cfg)
	require.NoError(t, err)
	assert.Equal(t, string(want), string(got))
}
