- `ofelia validate` reports settings of the web UI and pprof with which the
  daemon does not start: `web-auth-enabled` without `web-username`, a port
  outside 0 to 65535 in `web-address` or `pprof-address`, and the same port for
  both.
