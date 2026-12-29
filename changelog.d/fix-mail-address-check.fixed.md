- `ofelia validate` accepts the mail addresses of a job that the mailer can send with: with a name
  (`Jörg <joerg@example.com>`), with a host name without a dot (`root@localhost`), with `%s` for the
  host name (`ofelia@%s`) and with characters such as an apostrophe. With
  `enable-strict-validation`, a file with such an address did not load
- `ofelia validate` accepts a `%` in the `email-from` of a job only as one `%s` for the host name, and
  as `%%` for a percent sign beside it. It now reports `100%@example.com`, with which no mail leaves.
  With `enable-strict-validation`, a file with such a value does not load
- `ofelia validate` allows 1024 characters for each entry of a list in `email-to` and `webhooks` of a
  job, and any number of entries. The limit counted for the whole list
