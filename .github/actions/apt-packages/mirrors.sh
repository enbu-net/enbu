#!/usr/bin/env bash
# Puts other Ubuntu mirrors ahead of Azure's on a GitHub runner.
# The runner image reads its mirrors from /etc/apt/apt-mirrors.txt
# (mirror+file), Azure's first; that mirror has served packages at a few KB/s
# for half an hour at a time, and apt moves to the next mirror only when one
# fails, never when it is slow. kernel.org's mirror and Canonical's own come
# first now, the image's own mirrors after them, and a connection that stalls
# for 15 s counts as a failure, so apt moves on.
set -euo pipefail
list=/etc/apt/apt-mirrors.txt
if [ ! -f "$list" ]; then
  exit 0 # not a GitHub runner image: leave its sources alone
fi
# Since 26.04 the main archive carries arm64 too, so one list serves both
# runner architectures (kernel.org has no ubuntu-ports for it).
first="https://mirrors.edge.kernel.org/ubuntu/ https://archive.ubuntu.com/ubuntu/"
{
  # shellcheck disable=SC2086
  printf '%s\n' $first
  cut -f1 "$list"
} | awk 'NF && !seen[$1]++ { printf "%s\tpriority:%d\n", $1, ++n }' > "$RUNNER_TEMP/apt-mirrors.txt"
sudo cp "$RUNNER_TEMP/apt-mirrors.txt" "$list"
printf 'Acquire::http::Timeout "15";\nAcquire::https::Timeout "15";\nAcquire::Retries "3";\n' |
  sudo tee /etc/apt/apt.conf.d/80enbu-mirrors >/dev/null
cat "$list"
