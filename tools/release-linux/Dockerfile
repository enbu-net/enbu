# The toolchain that builds the Linux desktop app for releases
# (task release/desktop/linux). The app links GTK 4 and WebKitGTK 6.0 through
# cgo, so its bytes depend on the C compiler, the linker and the headers. Every
# one of them is pinned here: the base image and Go by digest, and the Ubuntu
# packages by an Ubuntu snapshot date, so the image installs the same package
# versions whenever and wherever it is built. Bump SNAPSHOT and the digests
# together, deliberately; a release can be rebuilt only with the Dockerfile of
# its tag. The snapshot must not be older than the base image: its packages
# carry the security updates the image was built with (libpcre2-8-0 of the
# current digest is newer than the 2026-11-01 snapshot, which made apt refuse
# libgtk-4-dev).
FROM golang:1.27.4@sha256:5f1b98fa02fe396ebce2a0227a0e08309e11792915b9dd2e1f71053d7e7e6666 AS go

FROM ubuntu:26.04@sha256:d66b366dac61b575bee2aef07e9c26e8070096fbe84a3d4d3eb0da069b5d76db

ARG SNAPSHOT=20261201T000000Z

# ca-certificates comes from the image's own archive first, only so that apt
# can reach the snapshot service over HTTPS; it does not touch the build. The
# snapshot service has no ubuntu-ports archive: its ubuntu archive holds the
# arm64 packages too.
RUN set -eu; \
    apt-get update; \
    apt-get install -y --no-install-recommends ca-certificates; \
    rm -f /etc/apt/sources.list.d/*; \
    printf '%s\n' \
      'Types: deb' \
      "URIs: https://snapshot.ubuntu.com/ubuntu/$SNAPSHOT/" \
      'Suites: resolute resolute-updates resolute-security' \
      'Components: main universe' \
      'Signed-By: /usr/share/keyrings/ubuntu-archive-keyring.gpg' \
      > /etc/apt/sources.list.d/snapshot.sources; \
    rm -rf /var/lib/apt/lists/*; \
    apt-get update; \
    apt-get install -y --no-install-recommends gcc libc6-dev pkg-config libgtk-4-dev libwebkitgtk-6.0-dev; \
    rm -rf /var/lib/apt/lists/*

COPY --from=go /usr/local/go /usr/local/go
ENV PATH=/usr/local/go/bin:$PATH \
    GOTOOLCHAIN=local \
    CGO_ENABLED=1 \
    HOME=/tmp \
    GOCACHE=/tmp/go-cache
