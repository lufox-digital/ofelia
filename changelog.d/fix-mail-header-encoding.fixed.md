- The name in `email-to` and `email-from` can have characters outside of ASCII, for example
  `Jörg <joerg@example.com>`. With such a name, no mail went out, also not to the other
  receivers of the list
- An address itself cannot have such a character. The mailer leaves out `jörg@example.com` in
  `email-to`, logs an error for each mail, and sends to the other receivers. If no receiver is
  left, or with such an address in `email-from`, no mail goes out. The mail had a broken
  address before
- A line break in a list of `email-to` no longer breaks the address next to it
- The attachments of a mail have a correct file name if the name of the job has characters
  outside of ASCII, a quote or a line break. A line break in the name could add lines to the
  header of an attachment
- The subject of a mail shows `&`, `<`, `>`, `+` and quotes as they are, for example for a
  job `R&D`, and not as `R&amp;D`
