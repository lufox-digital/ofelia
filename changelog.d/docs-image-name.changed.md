- **Change the container image name to `ghcr.io/lufox-digital/ofelia`.**
  Releases after 1.2.1 are published only under this name, the `-compose` tags
  included. `ghcr.io/netresearch/ofelia` stays at 1.2.1, its `latest` tag too,
  so an installation that keeps the old name gets no further update. The new
  name has `1.2.1`, `latest` and `latest-compose` with the same content. Most
  other tags, such as `1.2`, `1.2.0` and `1.2.1-compose`, exist only under the
  old name. The documentation and examples use the new name.
