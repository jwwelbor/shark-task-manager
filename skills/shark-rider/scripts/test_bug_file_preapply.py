"""Boundary checks for the shipped Rider pre-apply helper."""
import argparse
import json
import runpy
import subprocess
import tempfile
from pathlib import Path
from unittest.mock import patch
import unittest

helper = runpy.run_path(str(Path(__file__).with_name("bug-file-preapply.py")))


class TestBoundedPaths(unittest.TestCase):
    def test_partial_later_record_is_removed_at_both_limits(self):
        for limit in (1000, 4096):
            with self.subTest(limit=limit):
                first = "changed_path_hex=6162\n"
                value = "header\n" + first + "changed_path_hex=" + "ab" * limit + "\nend"
                result = helper["bounded"](value, limit)
                self.assertIn(first, result)
                self.assertEqual(result.count("changed_path_hex="), 1)
                self.assertTrue(result.endswith("[output truncated]"))
                self.assertLessEqual(len(result.encode()), limit)

    def test_exact_boundary_and_one_byte_over(self):
        for limit in (1000, 4096):
            with self.subTest(limit=limit):
                prefix = "header\nchanged_path_hex=6162\nchanged_path_hex="
                exact = prefix + "a" * (limit - len(prefix))
                self.assertNotIn("[output truncated]", helper["bounded"](exact, limit))
                over = helper["bounded"](exact + "a", limit)
                self.assertIn("changed_path_hex=6162\n", over)
                self.assertEqual(over.count("changed_path_hex="), 1)
                self.assertTrue(over.endswith("[output truncated]"))

    def test_partial_key_and_invalid_utf8_cap(self):
        value = "header\nchanged_path_hex=6162\nchanged_path_hex=" + "ab" * 100
        limit = len("header\nchanged_path_hex=6162\nchanged_path_") + len(" [output truncated]")
        result = helper["bounded"](value, limit)
        self.assertNotIn("changed_path_ [output", result)
        self.assertIn("changed_path_hex=6162\n", result)
        result = helper["bounded"]((b"\xff" * 4096).decode("utf-8", "replace"), 4096)
        self.assertLessEqual(len(result.encode("utf-8")), 4096)

    def test_partial_violating_path_record_is_removed(self):
        value = "header\nviolation_path_hex=" + "a" * 300 + "\nline_counts=baseline:0,candidate:501,limit:500"
        result = helper["bounded"](value, 200)
        self.assertNotIn("violation_path_hex=", result)
        self.assertNotIn("violation_path_", result)
        self.assertIn("[output truncated]", result)


class TestReviewRegressions(unittest.TestCase):
    def test_result_read_uses_native_bounded_reader(self):
        with tempfile.TemporaryDirectory() as root:
            path = Path(root, "result.json")
            path.write_bytes(b'{"kind":"final"}')
            completed = subprocess.CompletedProcess([], 0, stdout=path.read_bytes(), stderr=b"")
            with patch.object(helper["subprocess"], "run", return_value=completed) as run:
                self.assertEqual(path.read_bytes(), helper["read_result"](path))
            command = run.call_args.args[0]
            self.assertEqual(["shark", "admin", "review-read-artifact"], command[:3])
            self.assertEqual(str(path.resolve()), command[3])
            self.assertEqual(str(256 * 1024), command[4])

    def test_native_read_failure_discards_command_output(self):
        error = subprocess.CalledProcessError(1, ["shark"], stderr=b"password=native-secret")
        with patch.object(helper["subprocess"], "run", side_effect=error):
            with self.assertRaisesRegex(ValueError, "could not be safely read") as raised:
                helper["read_result"]("result.json")
        self.assertNotIn("native-secret", str(raised.exception))

    def test_structured_failure_summaries_drop_all_untrusted_text(self):
        baseline, tree = "a" * 40, "b" * 40
        response = {
            "schema_version": 1,
            "baseline": baseline,
            "candidate_tree": tree,
            "changed_files": 1,
            "inventory_complete": True,
            "changed_paths_hex": ["4150c4b05f4b45592e676f"],
            "changed_paths_truncated": False,
            "passed": False,
            "reason": "file_length_exceeded",
            "violation": {"baseline_lines": 0, "candidate_lines": 501, "limit": 500, "path_hex": "4150c4b05f4b45592e676f", "path_truncated": False},
        }
        raw = json.dumps(response).encode()
        check = helper["_decode_check_response"](raw, baseline)
        self.assertEqual(response, check)
        env = {"evidence": [{"kind": "bug_repair_plan", "pointer": "plan", "summary": "accepted"}]}
        args = argparse.Namespace(run_id="tc007-development", baseline=baseline, entity="B001")
        prepared = helper["failure"](env, args, check)
        decoded = json.loads(prepared)
        summaries = [decoded["gate_result"]["summary"], decoded["evidence"][-1]["summary"]]
        for summary in summaries:
            self.assertIn("run_id=tc007-development check=go-file-length-500", summary)
            self.assertIn("candidate_tree=" + tree, summary)
            self.assertIn("changed_path_hex=4150c4b05f4b45592e676f", summary)
            self.assertIn("violation_path_hex=4150c4b05f4b45592e676f", summary)
            self.assertIn("line_counts=baseline:0,candidate:501,limit:500", summary)
            self.assertNotIn("APİ_KEY.go", summary)
        omitted = dict(response)
        omitted["violation"] = dict(response["violation"], path_hex="", path_truncated=True)
        omitted_check = helper["_decode_check_response"](json.dumps(omitted).encode(), baseline)
        omitted_env = {"evidence": []}
        omitted_summary = helper["failure"](omitted_env, args, omitted_check).decode()
        self.assertIn("candidate_tree=" + tree, omitted_summary)
        self.assertIn("changed_files=1", omitted_summary)
        self.assertIn("violation_path_truncated=true", omitted_summary)
        self.assertIn("line_counts=baseline:0,candidate:501,limit:500", omitted_summary)
        secret_error = subprocess.CalledProcessError(1, ["shark"], stderr=b"password=run-secret unlabeled-secret")
        with patch.object(helper["subprocess"], "run", side_effect=secret_error):
            passed, unavailable = helper["run_check"]("/tmp/worktree", baseline)
        self.assertFalse(passed)
        unavailable_env = {"evidence": []}
        output = helper["failure"](unavailable_env, args, unavailable).decode()
        self.assertIn("reason=local_check_unavailable", output)
        self.assertNotIn("run-secret", output)
        self.assertNotIn("unlabeled-secret", output)

    def test_unknown_response_fields_and_bad_identity_fail_closed(self):
        baseline = "a" * 40
        response = {
            "schema_version": 1,
            "baseline": baseline,
            "candidate_tree": "b" * 40,
            "changed_files": 0,
            "inventory_complete": True,
            "changed_paths_hex": [],
            "changed_paths_truncated": False,
            "passed": True,
            "reason": "passed",
            "stderr": "password=must-not-persist",
        }
        with self.assertRaises(ValueError):
            helper["_decode_check_response"](json.dumps(response).encode(), baseline)
        response.pop("stderr")
        response["candidate_tree"] = "unavailable"
        with self.assertRaises(ValueError):
            helper["_decode_check_response"](json.dumps(response).encode(), baseline)


if __name__ == "__main__":
    unittest.main()
