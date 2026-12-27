"""Split one bounded Apalache check into parts that run side by side.

Usage: spec_bmc.py DIR MODULE LENGTH SHARD SHARDS -- apalache-mc check ARGS...

Almost all of a bounded check's time goes into its last two steps, where each
transition and invariant is an independent question for the solver. Part 0
checks every state up to two steps before the last. The other parts share out
the invariants of the step before the last, and the transitions of the last
step with all of its invariants, so together they ask exactly what one run
would. Shard SHARD of SHARDS runs its parts at once, one per CPU of a runner.
"""

import subprocess
import sys
from concurrent.futures import ThreadPoolExecutor
from pathlib import Path

LANES = 4
# More transitions or invariants than any model has; a number the model lacks
# matches nothing.
NUMBERS = 512


def tuning(length: int, part: int, parts: int) -> list[str]:
    """The Apalache options of one part of a check of LENGTH steps."""
    if length < 2 or parts < 2 or not 0 <= part < parts:
        raise ValueError(f"part {part} of {parts} of {length} steps does not exist")
    if part == 0:
        return [f"--length={length - 2}"]
    earlier = "|".join(str(step) for step in range(length))
    mine = "|".join(str(n) for n in range(part - 1, NUMBERS, parts - 1))
    return [
        f"--length={length}",
        f"--tuning-options=search.invariantFilter={length}->.*|{length - 1}->(state|action)({mine})"
        f":search.transitionFilter=({earlier})->.*|{length}->({mine})",
    ]


def shard_parts(shard: int, shards: int) -> list[int]:
    if shards < 1 or not 0 <= shard < shards:
        raise ValueError(f"shard {shard} of {shards} does not exist")
    return list(range(shard, shards * LANES, shards))


def main() -> int:
    directory, module, length = Path(sys.argv[1]), sys.argv[2], int(sys.argv[3])
    shard, shards = int(sys.argv[4]), int(sys.argv[5])
    command = sys.argv[7:]
    source = (directory / f"{module}.tla").read_bytes()

    def check(part: int) -> tuple[int, int, str]:
        work = directory / f"part-{part}"
        work.mkdir(parents=True, exist_ok=True)
        (work / f"{module}.tla").write_bytes(source)
        run = subprocess.run(
            [*command, *tuning(length, part, shards * LANES), f"{module}.tla"],
            cwd=work,
            stdout=subprocess.PIPE,
            stderr=subprocess.STDOUT,
            text=True,
        )
        return part, run.returncode, run.stdout

    failed = False
    with ThreadPoolExecutor(LANES) as pool:
        for part, code, output in pool.map(check, shard_parts(shard, shards)):
            print(
                f"== part {part} of {shards * LANES}: exit {code}\n{output}", flush=True
            )
            failed |= code != 0
    return int(failed)


if __name__ == "__main__":
    sys.exit(main())
