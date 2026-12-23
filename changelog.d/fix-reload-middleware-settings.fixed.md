- A reload applies a change of a job's `no-overlap`, `save-*`, `smtp-*`,
  `email-*` and `mail-*` settings when nothing else in the job changes, for jobs
  from the INI file and from container labels. This includes values that the job
  inherits from `[global]`. The job is not registered again: it keeps its
  history, its pause and a run in progress
  ([#1055](https://github.com/lufox-digital/ofelia/issues/1055)).
