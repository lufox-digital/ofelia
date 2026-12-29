- An option of a label job has the same effect in every spelling, for example `IMAGE` or `depends_on`.
  Before, a `job-run` with `IMAGE` also got the container of its label, and a JSON list such as
  `["a","b"]` was read as one entry under names such as `depends_on` or `volumes_from`
