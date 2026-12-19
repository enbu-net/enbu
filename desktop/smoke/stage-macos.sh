#!/usr/bin/env bash
set -euo pipefail

if [[ ${GITHUB_ACTIONS:-} != true || ${RUNNER_ENVIRONMENT:-} != github-hosted || ! -d ${RUNNER_TEMP:-} ]]; then
  echo 'Package smoke requires a disposable GitHub-hosted runner' >&2
  exit 1
fi
bundle=$1
driver=$2
if [[ ! -d $bundle || -L $bundle || ${bundle##*/} != enbu-desktop.app ]]; then
  echo 'Expected the fresh production enbu-desktop.app, not a link' >&2
  exit 1
fi
bundle=$(cd "$bundle" && pwd -P)
relative=Contents/MacOS/enbu-desktop
[[ -f "$bundle/$relative" && ! -L "$bundle/$relative" ]]
codesign --verify --deep --strict "$bundle"

SECONDS=0
work=$(mktemp -d "$RUNNER_TEMP/enbu-dmg-smoke.XXXXXXXX")
mountpoint="$work/mount"
mounted=false
attach_attempted=false
cleanup() {
  local status=$? device=''
  trap - EXIT
  if $attach_attempted; then
    # A failed attach may still have mounted the exact private directory.
    # If ownership/state cannot be confirmed, leave it for runner teardown.
    if ! device=$(stat -f %d "$mountpoint"); then
      echo 'Could not verify package mount status; retained owned scratch' >&2
      exit "$((status == 0 ? 1 : status))"
    fi
    if $mounted || [[ $device != "$original_device" ]]; then
      if ! hdiutil detach "$mountpoint" -quiet; then
        echo 'Could not detach owned package mount; retained owned scratch' >&2
        exit "$((status == 0 ? 1 : status))"
      fi
    elif [[ $status -ne 0 ]]; then
      # Attach failed without a visible owned mount. A backing device might
      # still be attached: do not delete its image or guess a device to detach.
      echo 'Attach did not establish an owned mount; retained image for runner teardown' >&2
      exit "$status"
    fi
  fi
  if ! rm -rf -- "$work" && [[ $status -eq 0 ]]; then status=1; fi
  exit "$status"
}
trap cleanup EXIT

mkdir -p "$mountpoint" "$work/Installed apps"
original_device=$(stat -f %d "$mountpoint")
dmg="$work/enbu-desktop.dmg"
# Reproduce the on-disk layout with the runner's own tool, not the release
# image's Finder presentation or reproducible-build recipe.
contents="$work/contents"
mkdir "$contents"
ditto "$bundle" "$contents/enbu-desktop.app"
ln -s /Applications "$contents/Applications"
hdiutil create -srcfolder "$contents" -volname enbu -fs HFS+ -format UDZO "$dmg" >/dev/null
dmg_hash=$(shasum -a 256 < "$dmg")
attach_attempted=true
hdiutil attach -readonly -nobrowse -noautoopen -mountpoint "$mountpoint" "$dmg" >/dev/null
mounted=true
test "$(stat -f %d "$mountpoint")" != "$original_device"
mounted_app="$mountpoint/enbu-desktop.app"
[[ -d "$mounted_app" && ! -L "$mounted_app" ]]
test -L "$mountpoint/Applications"
test "$(readlink "$mountpoint/Applications")" = /Applications
codesign --verify --deep --strict "$mounted_app"

app="$work/Installed apps/enbu-desktop.app"
ditto "$mounted_app" "$app"
codesign --verify --deep --strict "$app"
for rel in "$relative" Contents/Info.plist Contents/Resources/icons.icns; do
  [[ -f "$mounted_app/$rel" && ! -L "$mounted_app/$rel" ]]
  [[ -f "$app/$rel" && ! -L "$app/$rel" ]]
  digest=$(shasum -a 256 < "$bundle/$rel")
  test "$(shasum -a 256 < "$mounted_app/$rel")" = "$digest"
  test "$(shasum -a 256 < "$app/$rel")" = "$digest"
done
exe_hash=$(shasum -a 256 < "$app/$relative")
hdiutil detach "$mountpoint" -quiet
mounted=false
test "$(stat -f %d "$mountpoint")" = "$original_device"
attach_attempted=false
printf 'macOS CI package: DMG SHA256 %s; Mach-O SHA256 %s (%s s)\n' "${dmg_hash%% *}" "${exe_hash%% *}" "$SECONDS"
"$driver" "$app"
