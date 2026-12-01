"""Print a `go test -run` pattern for one shard of a package's top-level tests.

Usage: test_shard.py PACKAGE_DIR SHARD SHARDS

Tests are sorted by name and dealt out in turn, so every test lands in exactly
one shard and the shards stay the same size.
"""

import re
import sys
from pathlib import Path


def tests(package: Path) -> list[str]:
    found: set[str] = set()
    for path in package.glob("*_test.go"):
        found |= set(
            re.findall(
                r"^func (Test\w+)\(t \*testing\.T\)", path.read_text(), re.MULTILINE
            )
        )
    return sorted(found)


def pattern(names: list[str], shard: int, shards: int) -> str:
    if shards < 1 or not 0 <= shard < shards:
        raise ValueError(f"shard {shard} of {shards} does not exist")
    mine = names[shard::shards]
    if not mine:
        raise ValueError(f"shard {shard} of {shards} has no tests")
    return "^(" + "|".join(mine) + ")$"


def main() -> None:
    package, shard, shards = sys.argv[1], int(sys.argv[2]), int(sys.argv[3])
    print(pattern(tests(Path(package)), shard, shards))


if __name__ == "__main__":
    main()
