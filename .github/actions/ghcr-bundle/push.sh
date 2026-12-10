#!/usr/bin/env bash
# push.sh IMAGE DIR: publishes DIR/files.tar.zst as the bundle image IMAGE
# (FROM scratch, one file) and writes its name and digest to GITHUB_OUTPUT
# for the attestation step. Only the toolchain workflow on main runs it.
set -euo pipefail
image=$1 dir=$2
printf 'FROM scratch\nCOPY files.tar.zst /\n' | docker build --file - \
  --label org.opencontainers.image.source=https://github.com/enbu-net/enbu \
  --tag "$image" "$dir"
docker push "$image"
digest=$(docker inspect --format '{{index .RepoDigests 0}}' "$image")
echo "name=${image%%:*}" >> "$GITHUB_OUTPUT"
echo "digest=${digest##*@}" >> "$GITHUB_OUTPUT"
