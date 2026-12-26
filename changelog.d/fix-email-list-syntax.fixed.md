- `ofelia validate` rejects an address in the `email-to` or `email-from` of a job that
  the mailer cannot use, for example one with two dots in a row before the `@`. With
  such an address in the list, the mail went to nobody
