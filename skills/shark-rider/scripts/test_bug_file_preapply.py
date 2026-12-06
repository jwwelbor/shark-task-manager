"""Boundary checks for the shipped Rider pre-apply helper."""
import runpy
import os
import tempfile
from unittest.mock import patch
from pathlib import Path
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

    def test_invalid_command_output_is_rebounded(self):
        with tempfile.TemporaryDirectory() as directory:
            make = Path(directory, "make")
            make.write_text("#!/usr/bin/env python3\nimport os\nos.write(1, b'\\xff' * 4096)\nraise SystemExit(1)\n")
            make.chmod(0o700)
            with patch.dict(os.environ, {"PATH": directory + os.pathsep + os.environ["PATH"]}):
                passed, output = helper["run_check"](directory, "a" * 40)
            self.assertFalse(passed)
            self.assertLessEqual(len(output.encode("utf-8")), 4096)
            self.assertTrue(output.endswith("[output truncated]"))

    def test_header_identity_is_strict(self):
        parse = helper["candidate_tree"]
        baseline, tree = "a" * 40, "b" * 40
        self.assertEqual(parse("noise candidate_tree=" + tree, baseline), "unavailable")
        self.assertEqual(parse("check-file-length failed baseline=" + baseline + " candidate_tree=" + tree + " changed_files=1\n", baseline), tree)
        self.assertEqual(parse("check-file-length failed baseline=" + "c" * 40 + " candidate_tree=" + tree + " changed_files=1\n", baseline), "unavailable")

class TestReviewRegressions(unittest.TestCase):
    def test_bounded_reader_rejects_special_and_large_files(self):
        with tempfile.TemporaryDirectory() as root:
            target = Path(root, "result")
            target.write_bytes(b"x" * (256 * 1024 + 1))
            with self.assertRaises((ValueError, OSError)):
                helper["read_result"](target)
            target.unlink()
            os.mkfifo(target)
            with self.assertRaises((ValueError, OSError)):
                helper["read_result"](target)
            target.unlink()
            target.symlink_to(Path(root, "missing"))
            with self.assertRaises((ValueError, OSError)):
                helper["read_result"](target)

    def test_diagnostic_is_schema_safe_and_keeps_encoded_path(self):
        source = 'changed_path_hex=6170695f6b65792e676f\n"api_key.go": 501 lines'
        result = helper["safe_diagnostic"](source)
        self.assertIn("changed_path_hex=6170695f6b65792e676f", result)
        self.assertNotIn("api_key", result.lower())
        for marker in ("system prompt", "user prompt", "assistant:", "password =", "authorization :", "bearer "):
            self.assertNotIn(marker, helper["safe_diagnostic"](marker + ".go").lower())

if __name__ == "__main__":
    unittest.main()
