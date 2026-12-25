- `max-retries` no longer repeats a failed `job-local` while a process that it
  started still runs in its process group, except on Windows, where Ofelia
  cannot see such processes.
- `ofelia doctor` fails when a Compose project is rejected, as `ofelia validate`
  does, and counts the jobs of Compose projects.
- A reload keeps the previous definition of a webhook when the changed one cannot
  be built, and logs an error. The jobs lost that notification before.
- A run that a reload cancels at its very end no longer starts a job that only
  the new definition names in `on-success` or `on-failure`.
- `ofelia validate` no longer looks up host names to decide whether
  `web-address` and `pprof-address` use the same port, and accepts one link-local
  IPv6 address with two different zones.
- The error for a Compose project that does not load says that its check command
  is for a POSIX shell, and after a timeout Ofelia no longer reads the files
  again to find the reason.
- The validation error for `email-to` and `email-from` names the position of the
  invalid address in the list.
