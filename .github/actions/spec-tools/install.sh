#!/usr/bin/env bash
# install.sh DIR: installs the tools of tools.env into DIR, checking each
# download against its pinned SHA-256:
#   DIR/quint       Quint (npm ci of package-lock.json), the model checker front end
#   DIR/home        its QUINT_HOME: the Rust evaluator, and the Apalache
#                   distribution quint compile starts when no server runs
#   DIR/apalache    Apalache
#   DIR/tamarin     Tamarin
#   DIR/maude       Maude, which Tamarin runs
#   DIR/cddl/bin    cddl, the CDDL checker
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

mkdir -p "$dir/quint"
cp "$here/package.json" "$here/package-lock.json" "$dir/quint/"
npm ci --prefix "$dir/quint" --ignore-scripts --no-audit --no-fund

fetch "https://github.com/apalache-mc/apalache/releases/download/v${APALACHE_VERSION}/apalache.tgz" \
  "$APALACHE_SHA256" "$tmp/apalache.tgz"
tar -xzf "$tmp/apalache.tgz" -C "$dir"

# quint downloads its Rust evaluator and, for quint compile without a running
# server, an Apalache distribution into QUINT_HOME, both from GitHub without a
# checksum. The evaluator comes here by its pinned hash, and quint's Apalache
# is the pinned one above.
quint_lib="$dir/quint/node_modules/@informalsystems/quint/dist/src"
evaluator=$(node -p "require('$quint_lib/rust/binaryManager.js').QUINT_EVALUATOR_VERSION")
quint_apalache=$(node -p "require('$quint_lib/apalache.js').DEFAULT_APALACHE_VERSION_TAG")
if [ "$evaluator" != "$QUINT_EVALUATOR_VERSION" ]; then
  echo "Quint wants evaluator $evaluator; pin it in tools.env" >&2
  exit 1
fi
asset=quint_evaluator-x86_64-unknown-linux-gnu.tar.gz
fetch "https://github.com/quint-co/quint/releases/download/evaluator/$evaluator/$asset" \
  "$QUINT_EVALUATOR_SHA256" "$tmp/$asset"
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

cargo install cddl --version "$CDDL_VERSION" --locked --root "$dir/cddl"
