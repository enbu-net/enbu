import re
import shutil
import subprocess
import sys
from pathlib import Path

import pytest

import test_shard

ROOT = Path(__file__).resolve().parents[2]


def test_every_simulation_test_lands_in_exactly_one_shard():
    names = test_shard.tests(ROOT / "test" / "simulation")
    assert "TestActualCancellationStopsLaterEffects" in names
    seen: list[str] = []
    for shard in range(2):
        pattern = test_shard.pattern(names, shard, 2)
        seen += [name for name in names if re.fullmatch(pattern, name)]
    assert sorted(seen) == names


def test_shards_differ_by_at_most_one_test():
    names = [f"Test{i}" for i in range(7)]
    sizes = [test_shard.pattern(names, shard, 3).count("|") + 1 for shard in range(3)]
    assert max(sizes) - min(sizes) <= 1


def test_pattern_does_not_match_a_longer_name():
    pattern = test_shard.pattern(["TestA"], 0, 1)
    assert re.fullmatch(pattern, "TestA")
    assert not re.search(pattern, "TestAB")


@pytest.mark.parametrize("shard,shards", [(2, 2), (-1, 2), (0, 0)])
def test_rejects_shards_that_do_not_exist(shard, shards):
    with pytest.raises(ValueError):
        test_shard.pattern(["TestA", "TestB"], shard, shards)


def test_finds_every_go_test_signature(tmp_path):
    (tmp_path / "a_test.go").write_text(
        "func TestA(t *testing.T) {}\n"
        "func TestB(_ *testing.T) {}\n"
        "func TestC(\n\ttb *testing.T,\n) {}\n"
        "func TestMain(m *testing.M) {}\n"
        "func Testlower(t *testing.T) {}\n"
        "func BenchmarkD(b *testing.B) {}\n"
    )
    assert test_shard.tests(tmp_path) == ["TestA", "TestB", "TestC"]


@pytest.mark.skipif(shutil.which("go") is None, reason="needs the Go toolchain")
def test_matches_what_go_test_lists():
    listed = subprocess.check_output(
        ["go", "test", "-tags=fixture", "-list", ".*", "./test/simulation"],
        cwd=ROOT,
        text=True,
    )
    names = sorted(line for line in listed.splitlines() if line.startswith("Test"))
    assert test_shard.tests(ROOT / "test" / "simulation") == names


def test_command_output_is_an_exact_go_pattern(tmp_path):
    (tmp_path / "sample_test.go").write_text("func TestA(t *testing.T) {}\n")
    result = subprocess.check_output(
        [sys.executable, test_shard.__file__, str(tmp_path), "0", "1"]
    )
    assert result == b"^(TestA)$"
