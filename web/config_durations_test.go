// Copyright (c) 2025-2026 Lufox Digital GmbH
// SPDX-License-Identifier: MIT

package web

import (
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

type durInner struct {
	Poll    time.Duration
	Count   int
	Renamed time.Duration `json:"renamedPoll"`
}

// DurEmbedded is exported so that its embedding is promoted the way
// encoding/json promotes an exported embedded struct.
type DurEmbedded struct {
	Timeout time.Duration
}

type durJob struct {
	MaxRuntime time.Duration
}

type durCfg struct {
	DurEmbedded
	Global    durInner
	Ptr       *durInner
	NilPtr    *durInner
	Nested    struct{ Hooks map[string]durInner }
	Plain     map[string]time.Duration
	Skipped   time.Duration `json:"-"`
	hidden    time.Duration //nolint:unused // proves unexported fields are skipped
	Name      string
	LocalJobs map[string]*durJob
}

// configDurationPaths must name exactly the keys under which encoding/json
// writes a time.Duration: each listed path resolves to a number in the
// encoded config, and no Duration in the encoded config is missing.
func TestConfigDurationPaths_MatchTheEncodedConfig(t *testing.T) {
	t.Parallel()
	cfg := &durCfg{
		DurEmbedded: DurEmbedded{Timeout: time.Second},
		Global:      durInner{Poll: 10 * time.Second, Renamed: time.Minute},
		Ptr:         &durInner{Poll: time.Hour},
		Plain:       map[string]time.Duration{"a": time.Millisecond},
		Skipped:     time.Hour,
		LocalJobs:   map[string]*durJob{"j": {MaxRuntime: time.Hour}},
	}
	cfg.Nested.Hooks = map[string]durInner{"slack": {Poll: 2 * time.Second}}
	got := configDurationPaths(cfg)
	assert.Equal(t, []string{
		"Global.Poll",
		"Global.renamedPoll",
		"Nested.Hooks.slack.Poll",
		"Nested.Hooks.slack.renamedPoll",
		"Plain.a",
		"Ptr.Poll",
		"Ptr.renamedPoll",
		"Timeout",
	}, got)

	raw, err := json.Marshal(cfg)
	require.NoError(t, err)
	var doc map[string]any
	require.NoError(t, json.Unmarshal(raw, &doc))
	for _, p := range got {
		var cur any = doc
		for _, part := range strings.Split(p, ".") {
			m, ok := cur.(map[string]any)
			require.True(t, ok, "path %s: %s is not an object", p, part)
			cur, ok = m[part]
			require.True(t, ok, "path %s: key %s missing in the encoded config", p, part)
		}
		_, isNum := cur.(float64)
		assert.True(t, isNum, "path %s must hold a number", p)
	}
}

// A nil config has no duration paths.
func TestConfigDurationPaths_Nil(t *testing.T) {
	t.Parallel()
	assert.Nil(t, configDurationPaths(nil))
}
