#!/usr/bin/env bash
# Prints the packages of a set, a command that succeeds once they are
# installed, and the GHCR image holding the files they install on this runner
# image, as shell assignments (packages=..., check=..., image=...).
# The runner image version, the architecture and the sorted list name the
# image, so a new runner image or a changed list never reuses a bundle.
set -euo pipefail
case "${1:-}" in
  desktop) packages="libgtk-4-dev libwebkitgtk-6.0-dev" check="pkg-config --exists gtk4 webkitgtk-6.0" ;;
  keyring) packages="dbus-x11 gnome-keyring" check="command -v dbus-launch gnome-keyring-daemon" ;;
  *) echo "unknown package set: ${1:-}" >&2; exit 1 ;;
esac
# files: the format of the image (one files.tar.zst unpacked over /).
key=$(printf 'files %s %s %s %s' "${ImageOS:?}" "${ImageVersion:?}" "$(dpkg --print-architecture)" "$packages" | sha256sum | cut -c1-32)
printf 'packages=%q\ncheck=%q\nimage=%q\n' "$packages" "$check" "ghcr.io/enbu-net/enbu-apt:$key"
