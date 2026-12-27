import re
import subprocess
import sys
from pathlib import Path

import pytest

import spec_bmc


def options(length: int, part: int, parts: int) -> tuple[re.Pattern, re.Pattern]:
    tuning = spec_bmc.tuning(length, part, parts)[1].removeprefix("--tuning-options=")
    # Apalache splits the options at ":" and each at its first "=".
    pairs = dict(option.split("=", 1) for option in tuning.split(":"))
    return (
        re.compile(pairs["search.invariantFilter"]),
        re.compile(pairs["search.transitionFilter"]),
    )


def owners(pattern: int, word: str) -> int:
    return sum(
        options(12, part, 16)[pattern].fullmatch(word) is not None
        for part in range(1, 16)
    )


def test_the_parts_check_every_transition_of_the_last_step_once():
    assert all(owners(1, f"12->{n}") == 1 for n in range(100))
    assert all(owners(0, f"12->state{n}") == 15 for n in range(100))


def test_the_parts_check_every_invariant_of_the_step_before_once():
    for kind in ("state", "action"):
        assert all(owners(0, f"11->{kind}{n}") == 1 for n in range(100))


def test_the_parts_leave_earlier_invariants_to_part_0():
    assert spec_bmc.tuning(12, 0, 16) == ["--length=10"]
    for step in range(12):
        assert owners(1, f"{step}->7") == 15
    for step in range(11):
        assert owners(0, f"{step}->state0") == 0


def test_the_shards_run_every_part_once():
    parts = spec_bmc.shard_parts(0, 2) + spec_bmc.shard_parts(1, 2)
    assert sorted(parts) == list(range(8))


@pytest.mark.parametrize("shard,shards", [(2, 2), (-1, 2), (0, 0)])
def test_rejects_shards_that_do_not_exist(shard, shards):
    with pytest.raises(ValueError):
        spec_bmc.shard_parts(shard, shards)


@pytest.mark.parametrize("failing,code", [("none", 0), ("part-2", 1)])
def test_one_failing_part_fails_the_shard(tmp_path, failing, code):
    (tmp_path / "m.tla").write_text("model")
    checker = tmp_path / "checker.py"
    checker.write_text(
        "import pathlib, sys\n"
        "assert pathlib.Path('m.tla').read_text() == 'model'\n"
        f"sys.exit(pathlib.Path.cwd().name == '{failing}')\n"
    )
    script = Path(spec_bmc.__file__)
    args = [tmp_path, "m", "3", "0", "2", "--", sys.executable, checker]
    run = subprocess.run([sys.executable, script, *args], capture_output=True)
    assert run.returncode == code
