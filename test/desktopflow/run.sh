#!/usr/bin/env bash
# Reuse the existing production frontend and Playwright Chromium. No network
# dependencies are installed implicitly when running this fixture.
set -euo pipefail

root=$(cd -- "$(dirname -- "${BASH_SOURCE[0]}")/../.." && pwd)
work=$(mktemp -d)
trap 'rm -rf -- "$work"' EXIT

cd "$root"
go build -tags fixture,desktopflow -o "$work/desktop-flow" ./test/desktopflow
timeout --kill-after=5s 90s node web/scripts/desktop-flow.mjs "$work/desktop-flow"
