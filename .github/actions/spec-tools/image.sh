#!/usr/bin/env bash
# Prints the GHCR bundle image of the tools tools.env and package-lock.json pin, as install.sh
# installs them: their hash names it, so a changed pin never reuses a bundle.
set -euo pipefail
dir=$(cd "$(dirname "$0")" && pwd)
hash=$(cat "$dir/tools.env" "$dir/install.sh" "$dir/package-lock.json" | sha256sum | cut -c1-32)
echo "ghcr.io/enbu-net/enbu-spec-tools:$hash-$(uname -m)"
