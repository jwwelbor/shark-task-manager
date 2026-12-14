import json
import subprocess
import sys
import tempfile
import unittest
from pathlib import Path

HERE = Path(__file__).resolve().parent
if str(HERE) not in sys.path:
    sys.path.insert(0, str(HERE))

from review_test_env import IsolatedReviewTestCase, clean_review_env
from test_adaptive_review import scope_fixture
import adaptive_review


class TC003DuplicateMembersTest(IsolatedReviewTestCase):
    def test_cli_packet_rejects_duplicate_members_before_publication(self):
        scope = {'candidate_commit': 'c', 'candidate_tree': 't', 'diff_sha256': 'd', 'changed_files': ['a.go']}
        identity = {'commit': 'c', 'tree': 't', 'diff_sha256': 'd'}
        report = 'Scope: all candidate files and callers were inspected in the review. Findings: no issues were found. VERDICT: PASS'
        packet = {'report': report, 'decisions': {'review_contract_version': 2, 'candidate_identity': identity, 'reviewed_files': ['a.go'], 'findings': []}}
        raw = json.dumps(packet)
        self.assertEqual(adaptive_review._parse_cli_packet(raw, scope)[0], report)
        duplicate = raw.replace('"reviewed_files": ["a.go"]', '"reviewed_files": [], "reviewed_files": ["a.go"]')
        with self.assertRaisesRegex(ValueError, 'duplicate review JSON member'):
            adaptive_review._parse_cli_packet(duplicate, scope)

    def test_carry_plan_rejects_duplicate_members(self):
        packet = json.dumps({n: {} for n in 'abcdef'}).encode()
        for alias in ('carry_units', 'CARRY_UNITS'):
            plan = ('{"carry_units": [{"path": "a.go"}], "%s": []}' % alias).encode()
            with self.subTest(alias=alias), self.assertRaisesRegex(ValueError, 'duplicate review JSON member'):
                adaptive_review._attach_carry_plan(packet, plan)

    def test_public_writer_rejects_raw_duplicates_before_any_rewrite(self):
        for kind in ('angles', 'decisions'):
            for order in ('wide-first', 'empty-first', 'alias', 'single'):
                for carry in (False, True):
                    with self.subTest(kind=kind, order=order, carry=carry), tempfile.TemporaryDirectory() as tmp:
                        root = Path(tmp)
                        repo, scope, scope_file = scope_fixture(root)
                        identity = {'commit': scope['candidate_commit'], 'tree': scope['candidate_tree'], 'diff_sha256': scope['diff_sha256']}
                        last = [] if order in ('wide-first', 'single') else ['lib.go']
                        finding = {'file': 'source', 'line': 1, 'severity': 'blocker', 'rule': 'BUG', 'summary': 'bad', 'diagnosis': 'wrong', 'impact': 'bad result', 'evidence': 'observed', 'related_files': last}
                        angles = {n: {'review_contract_version': 3, 'candidate_identity': identity, 'reviewed_files': scope['changed_files'], 'findings': [finding] if n == 'a' else []} for n in 'abcdef'}
                        decision = {**finding, 'origin': 'a', 'finding_id': 'F-1', 'disposition': 'open', 'reason': 'confirmed'}
                        decisions = {'review_contract_version': 3, 'candidate_identity': identity, 'findings': [decision]}
                        angle_file, decision_file = root / 'angles.json', root / 'decisions.json'
                        angle_raw, decision_raw = json.dumps(angles), json.dumps(decisions)
                        first = '["lib.go"]' if order == 'wide-first' else '[]'
                        if order != 'single':
                            needle = '"related_files": ' + json.dumps(last)
                            duplicate = '"related_files": ' + first + ', ' + (needle.replace('related_files', 'RELATED_FILES') if order == 'alias' else needle)
                            if kind == 'angles': angle_raw = angle_raw.replace(needle, duplicate, 1)
                            else: decision_raw = decision_raw.replace(needle, duplicate, 1)
                        angle_file.write_text(angle_raw); decision_file.write_text(decision_raw)
                        body = root / 'body.txt'
                        body.write_text('Scope: all changed files and callers were inspected in the candidate. Findings: one confirmed blocker. VERDICT: FAIL')
                        command = [sys.executable, str(HERE / 'adaptive_review.py'), 'write-report', '--body-file', str(body), '--project-root', str(repo), '--source-root', str(repo), '--review-output-path', str(root / 'report.md'), '--runner-mode', 'dispatched-six-angle', '--specialists-completed', '6', '--consolidator-completed', 'true', '--fallback-reason', 'host dispatch', '--base-commit', scope['base_commit'], '--diff-path', scope['diff_path'], '--verdict', 'FAIL', '--scope-file', str(scope_file), '--angle-results', str(angle_file), '--review-decisions', str(decision_file)]
                        if carry:
                            plan = root / 'carry.json'; plan.write_text('{}')
                            command += ['--carry-plan', str(plan)]
                        result = subprocess.run(command, env=clean_review_env(root), capture_output=True, text=True)
                        metadata = json.loads(result.stdout)
                        self.assertEqual(metadata['verdict'], 'FAIL' if order == 'single' else 'INCOMPLETE', result.stdout + result.stderr)
                        self.assertEqual(result.returncode, 0 if order == 'single' else 2)


if __name__ == '__main__':
    unittest.main()
