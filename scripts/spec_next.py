"""Explore the next-protocol models (spec/next, or --dir), or one shard of the runs.

Usage: spec_next.py --steps N --samples N --probe-samples N --backend NAME
                    [--dir spec/next] [--shard I --shards N]
                    --models "M ..." --probes "M:INVARIANT ..." --mutants "FILE:MODULE ..."

Every model must keep `safety`. A probe names a situation the exploration must
reach, and a mutant is a model with one rule dropped: quint must report a
violation of each. Only a reported invariant violation counts; any other
failure (a model or tool error) fails the run instead of passing as "reached".

The runs follow one another, because each uses every CPU already; shards are
for separate machines.
"""

import argparse
import subprocess
import sys
import time
from dataclasses import dataclass

VIOLATION = "[violation] Found"


@dataclass(frozen=True)
class Check:
    label: str
    file: str
    main: str
    invariant: str
    samples: int
    violated: bool


def checks(
    models: str, probes: str, mutants: str, samples: int, probe_samples: int
) -> list[Check]:
    """Every run. The models come first, so shards deal out the long ones evenly."""
    found = [
        Check(f"model {m}", m, m, "safety", samples, False) for m in models.split()
    ]
    for item in probes.split():
        model, invariant = item.split(":")
        found.append(
            Check(f"probe {item}", model, model, invariant, probe_samples, True)
        )
    for item in mutants.split():
        file, module = item.split(":")
        found.append(
            Check(f"mutant {item}", file, module, "safety", probe_samples, True)
        )
    return found


def shard_of(all_checks: list[Check], shard: int, shards: int) -> list[Check]:
    if shards < 1 or not 0 <= shard < shards:
        raise ValueError(f"shard {shard} of {shards} does not exist")
    return all_checks[shard::shards]


def passed(check: Check, code: int, output: str) -> bool:
    return VIOLATION in output if check.violated else code == 0


def main() -> int:
    parser = argparse.ArgumentParser()
    for name in ("steps", "samples", "probe-samples"):
        parser.add_argument(f"--{name}", type=int, required=True)
    for name in ("backend", "models", "probes", "mutants"):
        parser.add_argument(f"--{name}", required=True)
    parser.add_argument("--dir", default="spec/next")
    parser.add_argument("--shard", type=int, default=0)
    parser.add_argument("--shards", type=int, default=1)
    args = parser.parse_args()

    todo = checks(
        args.models, args.probes, args.mutants, args.samples, args.probe_samples
    )
    failed = []
    for check in shard_of(todo, args.shard, args.shards):
        started = time.monotonic()
        done = subprocess.run(
            [
                "quint",
                "run",
                f"{args.dir}/{check.file}.qnt",
                "--main",
                check.main,
                f"--backend={args.backend}",
                f"--invariant={check.invariant}",
                f"--max-steps={args.steps}",
                f"--max-samples={check.samples}",
            ],
            stdout=subprocess.PIPE,
            stderr=subprocess.STDOUT,
            text=True,
        )
        seconds = time.monotonic() - started
        if passed(check, done.returncode, done.stdout):
            print(f"ok   {check.label} ({seconds:.0f} s)", flush=True)
            continue
        failed.append(check.label)
        print(f"FAIL {check.label} (exit {done.returncode})\n{done.stdout}", flush=True)
    if failed:
        print("Failed: " + ", ".join(failed), file=sys.stderr)
    return int(bool(failed))


if __name__ == "__main__":
    sys.exit(main())
