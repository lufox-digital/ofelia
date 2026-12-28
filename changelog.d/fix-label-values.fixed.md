- Container labels are checked for host settings by the same rule by which they are read. Before, the
  spelling of an option made a difference, and a job could get a setting that needs
  `allow-host-jobs-from-labels` although it was off
- Label jobs that need `allow-host-jobs-from-labels` could stay after the setting was switched off. The
  reload that switches it off now removes them, and logs each one
- One wrong label value could stop the label jobs of all containers, for example a `max-runtime` for all
  jobs that is no duration. It now affects only its own job. A job with a wrong label keeps the
  definition that the same container gave it before, the log names the container and the label, and
  the health check reports the job
