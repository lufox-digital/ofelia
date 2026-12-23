// Copyright (c) 2026 Lufox Digital GmbH
// SPDX-License-Identifier: MIT

package cli

import (
	"encoding/json"
	"fmt"
	"maps"
	"strings"

	"github.com/netresearch/ofelia/middlewares"
)

// plainConfig is Config without its MarshalJSON.
type plainConfig Config

// MarshalJSON encodes the configuration for the web API and for the commands
// that print it. A preset URL is encoded without its credentials; every other
// field that holds a credential is excluded by its tag.
func (c *Config) MarshalJSON() ([]byte, error) {
	global := c.Global
	if global.DefaultPreset != nil {
		global.DefaultPreset = new(middlewares.RedactPreset(*global.DefaultPreset))
	}
	sources := strings.Split(global.TrustedPresetSources, ",")
	for i, source := range sources {
		// The spaces around an entry are not part of it.
		entry := strings.TrimSpace(source)
		sources[i] = strings.Replace(source, entry, middlewares.RedactPreset(entry), 1)
	}
	global.TrustedPresetSources = strings.Join(sources, ",")

	webhooks := c.WebhookConfigs
	if webhooks != nil {
		redacted := *webhooks
		if redacted.Global != nil {
			redacted.Global = &global.WebhookGlobalConfig
		}
		redacted.Webhooks = maps.Clone(webhooks.Webhooks)
		for name, wh := range redacted.Webhooks {
			if wh != nil {
				own := *wh
				own.Preset = middlewares.RedactPreset(own.Preset)
				redacted.Webhooks[name] = &own
			}
		}
		webhooks = &redacted
	}

	// The outer fields replace those of plainConfig and keep their position.
	out, err := json.Marshal(struct {
		Global any
		*plainConfig
		WebhookConfigs *WebhookConfigs
	}{global, (*plainConfig)(c), webhooks})
	if err != nil {
		return nil, fmt.Errorf("encode configuration: %w", err)
	}
	return out, nil
}
