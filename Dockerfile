# Binary selector stage — picks the correct pre-built binary for the target platform.
# Docker automatically sets TARGETARCH and TARGETVARIANT during multi-platform builds.
# All pre-built binaries must be in bin/ in the build context.
FROM alpine:3.25.1@sha256:deacde40308b959536d03736c06b3d40e090189155a25fe244ec5c606cf9dc2e AS binary-selector

ARG TARGETARCH
ARG TARGETVARIANT

COPY bin/ofelia-linux-* /tmp/

# Select binary matching the target platform.
# For ARM, Docker buildx sets TARGETVARIANT to "v6", "v7", etc.
# Pre-built binaries follow the naming: ofelia-linux-{386,amd64,arm64,armv6,armv7}
RUN set -eux; \
  case "${TARGETARCH}" in \
    arm) BINARY="ofelia-linux-arm${TARGETVARIANT}" ;; \
    386|amd64|arm64) BINARY="ofelia-linux-${TARGETARCH}" ;; \
    *) echo "Unsupported architecture: ${TARGETARCH}" >&2; exit 1 ;; \
  esac; \
  cp "/tmp/${BINARY}" /usr/bin/ofelia; \
  chmod +x /usr/bin/ofelia

# Runtime base stage, shared by the default image (last stage) and the
# compose variant.
FROM alpine:3.25.1@sha256:deacde40308b959536d03736c06b3d40e090189155a25fe244ec5c606cf9dc2e AS runtime

# OCI Image Annotations
# See: https://github.com/opencontainers/image-spec/blob/main/annotations.md
# Dynamic labels (created, version, revision) are added by docker/metadata-action in CI
# Renovate does not update base.name: change it together with the FROM line above.
LABEL org.opencontainers.image.title="Ofelia" \
      org.opencontainers.image.description="A docker job scheduler (based on mcuadros/ofelia)" \
      org.opencontainers.image.url="https://github.com/lufox-digital/ofelia" \
      org.opencontainers.image.documentation="https://github.com/lufox-digital/ofelia#readme" \
      org.opencontainers.image.source="https://github.com/lufox-digital/ofelia" \
      org.opencontainers.image.vendor="Lufox Digital GmbH" \
      org.opencontainers.image.licenses="MIT" \
      org.opencontainers.image.authors="Lufox Digital GmbH <info@lufox.de>" \
      org.opencontainers.image.base.name="alpine:3.25.1"

# This label is required to identify container with ofelia running
LABEL ofelia.service=true \
      ofelia.enabled=true

# tini is used as init process (PID 1) to properly reap zombie processes
# from local jobs. See: https://github.com/krallin/tini
# busybox: the alpine:3.25.1 image ships 1.38.0-r9 (CVE-2026-124747,
# CVE-2026-38753, CVE-2026-38755, CVE-2025-60876); the last fix, 1.38.0-r13, is
# only in the v3.25 repository. The upgrade takes busybox-binsh and ssl_client
# along. Drop it once a base image digest carries busybox >= 1.38.0-r13.
# hadolint ignore=DL3018
RUN apk add --no-cache ca-certificates tini tzdata \
 && apk add --no-cache --upgrade 'busybox>=1.38.0-r13'

COPY --from=binary-selector /usr/bin/ofelia /usr/bin/ofelia

HEALTHCHECK --interval=10s --timeout=3s --start-period=30s --retries=3 \
  CMD pgrep ofelia >/dev/null || exit 1

# Use tini as init to handle zombie process reaping
# The -g flag ensures tini kills the entire process group on signal
ENTRYPOINT ["/sbin/tini", "-g", "--", "/usr/bin/ofelia"]

CMD ["daemon", "--config", "/etc/ofelia/config.ini"]

# Compose variant (`docker build --target compose`), published as the
# `-compose` image tags: adds the docker CLI and the Compose plugin that
# job-compose shells out to. Package versions follow the Alpine release of the
# base image above, so they move with its Renovate-tracked digest.
FROM runtime AS compose

LABEL org.opencontainers.image.title="Ofelia (compose)" \
      org.opencontainers.image.description="A docker job scheduler (based on mcuadros/ofelia), with the docker CLI and Compose plugin for job-compose"

# hadolint ignore=DL3018
RUN apk add --no-cache docker-cli docker-cli-compose

# Default image: kept as the last stage, so a build without --target is
# unchanged.
FROM runtime
