#!/usr/bin/env bash
# Prints the packages of a set and the GHCR image holding the .deb files they
# install on this runner image, as shell assignments (packages=..., image=...).
# The runner image version, the architecture and the sorted list name the
# image, so a new runner image or a changed list never reuses a bundle.
set -euo pipefail
case "${1:-}" in
  desktop) packages="libgtk-4-dev libwebkitgtk-6.0-dev" ;;
  keyring) packages="dbus-x11 gnome-keyring" ;;
  *) echo "unknown package set: ${1:-}" >&2; exit 1 ;;
esac
key=$(printf '%s %s %s %s' "${ImageOS:?}" "${ImageVersion:?}" "$(dpkg --print-architecture)" "$packages" | sha256sum | cut -c1-32)
printf 'packages=%q\nimage=%q\n' "$packages" "ghcr.io/enbu-net/enbu-apt:$key"
