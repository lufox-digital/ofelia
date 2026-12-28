- A reload that changes the type of a job under the same name, for example from `[job-local "greet"]`
  to `[job-exec "greet"]`, replaces the job and keeps its pause. Before, 10 of the 20 possible
  changes lost the job until a restart or another change of its definition, and each of the 20 lost
  the pause. If the new definition is refused, the old job keeps running. This holds for the config file
  and for container labels ([#1103](https://github.com/lufox-digital/ofelia/issues/1103))
