- **A value in the INI file wins over a container label.** A label on the
  service container overwrote `mail-only-on-error`, `mail-output-in-body`,
  `save-only-on-error`, `restore-history` and `webhook-default-preset` although
  the INI file set them.
- **Credentials in a preset URL are no longer shown.** The log, `/api/config`,
  `ofelia config` and `ofelia validate` show the URL without its user info and
  query.
