import json
import re
import shutil
import subprocess
from datetime import date
from pathlib import Path

import pytest

import dst_plan


def selected(plan, name):
    return bool(re.fullmatch(plan["tests"], name))


@pytest.mark.parametrize(
    "path",
    [
        "app/artifact_recovery.go",
        "pkg/artifact/repository/management.go",
        "pkg/artifact/register.go",
        "pkg/policy/default.rego",
        "pkg/storage/oci/oci.go",
        "test/simulation/README.md",
        "test/simulation/artifact_seed_test.go",
        "test/simulation/testdata/nightly-regressions.json",
        "test/simulation/removed_driver.go",
        ".github/actions/setup-go/action.yaml",
        ".github/workflows/simulation.yaml",
        "scripts/ci_changes.py",
        "scripts/dst_plan.py",
        "scripts/test_shard.py",
        "go.mod",
    ],
)
def test_shared_drivers_and_dependencies_exercise_the_whole_catalog(path):
    plan = dst_plan.select([path])
    assert plan["run"] and plan["mutation"]
    assert plan["mode"] == "incremental"
    for name in dst_plan.tests(dst_plan.SIM):
        assert selected(plan, name) == (
            name not in {"TestOracleMutationExperiments", "TestReplay"}
        )
    assert selected(plan, "TestSimulation")
    assert selected(plan, "TestArtifactOutboxBoundaries")
    assert selected(plan, "TestArtifactIndependentCheckouts")
    assert selected(plan, "TestArtifactRecoveryWorkingCopy")
    assert selected(plan, "TestEveryAppOperationHasSimulationDriver")
    assert not selected(plan, "TestSimulationFake")


@pytest.mark.parametrize(
    "path",
    ["README.md", "docs/storage.md", "app/a_test.go", "web/index.html"],
)
def test_unrelated_paths_skip_dst(path):
    plan = dst_plan.select([path])
    assert not plan["run"] and not plan["mutation"] and not plan["merge"]


@pytest.mark.skipif(shutil.which("go") is None, reason="needs the Go toolchain")
def test_incremental_selection_covers_every_local_simulation_dependency():
    # Detect new package roots in CI without requiring Go in the planning job.
    directories = subprocess.check_output(
        [
            "go",
            "list",
            "-deps",
            "-test",
            "-f",
            "{{if and .Module .Module.Main}}{{.Dir}}{{end}}",
            "./test/simulation",
        ],
        cwd=dst_plan.ROOT,
        text=True,
    )
    packages = {Path(line) for line in directories.splitlines() if line}
    assert dst_plan.SIM in packages
    for package in packages:
        for source in package.glob("*.go"):
            if package != dst_plan.SIM and source.name.endswith("_test.go"):
                continue
            path = source.relative_to(dst_plan.ROOT).as_posix()
            assert dst_plan.affects_simulation(path), path


def test_full_run_and_merge_changes_also_run_merge_properties():
    for plan in (
        dst_plan.select(["pkg/merge/merge.go"]),
        dst_plan.select(["pkg/dotenv/dotenv.go"]),
        dst_plan.select(["go.sum"]),
        dst_plan.select([], full=True),
    ):
        assert plan["merge"] and plan["run"]
        assert selected(plan, "TestHistoricalSeeds")
    assert not dst_plan.select(["app/artifact_workspace.go"])["merge"]


def test_pull_request_diff_covers_every_push_of_it(monkeypatch):
    def output(command, **_kwargs):
        assert command == [
            "git",
            "diff",
            "--no-renames",
            "--name-only",
            "-z",
            "HEAD^1",
            "HEAD",
        ]
        return b"app/artifact_workspace.go\0pkg/auth/token.go\0path with spaces\0"

    monkeypatch.setattr(subprocess, "check_output", output)
    paths = dst_plan.changed()
    assert paths == [
        "app/artifact_workspace.go",
        "pkg/auth/token.go",
        "path with spaces",
    ]
    plan = dst_plan.select(paths)
    assert selected(plan, "TestArtifactOutboxBoundaries")
    assert plan["mutation"]


def test_missing_merge_parent_never_skips_coverage(monkeypatch):
    def output(command, **_kwargs):
        raise subprocess.CalledProcessError(1, command)

    monkeypatch.setattr(subprocess, "check_output", output)
    assert dst_plan.changed() == ["go.mod"]


def targets(platforms):
    return [p["target"] for p in platforms]


def test_incremental_dst_runs_linux_amd64_only():
    assert targets(dst_plan.platforms("incremental", "push", date(2026, 11, 11))) == [
        "linux-amd64"
    ]


def test_manual_full_dst_explores_every_platform():
    assert dst_plan.platforms("full", "workflow_dispatch", date(2026, 11, 11)) == (
        dst_plan.PLATFORMS
    )


def test_nightly_dst_explores_linux_and_rotates_the_slower_platforms():
    seen = set()
    for offset in range(len(dst_plan.ROTATION)):
        day = date.fromordinal(date(2026, 11, 11).toordinal() + offset)
        tonight = targets(dst_plan.platforms("full", "schedule", day))
        assert tonight[:2] == ["linux-amd64", "linux-arm64"]
        assert len(tonight) == 3
        seen |= set(tonight)
    # Every platform gets the complete exploration within the rotation.
    assert seen == set(targets(dst_plan.PLATFORMS))


def test_main_hands_the_matrix_a_json_platform_list(tmp_path, monkeypatch):
    output = tmp_path / "output"
    monkeypatch.setenv("GITHUB_EVENT_NAME", "schedule")
    monkeypatch.setenv("GITHUB_OUTPUT", str(output))
    monkeypatch.delenv("GITHUB_STEP_SUMMARY", raising=False)
    dst_plan.main()
    lines = dict(line.split("=", 1) for line in output.read_text().splitlines())
    platforms = json.loads(lines["platforms"])
    assert len(platforms) == 3
    assert all(set(p) == {"target", "runner"} for p in platforms)
