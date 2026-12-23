- `ofelia validate` reports all errors of a file in one run and says which of
  them the daemon tolerates. Before, a rejected Compose project, a strict
  validation error or an invalid `log-level` hid the errors after it, such as a
  `job-compose` with a refused file path. It also reports a job that the daemon
  schedules but whose every run fails, such as a `job-compose` with a pipe in its
  command. An error in a setting such as `email-to` now names its job
  ([#1059](https://github.com/lufox-digital/ofelia/issues/1059)).
