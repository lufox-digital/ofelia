// Copyright (c) 2026 Lufox Digital GmbH
// SPDX-License-Identifier: MIT

package middlewares

import (
	"bytes"
	"errors"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/netresearch/ofelia/core"
)

// The path of a webhook URL is a secret for services such as Slack, so no log
// line of a delivery contains it, whether the delivery works or not.
func TestWebhook_LogsDoNotContainTheURL(t *testing.T) {
	// Not parallel: modifies global security config
	SetTransportFactoryForTest(func() *http.Transport { return http.DefaultTransport.(*http.Transport).Clone() })
	defer SetTransportFactoryForTest(NewSafeTransport)

	const secret = "path-secret"
	server := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {}))
	defer server.Close()
	closed := httptest.NewServer(nil)
	closed.Close()

	for name, tc := range map[string]struct {
		config WebhookConfig
		scheme string
		want   string
	}{
		"sent":                {WebhookConfig{URL: server.URL + "/" + secret}, "", "sent successfully"},
		"connection refused":  {WebhookConfig{URL: closed.URL + "/" + secret}, "", "post: dial tcp"},
		"invalid URL":         {WebhookConfig{URL: "http://127.0.0.1/" + secret + "\x7f"}, "", "parse: net/url: invalid control character"},
		"unreplaced variable": {WebhookConfig{Secret: secret}, "https://example.com/{secret}/{other}", "unreplaced variables"},
	} {
		t.Run(name, func(t *testing.T) {
			var logged bytes.Buffer
			sh := core.NewScheduler(slog.New(slog.NewTextHandler(&logged, &slog.HandlerOptions{Level: slog.LevelDebug})))
			config := tc.config
			config.Name, config.Trigger, config.Timeout = "test", TriggerError, 5*time.Second
			config.RetryCount, config.RetryDelay = 1, time.Millisecond
			hook := &Webhook{
				Config: &config,
				Preset: &Preset{Name: "test", Method: http.MethodPost, URLScheme: tc.scheme, Body: "{}"},
				Client: &http.Client{Transport: TransportFactory()},
			}
			job := &TestJob{}
			job.Name = "job"
			e, err := core.NewExecution()
			require.NoError(t, err)
			ctx := core.NewContext(sh, job, e)
			ctx.Start()
			ctx.Stop(errors.New("exit 1"))
			_ = hook.Run(ctx)

			assert.Contains(t, logged.String(), tc.want)
			assert.NotContains(t, logged.String(), secret)
		})
	}
}

// Every kind of notification ends the cooldown after a success, also when it
// reports errors only: a job may have just one of them.
func TestShouldNotify_SuccessEndsCooldownOnEveryChannel(t *testing.T) {
	t.Parallel()
	onlyErrors := true
	for name, build := range map[string]func(*NotificationDedup) core.Middleware{
		"webhook": func(d *NotificationDedup) core.Middleware {
			return &Webhook{Config: &WebhookConfig{Name: "a", Trigger: TriggerError, Dedup: d}}
		},
		"mail": func(d *NotificationDedup) core.Middleware {
			return &Mail{MailConfig: MailConfig{MailOnlyOnError: &onlyErrors, Dedup: d}}
		},
		"slack": func(d *NotificationDedup) core.Middleware {
			return &Slack{SlackConfig: SlackConfig{SlackOnlyOnError: &onlyErrors, Dedup: d}}
		},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			dedup := NewNotificationDedup(time.Hour)
			job := &TestJob{}
			job.Name = "job"
			run := func(result error) *core.Context {
				e, err := core.NewExecution()
				require.NoError(t, err)
				ctx := core.NewContext(core.NewScheduler(newDiscardLogger()), job, e)
				ctx.Start()
				ctx.Stop(result)
				return ctx
			}
			require.True(t, dedup.ShouldNotify(run(errors.New("exit 1"))))
			_ = build(dedup).Run(run(nil))
			assert.Zero(t, dedup.Len())
		})
	}
}

// A mail that was not sent does not count for the cooldown, as for a webhook.
func TestMail_FailedDeliveryIsNotCounted(t *testing.T) {
	t.Parallel()
	dedup := NewNotificationDedup(time.Hour)
	mail := &Mail{MailConfig: MailConfig{SMTPHost: "127.0.0.1", SMTPPort: 1, EmailTo: "a@example.com", EmailFrom: "b@example.com", Dedup: dedup}}
	job := &TestJob{}
	job.Name = "job"
	e, err := core.NewExecution()
	require.NoError(t, err)
	ctx := core.NewContext(core.NewScheduler(newDiscardLogger()), job, e)
	ctx.Start()
	ctx.Stop(errors.New("exit 1"))
	_ = mail.Run(ctx)
	assert.Zero(t, dedup.Len())
}
