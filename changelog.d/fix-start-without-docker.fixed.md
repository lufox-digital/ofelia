- The daemon starts without Docker if the config file has only `job-local` jobs, the default Docker
  socket does not exist, and no setting asks for Docker. The
  [README](https://github.com/lufox-digital/ofelia#for-local-jobs-only-job-local) lists the
  conditions. It logs a warning, and it loads no jobs from container labels until a restart with
  Docker. Before, it stopped with "failed to connect to Docker daemon"
  ([#1049](https://github.com/lufox-digital/ofelia/issues/1049))
