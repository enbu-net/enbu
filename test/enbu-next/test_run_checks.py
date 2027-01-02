"""Exercise the negative paths of the regression runner with Go JSON records."""

import unittest

from history import UNAVAILABLE, entries
from review import CASES
from run_checks import CORE, MODULE, property_names, verify


def event(action, name="TestGuard", output="", package=CORE):
    return {
        "Package": MODULE + package,
        "Test": name,
        "Action": action,
        "Output": output,
    }


class Checks(unittest.TestCase):
    required = ((CORE, "TestGuard"),)

    def test_property_run_covers_every_listed_property(self):
        listed = {s for p, _, s in CASES if p == CORE and s.startswith("Property")}
        self.assertTrue(listed)
        self.assertEqual(listed, set(property_names()))

    def test_missing_or_wrong_package(self):
        for records in (
            [],
            [event("pass", package="pkg/next/store")],
            [event("pass", "TestGuard2")],
        ):
            with self.subTest(records=records), self.assertRaises(ValueError):
                verify(records, self.required)

    def test_skipped_or_failed_child(self):
        for action in ("skip", "fail"):
            with self.subTest(action=action), self.assertRaises(ValueError):
                verify(
                    [event(action, "TestGuard/network"), event("pass")], self.required
                )

    def test_missing_schedule(self):
        required = self.required + ((CORE, "TestGuard/offline"),)
        with self.assertRaises(ValueError):
            verify([event("pass"), event("pass", "TestGuard/online")], required)
        verify([event("pass"), event("pass", "TestGuard/offline")], required)

    def test_property_count(self):
        msg = "[rapid] OK, passed 2000 tests (1s)"
        for attempt in (
            event("output", output=msg.replace("2000", "20")),
            event("output", "TestOther", msg),
        ):
            with self.subTest(attempt=attempt), self.assertRaises(ValueError):
                verify([attempt, event("pass")], self.required, samples=2000)
        verify(
            [event("output", output=msg), event("pass")], self.required, samples=2000
        )

    def test_historical_references(self):
        known = {name for _, _, name in CASES} | UNAVAILABLE
        seen = set()
        for section, number, label, tests, _ in entries():
            self.assertNotIn((section, number), seen)
            seen.add((section, number))
            self.assertTrue(tests, label)
            self.assertFalse(set(tests) - known, label)
        self.assertGreaterEqual(len(seen), 81)

    def test_empty_manifest(self):
        with self.assertRaises(ValueError):
            verify([], [])
