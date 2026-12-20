"""Select which CI jobs a commit needs from the paths it changes.

`code` is false only when every changed path is documentation, so a docs-only
change skips the builds and tests. The AREAS outputs hold back the slow jobs
that check one part of the code (macOS and Windows runners above all) unless
the pull request changes that part. Scheduled and manual runs on main run
everything. The reproducible-build comparison is not part of CI: the release
workflow runs it, and its dry run checks it before a release.
"""

import os
import re
import subprocess
import sys
from pathlib import Path

ROOT = Path(__file__).resolve().parents[1]

# Root-level Markdown only: nested READMEs can be test or package inputs
# (test/simulation/README.md is read by a test, vscode/README.md is packaged).
DOCS = re.compile(
    r"[^/]+\.md|docs/.*|LICENSE|\.coderabbit\.yaml|\.github/pull_request_template\.md"
)


# Files every job depends on: a change to them runs everything.
SHARED = re.compile(
    r"go\.(mod|sum)|Taskfile\.yaml|aqua\.yaml|\.github/workflows/ci\.yaml|\.github/actions/.*|scripts/ci_changes\.py"
)

# Jobs a pull request runs only when it changes what they check; the nightly
# run on main runs them all.
#   desktop: the desktop app on macOS (Linux builds it, and cross-builds the
#            Windows one, every time; Core compiles desktop/ on every OS)
#   windows_gui: desktop paths, Windows native test fixtures, and its ZIP
#            codec; this does not add a macOS runner for a Windows-only input
#   identity: OS keyrings, TPM and the storage race tests on macOS and Windows,
#            selected by the packages that behave differently per OS (Linux
#            runs Identity E2E every time, and Core runs app/ and desktop/ on
#            macOS and Windows on every pull request)
#   macos: the whole macOS job (core tests included), whose runners are the
#          scarcest: a pull request waited over an hour for one. It runs
#          when the desktop or identity areas run, or a Go file built only
#          for some systems (_darwin, _unix, _other, _bsd) changes; the
#          nightly run on main covers everything else on macOS.
#   web: the GUI properties exploration of the browser preview
#   renovate: the Renovate configuration
DESKTOP = r"desktop/.*|web/.*|packaging/.*|tools/wails3/.*|pkg/selfupdate/.*|pkg/wininstall/.*"
WINDOWS_ZIP = r"tools/reproarchive/[^/]+(?<!_test)\.go"
IDENTITY = r"pkg/(identity|keystore|auth|winbridge|signing|age|storage|process|fsutil|clock|config)/.*|test/identitye2e/.*"
AREAS = {
    "desktop": re.compile(DESKTOP),
    "windows_gui": re.compile(rf"{DESKTOP}|{WINDOWS_ZIP}|test/nativegui/.*"),
    "identity": re.compile(IDENTITY),
    "macos": re.compile(
        rf"{DESKTOP}|{IDENTITY}|.*_(darwin|unix|other|bsd)(_test)?\.go"
    ),
    "web": re.compile(r"web/.*"),
    "renovate": re.compile(r"renovate\.json"),
}


def select(paths: list[str]) -> dict[str, bool]:
    plan = {"code": any(not DOCS.fullmatch(path) for path in paths)}
    shared = any(SHARED.fullmatch(path) for path in paths)
    for area, pattern in AREAS.items():
        plan[area] = shared or any(pattern.fullmatch(path) for path in paths)
    return plan


def changed() -> list[str]:
    # actions/checkout of a pull request checks out its merge commit, whose
    # first parent is the base branch tip: the diff is what the merge brings.
    # A rename lists both paths, so moving a file out of an area selects it.
    try:
        data = subprocess.check_output(
            ["git", "diff", "--no-renames", "--name-only", "-z", "HEAD^1", "HEAD"],
            cwd=ROOT,
        )
    except subprocess.CalledProcessError:
        # An unreadable diff must run everything, never silently skip it.
        return ["go.mod"]
    return [path for path in data.decode().split("\0") if path]


def main() -> None:
    if os.environ.get("GITHUB_EVENT_NAME") == "pull_request":
        paths = changed()
        plan = select(paths)
    else:
        paths = []
        plan = {"code": True} | {area: True for area in AREAS}
    lines = [f"{key}={'true' if value else 'false'}" for key, value in plan.items()]
    output = os.environ.get("GITHUB_OUTPUT")
    if output:
        with Path(output).open("a") as f:
            print("\n".join(lines), file=f)
    else:
        print("\n".join(lines))
    summary = os.environ.get("GITHUB_STEP_SUMMARY")
    if summary:
        with Path(summary).open("a") as f:
            print("\n".join("- " + line for line in lines), file=f)
            if paths:
                print("\nChanged paths:\n" + "\n".join("- " + p for p in paths), file=f)


if __name__ == "__main__":
    sys.exit(main())
