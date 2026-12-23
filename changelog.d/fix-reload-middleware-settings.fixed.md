- A reload applies a change of a job's `no-overlap`, `save-*`, `smtp-*`,
  `email-*` and `mail-*` settings when nothing else in the job changes, for jobs
  from the INI file and from container labels. The job is not registered again:
  it keeps its history, its pause and a run in progress. A changed `[global]`
  value in the INI file reaches the jobs that inherit it: INI jobs with the
  reload, label jobs with the next container event
  ([#1055](https://github.com/lufox-digital/ofelia/issues/1055)).
