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


def test_the_parts_check_every_transition_of_the_last_step_once():
    for transition in range(100):
        owners = [
            part
            for part in range(1, 8)
            if options(12, part, 8)[1].fullmatch(f"12->{transition}")
        ]
        assert len(owners) == 1


def test_the_parts_take_every_earlier_transition_but_leave_its_invariants_to_part_0():
    assert spec_bmc.tuning(12, 0, 8) == ["--length=11"]
    for part in range(1, 8):
        invariants, transitions = options(12, part, 8)
        assert all(transitions.fullmatch(f"{step}->7") for step in range(12))
        assert not any(invariants.fullmatch(f"{step}->state0") for step in range(12))
        assert invariants.fullmatch("12->state0")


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
