// Copyright (c) 2026 Lufox Digital GmbH
// SPDX-License-Identifier: MIT

package core_test

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/netresearch/ofelia/core"
	"github.com/netresearch/ofelia/core/adapters/mock"
	"github.com/netresearch/ofelia/core/domain"
)

type waitMetrics struct {
	testMetrics
	waits []float64
}

func (m *waitMetrics) RecordContainerWaitDuration(seconds float64) {
	m.waits = append(m.waits, seconds)
}

func TestSDKDockerProvider_SetMetricsRecorder(t *testing.T) {
	t.Parallel()
	recorder := &waitMetrics{}
	provider := core.NewSDKDockerProviderFromClient(mock.NewDockerClient(), nil, nil)
	provider.SetMetricsRecorder(recorder)

	require.NoError(t, provider.Ping(context.Background()))
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	provider.SubscribeEvents(ctx, domain.EventFilter{})

	assert.Equal(t, []string{"ping", "subscribe_events"}, recorder.operations)
}

func TestSDKDockerProvider_RecordsContainerWait(t *testing.T) {
	t.Parallel()

	t.Run("exit", func(t *testing.T) {
		t.Parallel()
		recorder := &waitMetrics{}
		client := mock.NewDockerClient()
		client.Containers().(*mock.ContainerService).OnWait = func(context.Context, string) (<-chan domain.WaitResponse, <-chan error) {
			respCh, errCh := make(chan domain.WaitResponse, 1), make(chan error)
			go func() {
				time.Sleep(20 * time.Millisecond)
				respCh <- domain.WaitResponse{}
			}()
			return respCh, errCh
		}
		_, err := core.NewSDKDockerProviderFromClient(client, nil, recorder).WaitContainer(context.Background(), "id")
		require.NoError(t, err)
		require.Len(t, recorder.waits, 1)
		assert.GreaterOrEqual(t, recorder.waits[0], 0.02)
		assert.Empty(t, recorder.errors)
	})

	t.Run("closed without a response", func(t *testing.T) {
		t.Parallel()
		recorder := &waitMetrics{}
		client := mock.NewDockerClient()
		client.Containers().(*mock.ContainerService).OnWait = func(context.Context, string) (<-chan domain.WaitResponse, <-chan error) {
			respCh, errCh := make(chan domain.WaitResponse), make(chan error)
			close(respCh)
			return respCh, errCh
		}
		_, err := core.NewSDKDockerProviderFromClient(client, nil, recorder).WaitContainer(context.Background(), "id")
		require.Error(t, err)
		assert.Len(t, recorder.waits, 1)
		assert.Equal(t, []string{"wait_container"}, recorder.errors)
	})
}
