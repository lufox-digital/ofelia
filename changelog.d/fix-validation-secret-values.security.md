- Validation errors no longer contain the value of a secret setting:
  `smtp-user`, `smtp-password`, `web-password-hash` and `web-secret-key`. An
  error for a line of the INI file that cannot be parsed gives the number of the
  line and not its text. Both appeared in the log of the daemon and in the output
  of `ofelia validate` and `ofelia doctor`.
