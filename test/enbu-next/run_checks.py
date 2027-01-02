"""Require positive, package-qualified Go results, including subtests and Rapid counts."""

import json
import re
import subprocess
import sys
from pathlib import Path

MODULE = "github.com/enbu-net/enbu/"
CORE = "pkg/next"
MERGE = "pkg/merge"
STORE = "pkg/next/store"
APP = "cmd/enbu-next"
LARGE = {
    "backlog": ["SignedBacklog"],
    "decade": [
        "DecadeWorkload",
        "ArchiveChurn",
        "MillionFileIndex",
        "SkewedListAtStoreLimit",
    ],
    "scale": [
        "ThousandDevices",
        "ThousandWriters",
        "ThousandTenYears",
        "TenYearsDaily",
        "FiveGiB",
        "TerabyteAddressing",
    ],
}


def verify(events, required, samples=0):
    if not required:
        raise ValueError("No required tests")
    passed, skipped, counted = set(), set(), set()
    for event in events:
        name = event.get("Test")
        if not name:
            continue
        key = (event.get("Package", "").removeprefix(MODULE), name)
        if event["Action"] == "pass":
            passed.add(key)
        if event["Action"] in ("skip", "fail"):
            skipped.add(key)
        if samples and re.search(
            rf"\[rapid\] OK, passed {samples} tests\b", event.get("Output", "")
        ):
            counted.add(key)
    missing = set(required) - passed
    if samples:
        missing.update(set(required) - counted)
    failed = missing | skipped
    if failed:
        raise ValueError(
            "Missing, skipped, failed or incomplete: "
            + ", ".join(f"{p}.{n}" for p, n in sorted(failed))
        )
    return passed


def run(args, required, samples=0):
    command = ["go", "test", "-count=1", "-json", *args]
    print(" ".join(command), flush=True)
    with subprocess.Popen(
        command, stdout=subprocess.PIPE, encoding="utf-8", errors="replace"
    ) as process:

        def records():
            for line in process.stdout:
                event = json.loads(line)
                if output := event.get("Output"):
                    print(output, end="", flush=True)
                yield event

        passed = verify(records(), required, samples)
        if status := process.wait():
            raise SystemExit(status)
    return passed


def named(suite, names, options, extra=(), samples=0):
    required = [(CORE, "Test" + name) for name in names]
    pattern = "^Test(" + "|".join(names) + ")$"
    run([*options, "-run", pattern, "./pkg/next", *extra], required, samples)
    print(f"PASS {suite} ({len(names)})", flush=True)


def property_names(source=Path("pkg/next")):
    """Every Rapid property of pkg/next, so a new one joins the run by itself."""
    found = set()
    for path in source.glob("*_test.go"):
        text = path.read_text(encoding="utf-8")
        if "pgregory.net/rapid" in text:
            found.update(re.findall(r"^func Test(Property\w+)\(", text, re.MULTILINE))
    return sorted(found)


def properties(checks, seed):
    named(
        f"PBT seed {seed}",
        property_names(),
        ["-tags=fixture"],
        [f"-rapid.checks={checks}", f"-rapid.seed={seed}"],
        samples=checks,
    )


if __name__ == "__main__":
    suite = sys.argv[1]
    if suite == "properties":
        properties(int(sys.argv[2]), int(sys.argv[3]))
        sys.exit()
    timeout = "60m" if suite == "backlog" else "20m"
    marker = Path(".tmp/next") / (suite + ".json")
    marker.parent.mkdir(exist_ok=True, parents=True)
    marker.write_text("[]\n")
    named(
        suite,
        LARGE[suite],
        ["-tags=fixture,scale", "-parallel=1", "-timeout=" + timeout],
    )
    marker.write_text(json.dumps(LARGE[suite]) + "\n")
