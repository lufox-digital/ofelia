- Errors about the configuration do not contain values that can be secrets. A
  validation error of `smtp-user`, `smtp-password`, `web-password-hash` or
  `web-secret-key` hides the value. An error for a line of the INI file that
  cannot be parsed gives its number, if it is certain, and not its text. A warning
  for an unknown key with white space in it, such as a password without its `=`,
  hides the text after the white space. The error for a Compose project that does
  not load names the job or resource, or the kind of error and a command that
  shows the details, and does not quote the Compose files or the env files. All of them appeared in the log of
  the daemon and in the output of `ofelia validate` and `ofelia doctor`.
