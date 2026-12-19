#!/bin/bash
# Disk benchmark for GitHub-hosted macOS runners (temporary bench branch).
set -u
say() { echo "$*"; echo "$*" >> "$GITHUB_STEP_SUMMARY"; }
say "## $ImageOS $ImageVersion ($RUNNER_ARCH)"
say '```'
say "$(sysctl -n machdep.cpu.brand_string) cores=$(sysctl -n hw.ncpu) mem=$(( $(sysctl -n hw.memsize) / 1073741824 ))GiB"
say "$(sysctl -n kern.hv_vmm_present 2>/dev/null | sed 's/^/hv_vmm_present=/')"
say "$(system_profiler SPHardwareDataType 2>/dev/null | grep -E 'Model|Chip|Processor|Memory' )"
say "$(diskutil info / | grep -E 'Device Node|File System Personality|Solid State|Protocol|Device Location|Media Name|Disk Size|Volume Free Space|Encrypted|FileVault')"
say "$(diskutil list physical 2>/dev/null | head -20)"
say "SIP: $(csrutil status 2>&1)"
say "Gatekeeper: $(spctl --status 2>&1)"
say "Spotlight: $(mdutil -s / 2>&1 | tr '\n' ' ')"
say "XProtect: $(defaults read /Library/Apple/System/Library/CoreServices/XProtect.bundle/Contents/Info.plist CFBundleShortVersionString 2>&1)"
say '```'

PY=python3
$PY "$GITHUB_WORKSPACE/disk_bench.py" "$HOME/benchdisk" "boot volume (~)"
$PY "$GITHUB_WORKSPACE/disk_bench.py" "$RUNNER_TEMP" "RUNNER_TEMP"
sudo mdutil -a -i off >/dev/null 2>&1
$PY "$GITHUB_WORKSPACE/disk_bench.py" "$HOME/benchdisk" "boot volume, Spotlight off"

dev=$(hdiutil attach -nomount ram://4194304 | awk '{print $1}')
diskutil erasevolume HFS+ ramhfs "$dev" >/dev/null && $PY "$GITHUB_WORKSPACE/disk_bench.py" /Volumes/ramhfs "RAM disk HFS+"
hdiutil detach "$dev" >/dev/null
dev=$(hdiutil attach -nomount ram://4194304 | awk '{print $1}')
diskutil erasevolume APFS ramapfs "$dev" >/dev/null && $PY "$GITHUB_WORKSPACE/disk_bench.py" /Volumes/ramapfs "RAM disk APFS"
hdiutil detach "$dev" >/dev/null || true

# First run of a freshly built binary (XProtect / Gatekeeper scan on first exec).
work=$RUNNER_TEMP/xp; mkdir -p "$work"
say ''
say '| binary | 1st exec (ms) | 2nd exec (ms) |'
say '|---|---:|---:|'
# Measure cleanly: build fresh, then time first and second exec.
for i in 1 2 3 4 5; do
  printf '#include <stdio.h>\nint main(void){printf("%%d\\n", %d);return 0;}\n' "$RANDOM$i$i" > "$work/g$i.c"
  cc -O0 -o "$work/g$i" "$work/g$i.c"
  first=$($PY -c 'import subprocess,sys,time; s=time.perf_counter(); subprocess.run([sys.argv[1]],stdout=subprocess.DEVNULL); print(round((time.perf_counter()-s)*1000,1))' "$work/g$i")
  second=$($PY -c 'import subprocess,sys,time; s=time.perf_counter(); subprocess.run([sys.argv[1]],stdout=subprocess.DEVNULL); print(round((time.perf_counter()-s)*1000,1))' "$work/g$i")
  say "| g$i (C) | $first | $second |"
done
if command -v go >/dev/null; then
  mkdir -p "$work/gomod" && cd "$work/gomod" && printf 'module x\ngo 1.21\n' > go.mod
  for i in 1 2 3; do
    printf 'package main\nimport "fmt"\nfunc main(){fmt.Println(%d)}\n' "$RANDOM$i" > main.go
    go build -o "x$i" . 2>/dev/null
    first=$($PY -c 'import subprocess,sys,time; s=time.perf_counter(); subprocess.run([sys.argv[1]],stdout=subprocess.DEVNULL); print(round((time.perf_counter()-s)*1000,1))' "./x$i")
    second=$($PY -c 'import subprocess,sys,time; s=time.perf_counter(); subprocess.run([sys.argv[1]],stdout=subprocess.DEVNULL); print(round((time.perf_counter()-s)*1000,1))' "./x$i")
    say "| x$i (Go) | $first | $second |"
  done
fi
exit 0
