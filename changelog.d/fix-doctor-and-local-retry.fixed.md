- `max-retries` no longer repeats a failed `job-local` while a process that it
  started still runs in its process group, except on Windows, where Ofelia
  cannot see such processes.
