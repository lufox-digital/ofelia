- A weekday followed by `L` is the last such weekday of the month:
  `0 12 * * FRIL` and `0 12 * * 5L` run on the last Friday, as
  `0 12 * * FRI#L` does. Sunday is 0 or 7, so the `6L` of Quartz is `5L`
  here.
