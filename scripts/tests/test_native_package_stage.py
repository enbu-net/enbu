"""Exercise the real staging script without a Mac, mounts or an enbu binary."""

import os
import subprocess
import sys
from pathlib import Path

import pytest

STAGER = Path(__file__).resolve().parents[2] / "desktop/smoke/stage-macos.sh"
MOCK_HOST = r"""
import os
import shutil
import sys
from pathlib import Path

name = Path(sys.argv[0]).name
args = sys.argv[1:]
runner = Path(os.environ["RUNNER_TEMP"])
built = Path(os.environ["SMOKE_TEST_BUILT"])
case = os.environ["SMOKE_TEST_CASE"]
with (runner / "commands").open("a") as log:
    log.write(name + (f" {args[0]}" if name == "hdiutil" else "") + "\n")

if name == "codesign":
    assert args[:3] == ["--verify", "--deep", "--strict"]
    assert len(args) == 4 and Path(args[3]).is_dir()
elif name == "stat":
    mount = Path(args[2])
    assert args[:2] == ["-f", "%d"] and len(args) == 3
    assert mount.name == "mount" and mount.parent.parent == runner
    print(2 if (mount / "mounted").is_file() else 1)
elif name == "ditto":
    src, dst = map(Path, args)
    assert src in (built, dst.parents[1] / "mount" / built.name)
    shutil.copytree(src, dst, symlinks=True)
elif name == "hdiutil":
    command = args[0]
    if command == "create":
        assert args[1] == "-srcfolder" and args[3:9] == ["-volname", "enbu", "-fs", "HFS+", "-format", "UDZO"]
        contents, image = Path(args[2]), Path(args[9])
        assert len(args) == 10 and image.parent.parent == runner
        assert image.parent == contents.parent and not image.exists()
        assert {p.name for p in contents.iterdir()} == {built.name, "Applications"}
        assert (contents / "Applications").readlink() == Path("/Applications")
        assert not (contents / built.name).is_symlink()
        image.write_text("fresh synthetic disk image")
    elif command == "attach":
        assert args[1:5] == ["-readonly", "-nobrowse", "-noautoopen", "-mountpoint"]
        mount, image = Path(args[5]), Path(args[6])
        assert len(args) == 7 and mount.parent == image.parent
        assert image.read_text() == "fresh synthetic disk image"
        if case == "attach-no-mount":
            sys.exit(18)
        for entry in (image.parent / "contents").iterdir():
            target = mount / entry.name
            if entry.is_symlink():
                target.symlink_to(entry.readlink())
            else:
                shutil.copytree(entry, target)
        (mount / "mounted").touch()
        if case == "partial-attach":
            sys.exit(19)
        if case == "bad-file":
            (mount / built.name / "Contents/Info.plist").write_text("different plist")
    else:
        assert command == "detach" and args[2:] == ["-quiet"]
        mount = Path(args[1])
        assert mount.name == "mount" and mount.parent.parent == runner
        assert (mount / "mounted").is_file()
        if case == "detach-failed":
            sys.exit(20)
        shutil.rmtree(mount / built.name)
        (mount / "Applications").unlink()
        (mount / "mounted").unlink()
else:
    assert name == "driver" and len(args) == 1
    installed = Path(args[0])
    assert installed.parent.name == "Installed apps"
    assert installed.parents[2] == runner
    assert not (installed.parents[1] / "mount" / "mounted").exists()
    rel = "Contents/MacOS/enbu-desktop"
    assert (installed / rel).read_bytes() == (built / rel).read_bytes()
"""


@pytest.mark.parametrize(
    "case,exit_code,detached,keep_scratch",
    [
        ("ok", 0, True, False),
        ("not-hosted", 1, False, False),
        ("bundle-link", 1, False, False),
        ("bad-file", 1, True, False),
        ("partial-attach", 19, True, False),
        ("attach-no-mount", 18, False, True),
        ("detach-failed", 20, False, True),
    ],
)
def test_mac_package_stage(case, exit_code, detached, keep_scratch, tmp_path):
    runner = tmp_path / "runner"
    runner.mkdir()
    tools = tmp_path / "tools"
    tools.mkdir()
    built = tmp_path / "enbu-desktop.app"
    for name in ("MacOS/enbu-desktop", "Info.plist", "Resources/icons.icns"):
        file = built / "Contents" / name
        file.parent.mkdir(parents=True, exist_ok=True)
        file.write_text(name)
    source = built
    if case == "bundle-link":
        source = tmp_path / "linked" / built.name
        source.parent.mkdir()
        source.symlink_to(built)
    for name in ("codesign", "ditto", "driver", "hdiutil", "stat"):
        shim = tools / name
        shim.write_text(f"#!{sys.executable}\n" + MOCK_HOST)
        shim.chmod(0o700)
    result = subprocess.run(
        ["bash", str(STAGER), str(source), str(tools / "driver")],
        env={
            **os.environ,
            "GITHUB_ACTIONS": "false" if case == "not-hosted" else "true",
            "RUNNER_ENVIRONMENT": "github-hosted",
            "RUNNER_TEMP": str(runner),
            "SMOKE_TEST_BUILT": str(built),
            "SMOKE_TEST_CASE": case,
            "PATH": f"{tools}{os.pathsep}{os.environ['PATH']}",
        },
        capture_output=True,
        text=True,
        timeout=15,
        check=False,
    )
    assert result.returncode == exit_code, result.stdout + result.stderr
    log = runner / "commands"
    commands = log.read_text().splitlines() if log.exists() else []
    scratch = list(runner.glob("enbu-dmg-smoke.*"))
    assert bool(scratch) == keep_scratch
    assert ("driver" in commands) == (case == "ok")
    if detached:
        assert "hdiutil detach" in commands
    elif case != "detach-failed":
        assert "hdiutil detach" not in commands
    if case == "ok":
        assert commands.index("hdiutil detach") < commands.index("driver")
    if case == "detach-failed":
        assert (scratch[0] / "mount" / "mounted").is_file()
    if case in {"not-hosted", "bundle-link"}:
        assert not commands
