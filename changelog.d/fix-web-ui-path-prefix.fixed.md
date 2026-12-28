- The web UI works behind a reverse proxy that serves it below a path and removes that path, for
  example at `https://tools.example.org/ofelia/`. Before, the page loaded but showed no data. The
  address needs the slash at the end
  ([#1043](https://github.com/lufox-digital/ofelia/issues/1043))
