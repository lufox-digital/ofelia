// Copyright (c) 2026 Lufox Digital GmbH
// SPDX-License-Identifier: MIT

package cli

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"

	"github.com/netresearch/ofelia/core/domain"
)

// A value of the INI file wins over a label of the service container. The five
// settings that tell "not set" from a zero value are pointers, and reading the
// labels must not write through them.
func TestLabelGlobals_DoNotChangeINIValues(t *testing.T) {
	labels := map[string]string{
		"ofelia.enabled": "true", "ofelia.service": "true",
		"ofelia.mail-only-on-error":     "true",
		"ofelia.mail-output-in-body":    "20",
		"ofelia.save-only-on-error":     "true",
		"ofelia.restore-history":        "true",
		"ofelia.webhook-default-preset": "slack",
	}
	const ini = "[global]\nmail-only-on-error = false\nmail-output-in-body = 5\nsave-only-on-error = false\n" +
		"restore-history = false\nwebhook-default-preset = discord\n"
	running := domain.ContainerState{Running: true}
	cfg, reload := bootConfig(t, ini, domain.Container{Name: "ofelia", State: running, Labels: labels})
	check := func(when string) {
		t.Helper()
		g := &cfg.Global
		assert.False(t, *g.MailOnlyOnError, "%s: mail-only-on-error", when)
		assert.Equal(t, 5, *g.MailOutputInBody, "%s: mail-output-in-body", when)
		assert.False(t, *g.SaveOnlyOnError, "%s: save-only-on-error", when)
		assert.False(t, *g.RestoreHistory, "%s: restore-history", when)
		assert.Equal(t, "discord", *g.DefaultPreset, "%s: webhook-default-preset", when)
	}
	check("boot")
	cfg.dockerContainersUpdate([]DockerContainerInfo{{Name: "ofelia", State: running, Labels: labels}})
	check("container event")
	reload(strings.ReplaceAll(ini, "[global]", "; changed\n[global]"))
	check("reload")

	reload("[global]\n")
	assert.True(t, *cfg.Global.MailOnlyOnError, "a label applies when the file does not set the value")
	assert.Equal(t, "slack", *cfg.Global.DefaultPreset)
}
