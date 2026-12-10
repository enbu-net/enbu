#!/usr/bin/env bash
# pull.sh IMAGE FILE: copies the files.tar.zst of a bundle image the toolchain
# workflow published to FILE, only when its attestation names that workflow on
# main (so an image a pull request pushed is never used). Fails otherwise, and
# the caller falls back to the upstream source.
set -euo pipefail
image=$1 out=$2
if [ -n "${GH_TOKEN:-}" ]; then
  printf '%s' "$GH_TOKEN" | docker login ghcr.io -u "${ACTOR:-github-actions}" --password-stdin >/dev/null 2>&1 || true
fi
docker pull --quiet "$image" >/dev/null
ref=$(docker inspect --format '{{index .RepoDigests 0}}' "$image")
gh attestation verify "oci://$ref" --repo enbu-net/enbu \
  --signer-workflow enbu-net/enbu/.github/workflows/toolchain.yaml \
  --source-ref refs/heads/main >/dev/null
id=$(docker create "$image" none)
trap 'docker rm "$id" >/dev/null' EXIT
docker cp "$id:/files.tar.zst" "$out"
