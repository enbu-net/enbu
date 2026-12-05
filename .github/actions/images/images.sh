#!/usr/bin/env bash
# Prints, for every container image the compose files of the tests name, the
# variable that overrides it, the image (pinned by digest) and its copy on
# GHCR, one per line: VAR IMAGE MIRROR. The toolchain workflow makes the
# copies; jobs pull them (.github/actions/images). The digest is the same, so
# pulling the copy by it gets exactly the pinned image.
set -euo pipefail
root=$(cd "$(dirname "$0")/../../.." && pwd)
sed -nE 's/^ *image: "?\$\{(ENBU_[A-Z0-9_]+_IMAGE):-([^}]+)\}"?$/\1 \2/p' \
  "$root/compose.yaml" "$root/test/storage/compose.yaml" | sort -u |
  while read -r var ref; do
    case "$ref" in
      *@sha256:*) ;;
      *) echo "$ref is not pinned by digest" >&2; exit 1 ;;
    esac
    name=${ref%@*} digest=${ref##*@}
    name=${name%:*}
    name=${name#docker.io/}
    name=${name#ghcr.io/}
    echo "$var $ref ghcr.io/enbu-net/mirror/$name@$digest"
  done
