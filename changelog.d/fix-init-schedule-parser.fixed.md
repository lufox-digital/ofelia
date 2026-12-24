- `ofelia init` accepts the same schedules as the daemon: also those with
  seconds or a year, `@triggered`, `@manual` and `@none`, `L`, `#n` and `H`. It
  refuses an `@every` without a valid duration or below one second, and a shell
  command of spaces only, with which the daemon leaves the job out.
