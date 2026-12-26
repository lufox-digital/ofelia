- `ofelia validate` checks the mail, save and webhook settings of `[global]` like
  those of a job. With `enable-strict-validation`, a file with a wrong value there,
  for example an `email-to` that is not an address, no longer loads. An `email-from` with
  `%s` for the host name, for example `ofelia@%s`, is accepted there and in a job
