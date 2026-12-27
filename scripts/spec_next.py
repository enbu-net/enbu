"""Explore the next-protocol models (spec/next), several at once.

Usage: spec_next.py --steps N --samples N --probe-samples N --backend NAME
                    --models "M ..." --probes "M:INVARIANT ..." --mutants "FILE:MODULE ..."

Every model must keep `safety`. A probe names a situation the exploration must
reach, and a mutant is a model with one rule dropped: quint must report a
violation of each. Only a reported invariant violation counts; any other
failure (a model or tool error) fails the run instead of passing as "reached".
"""

import argparse
import os
import subprocess
import sys
from concurrent.futures import ThreadPoolExecutor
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
    """Every run, the long safety ones first so none is left alone at the end."""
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


def passed(check: Check, code: int, output: str) -> bool:
    return VIOLATION in output if check.violated else code == 0


def main() -> int:
    parser = argparse.ArgumentParser()
    for name in ("steps", "samples", "probe-samples"):
        parser.add_argument(f"--{name}", type=int, required=True)
    for name in ("backend", "models", "probes", "mutants"):
        parser.add_argument(f"--{name}", required=True)
    args = parser.parse_args()

    def run(check: Check) -> tuple[Check, int, str]:
        done = subprocess.run(
            [
                "quint",
                "run",
                f"spec/next/{check.file}.qnt",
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
        return check, done.returncode, done.stdout

    todo = checks(
        args.models, args.probes, args.mutants, args.samples, args.probe_samples
    )
    failed = []
    with ThreadPoolExecutor(os.cpu_count() or 1) as pool:
        for check, code, output in pool.map(run, todo):
            if passed(check, code, output):
                print(f"ok   {check.label}", flush=True)
                continue
            failed.append(check.label)
            print(f"FAIL {check.label} (exit {code})\n{output}", flush=True)
    if failed:
        print("Failed: " + ", ".join(failed), file=sys.stderr)
    return int(bool(failed))


if __name__ == "__main__":
    sys.exit(main())
