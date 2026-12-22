- **Jobs from the web API and the state file send the global webhooks.** Webhooks
  named in `[global] webhook-webhooks` were attached to jobs from the INI file and
  from labels only. A reload that changes `[global]` now also updates the
  mail, save and Slack settings of these jobs.
- **`notification-cooldown` applies to webhooks.** Webhooks reported every repeated
  error, although the option suppressed them for mail and Slack. Each webhook has
  a cooldown of its own. A reload also no longer drops the cooldown from the
  global mail and Slack settings. If a receiver needs a signal for every failed
  run, such as Healthchecks, leave `notification-cooldown` at `0`.
- **New and changed `[webhook "name"]` sections take effect on reload.** The first
  webhook of a running daemon, and a changed URL, secret or trigger, were
  ignored without a message until a restart, and a further webhook did not reach
  jobs whose own section had not changed.
