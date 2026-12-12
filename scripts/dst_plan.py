"""Select affected deterministic simulations; scheduled/manual runs explore all."""

import json
import os
import subprocess
from datetime import UTC, date, datetime
from pathlib import Path

from test_shard import tests

ROOT = Path(__file__).resolve().parent.parent
SIM = ROOT / "test" / "simulation"

PLATFORMS = [
    {"target": "linux-amd64", "runner": "ubuntu-26.04"},
    {"target": "linux-arm64", "runner": "ubuntu-26.04-arm"},
    {"target": "darwin-arm64", "runner": "macos-15"},
    {"target": "windows-amd64", "runner": "windows-2025"},
    {"target": "windows-arm64", "runner": "windows-11-arm"},
]

# Exercise both Linux targets and one other platform each night.
ROTATION = ["darwin-arm64", "windows-amd64", "windows-arm64"]


def platforms(mode: str, event: str, day: date) -> list[dict]:
    if mode != "full":
        # A push holds one DST runner instead of five.
        return PLATFORMS[:1]
    if event != "schedule":
        return PLATFORMS
    tonight = ROTATION[day.toordinal() % len(ROTATION)]
    return [
        p
        for p in PLATFORMS
        if p["target"].startswith("linux-") or p["target"] == tonight
    ]


def select(paths: list[str], full: bool = False) -> dict:
    # The scenarios share application drivers and an in-memory storage backend.
    # Discover the complete set so a new operation or a moved fixture cannot
    # silently fall out of incremental coverage.
    related = full or any(
        path
        in {
            "go.mod",
            "go.sum",
            ".github/workflows/simulation.yaml",
            "scripts/dst_plan.py",
            "scripts/test_shard.py",
        }
        or (path.startswith("test/simulation/") and not path.endswith(".md"))
        or (
            path.startswith(("app/", "pkg/")) and not path.endswith(("_test.go", ".md"))
        )
        for path in paths
    )
    names = tests(SIM) if related else []
    # Mutations have a separate invocation. Explicit file replay is local.
    names = [
        name
        for name in names
        if name not in {"TestOracleMutationExperiments", "TestReplay"}
    ]
    return {
        "run": related,
        "mode": "full" if full else "incremental",
        "tests": "^(" + "|".join(names) + ")$" if names else "^$",
        "mutation": related,
        "merge": full
        or any(
            path in {"go.mod", "go.sum"}
            or path.startswith(("pkg/merge/", "pkg/dotenv/"))
            for path in paths
        )
        and related,
    }


def changed(_event: dict) -> list[str]:
    # actions/checkout of a pull request checks out its merge commit, whose
    # first parent is the base branch tip: the diff is everything the pull
    # request brings, so a newer push that cancelled an older run still
    # selects the older push's tests.
    try:
        data = subprocess.check_output(
            ["git", "diff", "--no-renames", "--name-only", "-z", "HEAD^1", "HEAD"],
            cwd=ROOT,
        )
    except subprocess.CalledProcessError:
        # An unavailable base or head must broaden coverage.
        return ["go.mod"]
    return [path for path in data.decode().split("\0") if path]


def main() -> None:
    event = json.loads(Path(os.environ["GITHUB_EVENT_PATH"]).read_text())
    full = os.environ["GITHUB_EVENT_NAME"] in {"schedule", "workflow_dispatch"}
    paths = [] if full else changed(event)
    plan = select(paths, full)
    plan["platforms"] = json.dumps(
        platforms(
            plan["mode"],
            os.environ["GITHUB_EVENT_NAME"],
            datetime.now(UTC).date(),
        ),
        separators=(",", ":"),
    )
    with Path(os.environ["GITHUB_OUTPUT"]).open("a") as output:
        for key, value in plan.items():
            print(
                f"{key}={json.dumps(value) if isinstance(value, bool) else value}",
                file=output,
            )
    summary = os.environ.get("GITHUB_STEP_SUMMARY")
    if summary:
        with Path(summary).open("a") as output:
            print("DST mode: " + plan["mode"], file=output)
            print("Platforms: " + plan["platforms"], file=output)
            print(
                "\nChanged paths:\n" + "\n".join("- " + path for path in paths),
                file=output,
            )
            print("\nSelected tests: `" + plan["tests"] + "`", file=output)


if __name__ == "__main__":
    main()
