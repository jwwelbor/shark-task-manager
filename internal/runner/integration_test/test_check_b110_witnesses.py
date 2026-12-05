"""Regression tests for package execution boundaries in B110 witness captures."""

import json
import tempfile
import unittest
from pathlib import Path

import check_b110_witnesses as checker


class PackageExecutionTests(unittest.TestCase):
    def read(self, events):
        with tempfile.TemporaryDirectory() as directory:
            capture = Path(directory) / "events.jsonl"
            capture.write_text("".join(json.dumps(event) + "\n" for event in events))
            return checker.read_observations(capture)

    def test_rejects_completed_second_execution_with_no_tests(self):
        events = [
            {"Action": "start", "Package": "internal/templates"},
            {"Action": "pass", "Package": "internal/templates", "Test": "TestWitness"},
            {"Action": "pass", "Package": "internal/templates"},
            {"Action": "start", "Package": "internal/templates"},
            {"Action": "pass", "Package": "internal/templates"},
        ]
        _, _, failures, _ = self.read(events)
        self.assertTrue(failures, "a second execution must not reuse the first run's witnesses")

    def test_rejects_test_events_after_package_completion(self):
        events = [
            {"Action": "start", "Package": "internal/templates"},
            {"Action": "pass", "Package": "internal/templates"},
            {"Action": "pass", "Package": "internal/templates", "Test": "TestWitness"},
        ]
        _, _, failures, _ = self.read(events)
        self.assertTrue(failures, "a completed execution cannot acquire later witnesses")

    def test_rejects_test_without_package_start(self):
        events = [{"Action": "pass", "Package": "internal/templates", "Test": "TestWitness"}]
        _, _, failures, _ = self.read(events)
        self.assertTrue(failures)

    def test_rejects_second_terminal_event(self):
        events = [
            {"Action": "start", "Package": "internal/templates"},
            {"Action": "pass", "Package": "internal/templates"},
            {"Action": "pass", "Package": "internal/templates"},
        ]
        _, _, failures, _ = self.read(events)
        self.assertTrue(failures)

    def test_allows_interleaved_single_package_executions(self):
        events = [
            {"Action": "start", "Package": "internal/templates"},
            {"Action": "start", "Package": "internal/runner"},
            {"Action": "pass", "Package": "internal/templates", "Test": "TestWitness"},
            {"Action": "pass", "Package": "internal/runner"},
            {"Action": "pass", "Package": "internal/templates"},
        ]
        _, _, failures, _ = self.read(events)
        self.assertFalse(failures)


if __name__ == "__main__":
    unittest.main()
