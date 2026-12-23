- **BREAKING:** The deprecated options `slack-webhook`, `poll-interval` and
  `no-poll` are removed, with `slack-only-on-error`, which only affected
  `slack-webhook`, and the flags and variables `--docker-poll-interval`,
  `OFELIA_POLL_INTERVAL`, `--docker-no-poll` and `OFELIA_DOCKER_NO_POLL`. In an INI
  file, a container label or the environment, a removed option is ignored: the
  jobs keep running, an error in the log names the option, its place and its
  replacement. `ofelia doctor` fails if the INI file or the environment sets
  one; it does not check container labels. A removed flag stops the daemon at
  start; both flags had no effect in v1.x. A change of the `[docker]` settings
  needs a restart. Migration:

  - `slack-webhook = https://hooks.slack.com/services/T0/B0/XXX` in `[global]`
    becomes `webhook-webhooks = slack` in `[global]` and a section
    `[webhook "slack"]` with `preset = slack`, `id = T0/B0`, `secret = XXX` and
    `trigger = always`. In a job section it becomes `webhooks = slack`. As labels,
    `ofelia.webhook.slack.*` goes on the service container.
  - `slack-only-on-error = true` becomes `trigger = error` in the webhook section.
  - `poll-interval = 30s` becomes `config-poll-interval = 30s` and
    `polling-fallback = 30s` in `[docker]`; with `events = false` also
    `docker-poll-interval = 30s`, unless they are already set to something other
    than the default.
  - `no-poll = true` becomes `docker-poll-interval = 0` and `polling-fallback = 0`
    in `[docker]`.
  - `poll-interval = 0` and `no-poll = false` had no effect; delete them.

  A job's `webhooks` add to the global ones; a job's `slack-webhook` replaced the
  global one. See
  [Options removed in v2.0.0](https://github.com/lufox-digital/ofelia/blob/main/docs/CONFIGURATION.md#options-removed-in-v200)
  ([#1050](https://github.com/lufox-digital/ofelia/pull/1050)).
