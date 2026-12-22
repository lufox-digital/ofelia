- **Some schedules are now refused.** A field with a range that starts with
  `*` or `?`, such as `0 *-5 * * *`, and a field of commas only, such as
  `* , * * *`, are errors. The range ran as a plain `*`, and the field of
  commas never matched. A job with such a schedule is not scheduled, its error
  is logged and the health check lists it; with `enable-strict-validation` the
  configuration does not load. Write `*` or the range you meant, such as
  `0 0-5 * * *`. `ofelia doctor` of the new version finds these schedules.
- Update go-cron from 0.19.0 to
  [0.20.0](https://github.com/lufox-digital/go-cron/releases/tag/v0.20.0). An
  invalid schedule is reported with every mistake counted, the field and the
  valid values: `"60 * * * *": minute: 60 is out of range, valid values are 0
  through 59`.
- A workflow that a scheduler stop interrupts is recorded with the status
  `canceled`, so `ofelia_workflow_completions_total` and
  `ofelia_workflow_job_results_total` count it and its jobs.
