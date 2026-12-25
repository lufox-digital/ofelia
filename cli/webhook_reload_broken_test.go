// Copyright (c) 2026 Lufox Digital GmbH
// SPDX-License-Identifier: MIT

package cli

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/netresearch/ofelia/core/domain"
	"github.com/netresearch/ofelia/test"
)

// A reload with a webhook that cannot be built keeps the one that works, and
// takes the corrected one over.
func TestReload_BrokenWebhookKeepsThePreviousOne(t *testing.T) {
	r := newWebhookReceiver(t)
	job := iniJob("job", failingCommand) + "webhooks = a\n"
	cfg, reload := bootConfig(t, r.section("a", "old", "error")+job)
	logger, handler := test.NewTestLoggerWithHandler()
	cfg.logger = logger
	runRegistered(t, cfg, "job")
	assert.Equal(t, map[string]int{"/old": 1}, r.take())

	// The slack preset needs an id and a secret.
	reload("[webhook \"a\"]\npreset = slack\n" + job)
	runRegistered(t, cfg, "job")
	assert.Equal(t, map[string]int{"/old": 1}, r.take(), "after the reload with the broken webhook")
	assert.True(t, handler.HasError("changed webhook cannot be built"))

	reload(r.section("a", "new", "error") + job)
	runRegistered(t, cfg, "job")
	assert.Equal(t, map[string]int{"/new": 1}, r.take(), "after the reload with the corrected webhook")
}

// An INI section has precedence over a container label. One that cannot be built
// takes the name over on a reload as at boot, so the label's destination gets
// nothing more, also after the labels are read again.
func TestReload_BrokenWebhookReplacesALabelWebhook(t *testing.T) {
	r := newWebhookReceiver(t)
	job := iniJob("job", failingCommand) + "webhooks = a\n"
	broken := "[webhook \"a\"]\npreset = slack\n" + job
	running := domain.ContainerState{Running: true}
	labels := map[string]string{
		"ofelia.enabled": "true", "ofelia.service": "true", "ofelia.webhook.a.url": r.url + "/label",
	}
	container := domain.Container{Name: "ofelia", State: running, Labels: labels}

	cfg, reload := bootConfig(t, job, container)
	runRegistered(t, cfg, "job")
	require.Equal(t, map[string]int{"/label": 1}, r.take(), "before the reload")

	reload(broken)
	runRegistered(t, cfg, "job")
	assert.Empty(t, r.take(), "after the reload")
	cfg.dockerContainersUpdate([]DockerContainerInfo{{Name: "ofelia", State: running, Labels: labels}})
	runRegistered(t, cfg, "job")
	assert.Empty(t, r.take(), "after the labels are read again")

	booted, _ := bootConfig(t, broken, container)
	runRegistered(t, booted, "job")
	assert.Empty(t, r.take(), "at boot")
}
