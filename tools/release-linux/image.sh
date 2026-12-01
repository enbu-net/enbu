#!/usr/bin/env bash
# Prints the GHCR image the toolchain workflow publishes from this directory's
# Dockerfile for this machine's architecture. The Dockerfile pins everything
# the image holds, so its hash names the image.
set -euo pipefail
dir=$(cd "$(dirname "$0")" && pwd)
hash=$(sha256sum "$dir/Dockerfile" | cut -c1-32)
arch=$(uname -m)
case "$arch" in
  x86_64) arch=amd64 ;;
  aarch64 | arm64) arch=arm64 ;;
esac
echo "ghcr.io/enbu-net/enbu-release-linux:$hash-$arch"
