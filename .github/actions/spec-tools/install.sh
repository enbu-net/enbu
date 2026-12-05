#!/usr/bin/env bash
# install.sh DIR: installs the tools of tools.env into DIR, checking each
# download against its pinned SHA-256:
#   DIR/quint       Quint (npm), the model checker front end
#   DIR/home        its QUINT_HOME: the Rust evaluator, and the Apalache
#                   distribution quint compile starts when no server runs
#   DIR/apalache    Apalache
#   DIR/tamarin     Tamarin
#   DIR/maude       Maude, which Tamarin runs
# The toolchain workflow runs it once per pin and publishes DIR; the spec job
# runs it only when that bundle is missing (a pull request changing a pin).
set -euo pipefail
here=$(cd "$(dirname "$0")" && pwd)
# shellcheck disable=SC1091
. "$here/tools.env"
dir=$1
tmp=$(mktemp -d)
trap 'rm -rf "$tmp"' EXIT
mkdir -p "$dir"

fetch() { # URL SHA256 FILE
  curl -fsSL --retry 5 -o "$3" "$1"
  echo "$2  $3" | sha256sum -c -
}

npm install -g --prefix "$dir/quint" "@informalsystems/quint@${QUINT_VERSION}"

fetch "https://github.com/apalache-mc/apalache/releases/download/v${APALACHE_VERSION}/apalache.tgz" \
  "$APALACHE_SHA256" "$tmp/apalache.tgz"
tar -xzf "$tmp/apalache.tgz" -C "$dir"

# quint downloads its Rust evaluator and, for quint compile without a running
# server, an Apalache distribution into QUINT_HOME, both from GitHub without a
# checksum. The evaluator comes here by the digest GitHub lists for it, and
# quint's Apalache is the pinned one above.
quint_lib="$dir/quint/lib/node_modules/@informalsystems/quint/dist/src"
evaluator=$(node -p "require('$quint_lib/rust/binaryManager.js').QUINT_EVALUATOR_VERSION")
quint_apalache=$(node -p "require('$quint_lib/apalache.js').DEFAULT_APALACHE_VERSION_TAG")
asset=quint_evaluator-x86_64-unknown-linux-gnu.tar.gz
gh release download "evaluator/$evaluator" --repo quint-co/quint --pattern "$asset" --dir "$tmp"
digest=$(gh api "repos/quint-co/quint/releases/tags/evaluator/$evaluator" \
  --jq ".assets[] | select(.name == \"$asset\") | .digest")
echo "${digest#sha256:}  $tmp/$asset" | sha256sum -c -
mkdir -p "$dir/home/rust-evaluator-$evaluator" "$dir/home/apalache-dist-$quint_apalache"
tar -xzf "$tmp/$asset" -C "$dir/home/rust-evaluator-$evaluator"
chmod +x "$dir/home/rust-evaluator-$evaluator/quint_evaluator"
ln -s ../../apalache "$dir/home/apalache-dist-$quint_apalache/apalache"

fetch "https://github.com/tamarin-prover/tamarin-prover/releases/download/${TAMARIN_VERSION}/tamarin-prover-${TAMARIN_VERSION}-linux64-ubuntu.tar.gz" \
  "$TAMARIN_SHA256" "$tmp/tamarin.tgz"
mkdir -p "$dir/tamarin"
tar -xzf "$tmp/tamarin.tgz" -C "$dir/tamarin"

fetch "https://github.com/maude-lang/Maude/releases/download/Maude${MAUDE_VERSION}/Maude-${MAUDE_VERSION}-linux-x86_64.zip" \
  "$MAUDE_SHA256" "$tmp/maude.zip"
unzip -q "$tmp/maude.zip" -d "$dir/maude"
chmod +x "$dir/maude/maude"
