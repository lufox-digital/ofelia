- `max-retries` no longer repeats a failed `job-local` while a process that it
  started still runs in its process group, except on Windows, where Ofelia
  cannot see such processes.
- `ofelia doctor` fails when a Compose project is rejected, as `ofelia validate`
  does, and counts the jobs of Compose projects.
