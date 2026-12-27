import pytest

import spec_next


def test_every_listed_run_is_checked():
    found = spec_next.checks("a b", "a:p b:q", "a:a_broken", 10, 99)
    assert [(c.file, c.main, c.invariant, c.samples, c.violated) for c in found] == [
        ("a", "a", "safety", 10, False),
        ("b", "b", "safety", 10, False),
        ("a", "a", "p", 99, True),
        ("b", "b", "q", 99, True),
        ("a", "a_broken", "safety", 99, True),
    ]


def test_only_a_reported_violation_reaches_a_probe():
    model, probe = spec_next.checks("a", "a:p", "", 1, 1)
    assert spec_next.passed(model, 0, "[ok] No violation found")
    assert not spec_next.passed(model, 1, "[violation] Found an issue")
    assert spec_next.passed(probe, 1, "[violation] Found an issue")
    assert not spec_next.passed(probe, 1, "error: parsing failed")
    assert not spec_next.passed(probe, 0, "[ok] No violation found")


def test_the_shards_run_every_check_once():
    found = spec_next.checks("a b c", "a:p b:q", "a:broken", 1, 1)
    dealt = [c for shard in range(4) for c in spec_next.shard_of(found, shard, 4)]
    assert sorted(dealt, key=found.index) == found
    with pytest.raises(ValueError):
        spec_next.shard_of(found, 4, 4)
