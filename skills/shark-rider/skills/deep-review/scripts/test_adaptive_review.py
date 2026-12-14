#!/usr/bin/env python3
import argparse
import contextlib
import hashlib
import io
import hashlib
import json
import os
import re
import shlex
import stat
import subprocess
import sys
import tempfile
import time
import unittest
from unittest.mock import patch
from pathlib import Path

HERE = Path(__file__).resolve().parent
sys.path.insert(0, str(HERE))
import adaptive_review  # noqa: E402
from adaptive_review import (  # noqa: E402
    Capabilities,
    cli_candidates,
    select_runner,
    valid_adversarial_output,
    validate_review_decisions,
    run_bounded_reviewer,
)
from review_test_env import IsolatedReviewTestCase, clean_review_env  # noqa: E402


class BoundedReviewerTest(IsolatedReviewTestCase):
    def test_windows_fails_closed_before_launch(self):
        with patch('adaptive_review.os.name', 'nt'), patch('adaptive_review.subprocess.Popen') as process:
            with self.assertRaisesRegex(OSError, 'process-tree cleanup'):
                run_bounded_reviewer(['reviewer'], None, 1)
            process.assert_not_called()

    @unittest.skipIf(os.name == 'nt', 'uses POSIX process groups')
    def test_excess_output_is_bounded_and_rejected(self):
        script = "import sys; sys.stdout.write('x' * (9 * 1024 * 1024)); sys.stdout.flush()"
        result = run_bounded_reviewer([sys.executable, '-c', script], None, 5)
        self.assertNotEqual(result.returncode, 0)
        self.assertLessEqual(len(result.stdout), 8 * 1024 * 1024)

    @unittest.skipIf(os.name == 'nt', 'uses POSIX process groups')
    def test_closed_output_pipes_do_not_bypass_timeout(self):
        script = "import os,time; os.close(1); os.close(2); time.sleep(10)"
        start = time.monotonic()
        result = run_bounded_reviewer([sys.executable, '-c', script], None, 0.2)
        self.assertNotEqual(result.returncode, 0)
        self.assertLess(time.monotonic() - start, 3)

    @unittest.skipIf(os.name == 'nt', 'uses POSIX process groups')
    def test_parent_exit_with_child_holding_stderr_is_bounded(self):
        with tempfile.TemporaryDirectory() as tmp:
            marker = Path(tmp) / 'child-survived'
            child = "import time,pathlib; time.sleep(1); pathlib.Path(" + repr(str(marker)) + ").write_text('alive')"
            parent = "import subprocess,sys; subprocess.Popen([sys.executable, '-c', " + repr(child) + "], stdout=subprocess.DEVNULL); print('parent exited')"
            result = run_bounded_reviewer([sys.executable, '-c', parent], tmp, 0.2)
            self.assertNotEqual(result.returncode, 0)
            time.sleep(1.1)
            self.assertFalse(marker.exists())


def scope_fixture(root):
    repo = root / 'repo'
    repo.mkdir()
    def git(*args):
        return subprocess.run(['git', '-c', 'commit.gpgsign=false', '-c', 'core.hooksPath=/dev/null', *args], cwd=repo, check=True, capture_output=True, text=True).stdout.strip()
    git('init', '-b', 'main')
    git('config', 'commit.gpgsign', 'false')
    git('config', 'user.name', 'Test')
    git('config', 'user.email', 'test@example.invalid')
    (repo / 'source').write_text('old')
    (repo / 'lib.go').write_text('package lib\n')
    git('add', 'source', 'lib.go')
    git('commit', '-m', 'base')
    git('checkout', '-b', 'candidate')
    (repo / 'source').write_text('new')
    git('commit', '-am', 'candidate')
    capture = subprocess.run(['bash', str(HERE / 'get_diff.sh')], cwd=repo, check=True, capture_output=True, text=True, env=clean_review_env(root))
    scope = json.loads(capture.stdout)
    scope_file = root / 'scope.json'
    scope_file.write_text(capture.stdout)
    return repo, scope, scope_file


def review_packet(scope):
    identity = {'commit': scope['candidate_commit'], 'tree': scope['candidate_tree'], 'diff_sha256': scope['diff_sha256']}
    return {'report': 'REVIEWED SCOPE: fixture files and coverage\nFINDINGS: none\nThe adversarial review is complete and evidence was checked.\nVERDICT: PASS',
            'decisions': {'review_contract_version': 2, 'candidate_identity': identity, 'reviewed_files': list(scope['changed_files']), 'findings': []}}


def verdict_packet(scope, verdict):
    identity = {'commit': scope['candidate_commit'], 'tree': scope['candidate_tree'], 'diff_sha256': scope['diff_sha256']}
    if verdict == 'PASS':
        report = ('Scope: every changed file and related caller was inspected. Findings: none. '
                  'The frozen candidate was checked against the complete manifest. VERDICT: PASS')
        finding = None
    elif verdict == 'PASS-WITH-TRIAGE':
        report = ('CURRENT_REVIEW_STATUS: COMPLETE\nScope: every changed file and related caller was inspected. '
                  'Findings: one substantive validation issue is retained. VERDICT: PASS-WITH-TRIAGE\n'
                  'FINDING_DETAIL: INCOMPLETE VALIDATION | F-1 | non-blocker | triage')
        finding = {'finding_id': 'F-1', 'file': 'source', 'line': 1, 'severity': 'non-blocker',
                   'rule': 'INPUT', 'summary': 'validation issue', 'diagnosis': 'required input is unchecked', 'impact': 'caller accepts malformed input', 'evidence': 'empty input returned success',
                   'disposition': 'triage', 'reason': 'tracked for host triage'}
    else:
        report = ('CURRENT_REVIEW_STATUS: COMPLETE\nScope: every changed file and related caller was inspected. '
                  'Findings: a blocking validation defect remains. VERDICT: FAIL\n'
                  'FINDING_DETAIL: INCOMPLETE VALIDATION | F-1 | blocker | open')
        finding = {'finding_id': 'F-1', 'file': 'source', 'line': 1, 'severity': 'blocker',
                   'rule': 'INPUT', 'summary': 'validation defect', 'diagnosis': 'required input is unchecked', 'impact': 'caller accepts malformed input', 'evidence': 'empty input returned success',
                   'disposition': 'open', 'reason': 'candidate evidence confirms the defect'}
    decisions = {'review_contract_version': 2, 'candidate_identity': identity, 'reviewed_files': list(scope['changed_files']),
                 'findings': [] if finding is None else [finding]}
    return {'report': report, 'decisions': decisions}


def fake_reviewer(path, packet):
    path.write_text("#!/bin/sh\nprintf '%s\\n' " + shlex.quote(json.dumps(packet)) + "\n")
    path.chmod(path.stat().st_mode | stat.S_IXUSR)


class AdaptiveReviewTests(IsolatedReviewTestCase):
    @unittest.skipIf(os.name == 'nt', 'uses an executable reviewer fixture')
    def test_public_writers_preserve_the_requested_and_observed_models(self):
        with tempfile.TemporaryDirectory() as tmp:
            root = Path(tmp)
            repo, scope, scope_file = scope_fixture(root)
            packet = review_packet(scope)
            reviewer = root / "codex"
            fake_reviewer(reviewer, packet)
            body, decisions, prompt = (root / name for name in ("body", "decisions", "prompt"))
            body.write_text(packet["report"])
            decisions.write_text(json.dumps(packet["decisions"]))
            prompt.write_text("Review the captured changes.")
            entries = {
                "run-cli": ["--codex-command", str(reviewer), "--host", "claude",
                            "--no-workflow-available", "--no-agent-dispatch-available",
                            "--prompt-file", str(prompt)],
                "write-report": ["--body-file", str(body), "--review-decisions", str(decisions),
                                 "--runner-mode", "adversarial-cli", "--adversarial-model", "codex",
                                 "--fallback-reason", "dispatch unavailable", "--specialists-completed", "0",
                                 "--consolidator-completed", "true", "--verdict", "PASS"],
            }
            for entry, options in entries.items():
                for requested in (None, "", "requested-test"):
                    observed_values = (None, "observed-test") if entry == "run-cli" else ("observed-test",)
                    for observed in observed_values:
                        with self.subTest(entry=entry, requested=requested, observed=observed):
                            report = root / f"{entry}-{requested}-{observed}.md"
                            argv = [sys.executable, str(HERE / "adaptive_review.py"), entry, *options,
                                    "--project-root", str(repo), "--source-root", str(repo),
                                    "--base-commit", scope["base_commit"], "--scope-file", str(scope_file),
                                    "--diff-path", scope["diff_path"], "--review-output-path", str(report)]
                            if entry == "write-report":
                                packet_bytes = json.dumps({"report": packet["report"], "decisions": packet["decisions"]}, separators=(",", ":"), sort_keys=True).encode("utf-8")
                                attempts_path = root / f"attempts-{requested}-{observed}.json"
                                attempts_bytes = (json.dumps([{
                                    "attempt": 1, "attempt_ref": "deep-review-cli:1", "cli": "codex", "outcome": "accepted",
                                    "worker_id": "recording-worker", "observed_provider": "openai", "observed_model": observed,
                                    "evidence_ref": "codex-rollout:recording-worker", "requested_model": requested,
                                    "fallback_reason": "dispatch unavailable",
                                    "packet_sha256": hashlib.sha256(packet_bytes).hexdigest(),
                                }]) + "\n").encode("utf-8")
                                attempts_path.write_bytes(attempts_bytes)
                                argv.extend(["--attempts-file", str(attempts_path),
                                             "--expected-attempts-sha256", hashlib.sha256(attempts_bytes).hexdigest()])
                            if requested is not None:
                                argv.extend(["--requested-model", requested])
                            if observed is not None:
                                argv.extend(["--effective-model", observed])
                            run = subprocess.run(argv, capture_output=True, text=True)
                            self.assertEqual(run.returncode, 0, (argv, run.stderr, run.stdout))
                            result = json.loads(run.stdout)
                            self.assertEqual(result["verdict"], "PASS")
                            self.assertEqual(result["requested_model"], requested)
                            self.assertEqual(result["effective_model"], observed)
                            request_label = "unknown" if requested is None else requested
                            self.assertIn(f"**Requested model:** `{request_label}` · "
                                          f"**Verified effective model:** `{observed or 'unknown'}`",
                                          report.read_text().split("\n---\n", 1)[0])
    def test_incomplete_writer_counts_the_retained_specialist_replies(self):
        # B087 F3: a failed consolidation does not undo completed inspections.
        with tempfile.TemporaryDirectory() as tmp:
            root = Path(tmp)
            repo, scope, scope_file = scope_fixture(root)
            reply = review_packet(scope)['decisions']
            body = root / 'body.md'
            reason = 'consolidator returned a malformed report'
            body.write_text('INCOMPLETE: ' + reason)
            angle_file = root / 'angles.json'
            for usable, claimed in [(6, 0), (6, 'unknown'), (6, 6), (5, 6), (0, 'unknown'), (None, 0)]:
                with self.subTest(usable=usable, claimed=claimed):
                    packets = None
                    expected = 'unknown' if usable is None else usable
                    if usable is not None:
                        packets = {label: reply if i < usable else {} for i, label in enumerate('abcdef')}
                    angle_file.write_text(json.dumps(packets))
                    report = root / f'report-{usable}-{claimed}.md'
                    diagnostic = reason if usable == 6 else 'specialist dispatch incomplete'
                    result = subprocess.run([
                        sys.executable, str(HERE / 'adaptive_review.py'), 'write-report',
                        '--runner-mode', 'incomplete', '--specialists-completed', str(claimed),
                        '--consolidator-completed', 'false', '--verdict', 'INCOMPLETE',
                        '--angle-results', str(angle_file), '--fallback-reason', diagnostic,
                        '--body-file', str(body), '--review-output-path', str(report),
                        '--scope-file', str(scope_file), '--project-root', str(repo),
                        '--source-root', str(repo), '--diff-path', scope['diff_path'],
                        '--base-commit', scope['base_commit'],
                    ], capture_output=True, text=True)
                    self.assertEqual(result.returncode, 2, result.stderr)
                    metadata = json.loads(result.stdout)
                    self.assertEqual(metadata['specialists_completed'], expected)
                    self.assertIs(metadata['consolidator_completed'], False)
                    self.assertEqual(metadata['verdict'], 'INCOMPLETE')
                    self.assertEqual(Path(metadata['retained_angles']).read_bytes(), angle_file.read_bytes())
                    saved = report.read_text()
                    self.assertIn(f'`specialists_completed={expected}`', saved)
                    self.assertIn(diagnostic, metadata['fallback_reason'])
                    if claimed != expected:
                        self.assertIn(f'specialists_completed={claimed}', metadata['fallback_reason'])
                        self.assertIn(metadata['fallback_reason'], saved)

    @unittest.skipIf(os.name == 'nt', 'uses byte filenames and executable fixtures')
    def test_cli_selects_only_utf8_packets_and_attributes_the_selected_attempt(self):
        with tempfile.TemporaryDirectory() as tmp:
            root = Path(tmp)
            repo, _, scope_file = scope_fixture(root)
            prompt = root / 'prompt'
            prompt.write_text('Inspect the frozen changes.')
            attempts = root / 'attempts'
            replacement = b'caf\xef\xbf\xbd.txt'
            raw_byte = b'caf\xe9.txt'
            for filename in (replacement, raw_byte):
                base = subprocess.check_output(['git', 'rev-parse', 'HEAD'], cwd=repo, text=True).strip()
                (repo / os.fsdecode(filename)).write_text('review this change')
                subprocess.run(['git', 'add', '--', filename], cwd=repo, check=True)
                subprocess.run(['git', 'commit', '-qm', 'change named file'], cwd=repo, check=True)
                capture = subprocess.check_output(['bash', str(HERE / 'get_diff.sh')], cwd=repo,
                                                  env=clean_review_env(root, REVIEW_BASE=base))
                scope_file.write_bytes(capture)
                scope = json.loads(capture)
                self.assertEqual([os.fsencode(p) for p in scope['changed_files']], [filename])

                def reviewer(cli, spelling, diagnostic):
                    path = root / cli
                    packet = review_packet(scope)
                    packet['report'] += '\nReview supplied by ' + cli
                    packet['decisions']['reviewed_files'] = ['WIRE_NAME']
                    if cli == 'claude':
                        packet['decisions']['reviewed_files'].append('source')
                    wire = json.dumps(packet).encode().replace(b'WIRE_NAME', spelling)
                    path.write_text(
                        '#!/usr/bin/env python3\nimport sys\nfrom pathlib import Path\n'
                        f'with open({filename!r}, "rb") as f: assert f.read() == b"review this change"\n'
                        + ('assert Path("source").read_text() == "new"\n' if cli == 'claude' else '')
                        + f'with open({str(attempts)!r}, "a") as f: print({cli!r}, file=f)\n'
                        + f'sys.stdout.buffer.write({wire!r})\nsys.stderr.buffer.write({diagnostic!r})\n')
                    path.chmod(0o700)
                    return path

                exact = filename if filename == replacement else br'caf\udce9.txt'
                cases = [('literal-or-escaped', exact, raw_byte, 'codex'),
                         ('fallback', raw_byte, exact, 'claude'),
                         ('verified-fallback', raw_byte, exact, 'claude'),
                         ('both-malformed', raw_byte, raw_byte, None),
                         ('restored', exact, raw_byte, 'codex')]
                if filename == replacement:
                    cases.append(('both-usable', exact, exact, 'codex'))
                    cases.append(('different-byte', br'caf\udce9.txt', br'caf\udce9.txt', None))
                # R40 F3: change only the producing attempt's stderr, keeping both
                # stdout packets and the other attempt's diagnostic unchanged.
                trials = [(*case, b'\xe9') for case in cases]
                if filename == replacement:
                    paired = {'literal-or-escaped', 'both-usable', 'verified-fallback'}
                    trials.extend((*case, b'') for case in cases if case[0] in paired)
                for case, preferred, fallback, selected, diagnostic in trials:
                    with self.subTest(filename=filename, case=case, diagnostic=diagnostic):
                        attempts.write_text('')
                        report = root / f'{filename.hex()}-{case}-{diagnostic.hex()}.md'
                        preferred_cli = reviewer('codex', preferred, diagnostic if selected != 'claude' else b'')
                        fallback_cli = reviewer('claude', fallback, diagnostic if selected == 'claude' else b'')
                        result = subprocess.run([sys.executable, str(HERE / 'adaptive_review.py'), 'run-cli',
                            '--project-root', str(repo), '--source-root', str(repo), '--base-commit', base,
                            '--scope-file', str(scope_file), '--diff-path', scope['diff_path'],
                            '--prompt-file', str(prompt), '--review-output-path', str(report),
                            '--no-workflow-available', '--no-agent-dispatch-available', '--host', 'claude',
                            '--requested-model', 'requested', '--effective-model', 'verified-preferred',
                            *(['--fallback-effective-model', 'verified-second'] if case == 'verified-fallback' else []),
                            '--codex-command', str(preferred_cli), '--claude-command', str(fallback_cli)],
                            capture_output=True, text=True)
                        self.assertEqual(result.returncode, 0 if selected else 2, result.stderr)
                        metadata = json.loads(result.stdout)
                        saved = report.read_text()
                        self.assertEqual(attempts.read_text().splitlines(),
                                         ['codex'] if selected == 'codex' else ['codex', 'claude'])
                        self.assertEqual(metadata['verdict'], 'PASS' if selected else 'INCOMPLETE')
                        self.assertEqual(metadata['specialists_completed'], 0)
                        self.assertEqual(metadata['consolidator_completed'], selected is not None)
                        self.assertIn('`specialists_completed=0`', saved)
                        self.assertIn(f'`consolidator_completed={selected is not None}`', saved)
                        self.assertIsNone(metadata.get('cost'))
                        self.assertEqual(metadata['adversarial_model'], selected)
                        self.assertEqual(metadata['requested_model'], 'requested')
                        self.assertIn('**Requested model:** `requested`', saved)
                        self.assertIn(f"**Verdict:** {metadata['verdict']}", saved)
                        if selected:
                            model = 'verified-preferred' if selected == 'codex' else None
                            if case == 'verified-fallback':
                                model = 'verified-second'
                            self.assertEqual(metadata['effective_model'], model)
                            self.assertIn(f'**Adversarial model:** `{selected}`', saved)
                            self.assertIn(f"**Verified effective model:** `{model or 'unknown'}`", saved)
                            if selected == 'claude':
                                self.assertIn('codex: invalid structured review', metadata['fallback_reason'])
                                self.assertIn('using claude CLI', metadata['fallback_reason'])
                                self.assertIn(metadata['fallback_reason'], saved)
                            self.assertIn('Review supplied by ' + selected, saved)
                            sidecar = Path(metadata['retained_decisions']).read_bytes()
                            self.assertEqual(hashlib.sha256(sidecar).hexdigest(), metadata['decisions_sha256'])
                            self.assertIn(metadata['decisions_sha256'], saved)
                            self.assertEqual([os.fsencode(p) for p in json.loads(sidecar)['reviewed_files']],
                                             [filename] + ([b'source'] if selected == 'claude' else []))
                        else:
                            self.assertNotIn('retained_decisions', metadata)
                        if case in ('fallback', 'verified-fallback', 'both-malformed', 'different-byte'):
                            reason = 'coverage' if case == 'different-byte' else 'utf-8'
                            self.assertIn(reason, metadata['fallback_reason'].lower())
                            self.assertIn(reason, saved.lower())

    def test_review_contract_requires_impact_and_rejects_nit_severity(self):
        scope = {'candidate_commit': 'c', 'candidate_tree': 't', 'diff_sha256': 'd'}
        identity = {'commit': 'c', 'tree': 't', 'diff_sha256': 'd'}
        raw = {'file': 'a.go', 'line': 3, 'severity': 'non-blocker', 'rule': 'CONTRACT',
               'summary': 'missing audit event', 'diagnosis': 'event is not emitted',
               'evidence': 'event stream is empty after the required write', 'impact': 'audit consumer loses the required event'}
        decisions = {'review_contract_version': 2, 'candidate_identity': identity,
                     'findings': [{**raw, 'disposition': 'triage', 'reason': 'route to owning task'}]}
        validate_review_decisions(decisions, scope, [raw], 'PASS-WITH-TRIAGE')
        decisions['findings'][0].pop('impact')
        with self.assertRaisesRegex(ValueError, 'malformed'):
            validate_review_decisions(decisions, scope, [raw], 'PASS-WITH-TRIAGE')
        decisions['findings'][0] = {**raw, 'severity': 'nit', 'disposition': 'triage', 'reason': 'style'}
        with self.assertRaisesRegex(ValueError, 'malformed'):
            validate_review_decisions(decisions, scope, [raw], 'PASS-WITH-TRIAGE')

    def test_published_angle_packets_at_dispatched_writer(self):
        with tempfile.TemporaryDirectory() as tmp:
            root = Path(tmp)
            repo, scope, scope_path = scope_fixture(root)
            identity = review_packet(scope)['decisions']['candidate_identity']
            files = scope['changed_files']
            examples = sorted((HERE.parent / 'references').glob('angle-*.md'))
            self.assertEqual(len(examples), 6)
            for label, example in zip('abcdef', examples):
                packet = json.loads(example.read_text().split('```json\n')[-1].split('```')[0])
                packet.update(candidate_identity=identity, reviewed_files=files)
                finding = packet['findings'][0]
                finding.update(file=files[0], line=1, severity='blocker', rule=finding['rule'].split('|')[0])
                for has_finding in (False, True):
                    with self.subTest(angle=label, substantive=has_finding):
                        packets = {key: dict(packet, findings=[]) for key in 'abcdef'}
                        decisions = dict(review_packet(scope)['decisions'])
                        body = review_packet(scope)['report']
                        verdict = 'PASS'
                        if has_finding:
                            packets[label]['findings'] = [finding]
                            decisions['findings'] = [dict(finding, disposition='open', reason='reproduced')]
                            body = ('Scope: complete inspection of source. Findings: ' + finding['diagnosis']
                                    + ' at source:1. Correction: ' + finding['correction'] + '. Verdict: FAIL')
                            verdict = 'FAIL'
                        (root / 'angles').write_text(json.dumps(packets))
                        (root / 'decisions').write_text(json.dumps(decisions))
                        (root / 'body').write_text(body)
                        report = root / f'{label}-{verdict}.md'
                        result = subprocess.run([sys.executable, str(HERE / 'adaptive_review.py'), 'write-report',
                            '--project-root', str(repo), '--source-root', str(repo), '--body-file', str(root / 'body'),
                            '--review-output-path', str(report), '--scope-file', str(scope_path),
                            '--base-commit', scope['base_commit'], '--diff-path', scope['diff_path'],
                            '--runner-mode', 'dispatched-six-angle', '--specialists-completed', '6',
                            '--consolidator-completed', 'true', '--fallback-reason', 'native Workflow unavailable',
                            '--angle-results', str(root / 'angles'), '--review-decisions', str(root / 'decisions'),
                            '--verdict', verdict], capture_output=True, text=True)
                        self.assertEqual(result.returncode, 0, result.stdout + result.stderr)
                        saved = json.loads(result.stdout)
                        self.assertEqual(saved['verdict'], verdict)
                        self.assertEqual(json.loads(Path(saved['retained_decisions']).read_text()), decisions)
                        self.assertEqual(json.loads(Path(saved['retained_angles']).read_text()), packets)

    def test_malformed_and_unsupported_members_at_validation(self):
        identity = {'commit': 'c', 'tree': 't', 'diff_sha256': 'd'}
        scope = {'candidate_commit': 'c', 'candidate_tree': 't', 'diff_sha256': 'd', 'changed_files': ['source']}
        finding = dict(file='source', line=1, severity='non-blocker', rule='DRY', summary='double entry',
                       diagnosis='two manual registrations', impact='must edit two sites', evidence='rotation: lines 1 and 4',
                       disposition='triage', reason='filed')
        invalid = [None, 'not a finding', [], dict(finding, impact='  '), dict(finding, evidence='  '),
                   {key: value for key, value in finding.items() if key != 'evidence'}]
        for member in [finding, *invalid]:
            packet = {'review_contract_version': 2, 'candidate_identity': identity, 'reviewed_files': ['source'],
                      'findings': [member]}
            for boundary in ('angle', 'decision'):
                with self.subTest(boundary=boundary, member=member):
                    def validate():
                        if boundary == 'angle':
                            return adaptive_review._angle_findings('b', packet, scope)
                        return validate_review_decisions(packet, scope, [], 'PASS-WITH-TRIAGE')
                    if member is finding:
                        validate()
                    else:
                        with self.assertRaisesRegex(ValueError, 'malformed'):
                            validate()

    def test_parent_capture_retains_exact_scope_and_reports_drift(self):
        with tempfile.TemporaryDirectory() as tmp:
            path = Path(tmp) / "review.md"
            exact = b'{"diff_path":"original","candidate_commit":"abc"}\n'
            metadata = {"generated": "now", "runner_mode": "dispatched-six-angle",
                        "specialists_completed": 6, "consolidator_completed": True,
                        "base_commit": "base", "diff_path": "original", "verdict": "PASS",
                        "_scope": json.loads(exact), "_diff_bytes": b"diff",
                        "_parent_scope_bytes": exact, "source_drift": True}
            adaptive_review.persist_report(path, "VERDICT: PASS", metadata)
            self.assertEqual(Path(str(path) + ".scope.json").read_bytes(), exact)
            self.assertIn("**Source drift since frozen capture:** yes", path.read_text())

    def test_persisted_report_keeps_requested_and_effective_model_distinct(self):
        metadata = {
            'generated': 'timestamp', 'runner_mode': 'dispatched-six-angle',
            'specialists_completed': 6, 'consolidator_completed': True,
            'adversarial_model': None, 'fallback_reason': None,
            'base_commit': 'base', 'diff_path': 'diff', 'candidate_commit': 'candidate',
            'candidate_tree': 'tree', 'diff_sha256': 'digest', 'repair_plan_sha256': 'plan',
            'changed_files': ['a.go'], 'retained_scope': 'scope', 'retained_angles': 'angles',
            'scope_sha256': 'scope-digest', 'retained_decisions': 'decisions',
            'decisions_sha256': 'decisions-digest', 'angles_sha256': 'angles-digest',
            'review_contract_version': 2, 'requested_model': '', 'effective_model': 'observed-model',
            'verdict': 'PASS',
        }
        header = adaptive_review._report_header(metadata)
        self.assertIn('**Review contract:** `2`', header)
        self.assertIn('**Requested model:** ``', header)
        self.assertIn('**Verified effective model:** `observed-model`', header)

    @unittest.skipIf(os.name == 'nt', 'uses executable fixtures and process groups')
    def test_cli_selection_enforces_each_stream_limit_per_attempt(self):
        # B087 F3 (R48): 8 MiB raw bytes per stream per attempt, fixed here
        # independently of the reader constant.
        limit = 8 * 1024 * 1024
        with tempfile.TemporaryDirectory() as tmp:
            root = Path(tmp)
            repo, _, scope_file = scope_fixture(root)
            base = subprocess.check_output(['git', 'rev-parse', 'HEAD'], cwd=repo, text=True).strip()
            (repo / 'changed.txt').write_text('review this change')
            subprocess.run(['git', 'add', 'changed.txt'], cwd=repo, check=True)
            subprocess.run(['git', 'commit', '-qm', 'change file'], cwd=repo, check=True)
            capture = subprocess.check_output(['bash', str(HERE / 'get_diff.sh')], cwd=repo,
                                              env=clean_review_env(root, REVIEW_BASE=base))
            scope_file.write_bytes(capture)
            scope = json.loads(capture)
            prompt = root / 'prompt'
            prompt.write_text('Inspect the frozen changes.')
            attempts = root / 'attempts'

            def reviewer(cli, code=0, out_extra=0, err=0, malformed=False):
                packet = review_packet(scope)
                packet['report'] += '\nReview supplied by ' + cli
                if cli == 'claude':
                    packet['decisions']['reviewed_files'].append('source')
                wire = json.dumps(packet).encode()
                if malformed:
                    wire = b'caf\xe9'
                wire += b' ' * (limit - len(wire) + out_extra) if out_extra is not None else b''
                path = root / cli
                path.write_text(
                    '#!/usr/bin/env python3\nimport sys\n'
                    'assert open("changed.txt", "rb").read() == b"review this change"\n'
                    + ('assert open("source").read() == "new"\n' if cli == 'claude' else '')
                    + f'open({str(attempts)!r}, "a").write({cli!r} + "\\n")\n'
                    + f'sys.stdout.buffer.write({wire!r}); sys.stdout.flush()\n'
                    + f'sys.stderr.buffer.write(b"\\xe9" * {err}); sys.stderr.flush()\n'
                    + f'sys.exit({code})\n')
                path.chmod(0o700)
                return path

            def run(name, preferred, fallback):
                attempts.write_text('')
                report = root / f'{name}.md'
                missing = root / 'missing-claude'
                result = subprocess.run([sys.executable, str(HERE / 'adaptive_review.py'), 'run-cli',
                    '--project-root', str(repo), '--source-root', str(repo), '--base-commit', base,
                    '--scope-file', str(scope_file), '--diff-path', scope['diff_path'],
                    '--prompt-file', str(prompt), '--review-output-path', str(report),
                    '--no-workflow-available', '--no-agent-dispatch-available', '--host', 'claude',
                    '--requested-model', 'R', '--effective-model', 'verified-P',
                    '--fallback-effective-model', 'verified-F',
                    '--codex-command', str(preferred),
                    '--claude-command', str(fallback if fallback else missing)],
                    capture_output=True, text=True)
                return result, report

            def assert_success(name, result, report, selected, calls):
                self.assertEqual(result.returncode, 0, name + result.stderr)
                metadata = json.loads(result.stdout)
                saved = report.read_text()
                self.assertEqual(attempts.read_text().splitlines(), calls, name)
                self.assertEqual(metadata['verdict'], 'PASS', name)
                self.assertEqual(metadata['adversarial_model'], selected, name)
                self.assertEqual(metadata['effective_model'], 'verified-P' if selected == 'codex' else 'verified-F', name)
                self.assertEqual(metadata['requested_model'], 'R')
                self.assertEqual(metadata['specialists_completed'], 0)
                self.assertTrue(metadata['consolidator_completed'])
                self.assertIn('Review supplied by ' + selected, saved)
                self.assertNotIn('Review supplied by ' + ('claude' if selected == 'codex' else 'codex'), saved)
                sidecar = Path(metadata['retained_decisions']).read_bytes()
                self.assertEqual(hashlib.sha256(sidecar).hexdigest(), metadata['decisions_sha256'], name)
                self.assertIn(metadata['decisions_sha256'], saved)
                reviewed = json.loads(sidecar)['reviewed_files']
                self.assertEqual(('source' in reviewed), selected == 'claude', name)

            def assert_exhausted(name, result, report, calls, reasons):
                self.assertEqual(result.returncode, 2, name + result.stderr)
                metadata = json.loads(result.stdout)
                saved = report.read_text()
                self.assertEqual(attempts.read_text().splitlines(), calls, name)
                self.assertEqual(metadata['verdict'], 'INCOMPLETE', name)
                self.assertEqual(metadata['requested_model'], 'R')
                self.assertIsNone(metadata['effective_model'])
                self.assertEqual(metadata['specialists_completed'], 0)
                self.assertFalse(metadata['consolidator_completed'])
                self.assertNotIn('retained_decisions', metadata)
                self.assertNotIn('decisions_sha256', metadata)
                self.assertIn('INCOMPLETE', saved)
                positions = [metadata['fallback_reason'].find(r) for r in reasons]
                self.assertTrue(all(p >= 0 for p in positions), (name, reasons, metadata['fallback_reason']))
                self.assertEqual(positions, sorted(positions), name)
                self.assertNotIn('Review supplied by', saved)

            # Stderr limit, independently for the preferred attempt.
            result, report = run('p-at', reviewer('codex', err=limit), reviewer('claude'))
            assert_success('p-at', result, report, 'codex', ['codex'])
            result, report = run('p-over', reviewer('codex', err=limit + 1), reviewer('claude'))
            assert_success('p-over', result, report, 'claude', ['codex', 'claude'])
            # Stdout limit, independently of stderr; both streams exactly full is eligible.
            result, report = run('both-at', reviewer('codex', err=limit), reviewer('claude'))
            assert_success('both-at', result, report, 'codex', ['codex'])
            result, report = run('out-over', reviewer('codex', out_extra=1, err=limit), reviewer('claude'))
            assert_success('out-over', result, report, 'claude', ['codex', 'claude'])
            result, report = run('err-over-only', reviewer('codex', err=limit + 1), reviewer('claude'))
            assert_success('err-over-only', result, report, 'claude', ['codex', 'claude'])
            # Fixed preferred failures, then a fallback at and over each limit.
            for label, failing_kwargs in (('exit7', {'code': 7}), ('malformed', {'malformed': True})):
                failing = reviewer('codex', **failing_kwargs)
                reason = 'non-zero exit status 7' if label == 'exit7' else 'invalid structured review'
                result, report = run(label + '-at', failing, reviewer('claude', err=limit))
                assert_success(label + '-at', result, report, 'claude', ['codex', 'claude'])
                self.assertIn(reason, json.loads(result.stdout)['fallback_reason'])
                result, report = run(label + '-fb-err', failing, reviewer('claude', err=limit + 1))
                assert_exhausted(label + '-fb-err', result, report, ['codex', 'claude'], [reason, 'claude: non-zero exit status 1'])
                result, report = run(label + '-fb-out', failing, reviewer('claude', out_extra=1))
                assert_exhausted(label + '-fb-out', result, report, ['codex', 'claude'], [reason, 'claude: non-zero exit status 1'])
            # Both attempts over their limit are recorded in order.
            result, report = run('both-fail', reviewer('codex', err=limit + 1), reviewer('claude', err=limit + 1))
            assert_exhausted('both-fail', result, report, ['codex', 'claude'],
                             ['codex: non-zero exit status 1', 'claude: non-zero exit status 1'])
            # A fallback after preferred exit 7 starts with a full allowance of its own.
            result, report = run('fresh-allowance', reviewer('codex', code=7, out_extra=0, err=limit),
                                 reviewer('claude', out_extra=0, err=limit))
            assert_success('fresh-allowance', result, report, 'claude', ['codex', 'claude'])
            # Only one eligible executable.
            result, report = run('solo-at', reviewer('codex', err=limit), None)
            assert_success('solo-at', result, report, 'codex', ['codex'])
            result, report = run('solo-over', reviewer('codex', err=limit + 1), None)
            assert_exhausted('solo-over', result, report, ['codex'], ['codex: non-zero exit status 1'])

    @unittest.skipIf(os.name == 'nt', 'uses executable fixtures')
    def test_cli_attributes_each_post_selection_scope_failure(self):
        # B087 F3 (R46): after a reviewer reads candidate A, the checkout may move to B
        # while A's capture stays readable. Each cause needs its own diagnosis.
        with tempfile.TemporaryDirectory() as tmp:
            root = Path(tmp)
            repo, scope, scope_file = scope_fixture(root)
            base = scope['base_commit']
            prompt = root / 'prompt'
            prompt.write_text('Inspect the frozen changes.')
            reviewer = root / 'reviewer'
            mutation = root / 'mutation'

            def run(name, action):
                mutation.write_text(action)
                packet = review_packet(scope)
                reviewer.write_text(
                    '#!/usr/bin/env python3\nimport subprocess, sys\n'
                    'assert open("source").read() == "new"\n'
                    f'sys.stdout.write({json.dumps(packet)!r})\n'
                    f'exec(open({str(mutation)!r}).read())\n')
                reviewer.chmod(0o700)
                report = root / f'{name}.md'
                result = subprocess.run([sys.executable, str(HERE / 'adaptive_review.py'), 'run-cli',
                    '--project-root', str(repo), '--source-root', str(repo), '--base-commit', base,
                    '--scope-file', str(scope_file), '--diff-path', scope['diff_path'],
                    '--prompt-file', str(prompt), '--review-output-path', str(report),
                    '--no-workflow-available', '--no-agent-dispatch-available', '--host', 'claude',
                    '--requested-model', 'R', '--effective-model', 'verified',
                    '--codex-command', str(reviewer), '--claude-command', str(root / 'absent')],
                    capture_output=True, text=True)
                return result, report

            def git(*args):
                subprocess.run(['git', '-c', 'commit.gpgsign=false', '-c', 'core.hooksPath=/dev/null', *args],
                               cwd=repo, check=True, capture_output=True)

            def assert_incomplete(name, result, report, reason):
                self.assertEqual(result.returncode, 2, name + result.stderr)
                metadata = json.loads(result.stdout)
                self.assertEqual(metadata['verdict'], 'INCOMPLETE', name)
                self.assertEqual(metadata['specialists_completed'], 0)
                self.assertFalse(metadata['consolidator_completed'])
                self.assertNotIn('retained_decisions', metadata)
                self.assertIn(reason, metadata['fallback_reason'], name)
                self.assertIn(reason, report.read_text(), name)

            result, report = run('a', 'pass\n')
            self.assertEqual(result.returncode, 0, result.stderr)
            self.assertEqual(json.loads(result.stdout)['verdict'], 'PASS')

            result, report = run('missing', f'import os; os.rename({str(scope_file)!r}, {str(scope_file) + ".gone"!r})\n')
            assert_incomplete('missing', result, report, 'scope')
            self.assertNotIn('candidate changed since scope capture', json.loads(result.stdout)['fallback_reason'])
            os.rename(str(scope_file) + '.gone', scope_file)

            # Checkout moves to B with A's scope and diff still readable and byte-identical.
            drift = ('import subprocess\n'
                     f'subprocess.run(["git", "-c", "commit.gpgsign=false", "-c", "core.hooksPath=/dev/null", "commit", "--allow-empty", "-qm", "B"], cwd={str(repo)!r}, check=True)\n')
            head = subprocess.check_output(['git', 'rev-parse', 'HEAD'], cwd=repo, text=True).strip()
            result, report = run('drift', drift)
            assert_incomplete('drift', result, report, 'candidate changed since scope capture')
            self.assertNotEqual(subprocess.check_output(['git', 'rev-parse', 'HEAD'], cwd=repo, text=True).strip(), head)
            git('reset', '-q', '--hard', head)

            # Restored control on the original capture passes again.
            result, report = run('restored', 'pass\n')
            self.assertEqual(result.returncode, 0, result.stderr)
            self.assertEqual(json.loads(result.stdout)['verdict'], 'PASS')

    @unittest.skipIf(os.name == 'nt', 'uses shell executable fixture')
    def test_scope_timeout_produces_structured_failure_and_report(self):
        with tempfile.TemporaryDirectory() as tmp:
            root = Path(tmp)
            repo, scope, scope_file = scope_fixture(root)
            fake_bin = root / 'bin'
            fake_bin.mkdir()
            git = fake_bin / 'git'
            git.write_text('#!/bin/sh\nsleep 3\n')
            git.chmod(0o700)
            env = clean_review_env(root, PATH=str(fake_bin) + os.pathsep + os.environ['PATH'], SHARK_REVIEW_GIT_TIMEOUT='0.2')
            script = str(HERE / 'adaptive_review.py')
            validate = subprocess.run([sys.executable, script, 'validate-scope', '--scope-file', str(scope_file), '--project-root', str(repo), '--source-root', str(repo)], env=env, capture_output=True, text=True)
            self.assertEqual(validate.returncode, 2, validate.stderr)
            self.assertFalse(json.loads(validate.stdout)['valid'])
            body = root / 'body'
            body.write_text('Reviewed scope: all files and callers. Findings: none. Detailed verification completed. VERDICT: PASS')
            report = root / 'report.md'
            writer = subprocess.run([sys.executable, script, 'write-report', '--body-file', str(body), '--project-root', str(repo), '--source-root', str(repo), '--review-output-path', str(report), '--runner-mode', 'adversarial-cli', '--specialists-completed', '0', '--consolidator-completed', 'true', '--fallback-reason', 'native unavailable', '--adversarial-model', 'codex', '--base-commit', scope['base_commit'], '--diff-path', scope['diff_path'], '--verdict', 'PASS', '--scope-file', str(scope_file)], env=env, capture_output=True, text=True)
            self.assertEqual(writer.returncode, 2, writer.stderr)
            self.assertEqual(json.loads(writer.stdout)['verdict'], 'INCOMPLETE')
            self.assertTrue(report.exists())
            fake_shark = fake_bin / 'shark'
            fake_shark.write_text('#!/bin/sh\nsleep 3\n')
            fake_shark.chmod(0o700)
            env.update({'SHARK_REVIEW_IO_FORCE': '1', 'SHARK_REVIEW_INVENTORY_BIN': str(fake_shark)})
            second_report = root / 'io-timeout-report.md'
            args = writer.args[:]
            args[args.index('--review-output-path') + 1] = str(second_report)
            failed_io = subprocess.run(args, env=env, capture_output=True, text=True)
            self.assertEqual(failed_io.returncode, 2, failed_io.stderr)
            self.assertEqual(json.loads(failed_io.stdout)['verdict'], 'INCOMPLETE')
            self.assertTrue(second_report.exists())

    def test_failed_report_can_describe_product_finding(self):
        body = ('CURRENT_REVIEW_STATUS: COMPLETE\n'
                'FINDING_CONTEXT: application external input validation is deficient.\n'
                'Scope: all candidate files reviewed. Findings: validation bug. VERDICT: FAIL\n'
                'FINDING_DETAIL: INCOMPLETE VALIDATION | F-1 | non-blocker | triage')
        self.assertTrue(adaptive_review.valid_review_report(body, 'FAIL'))
        self.assertFalse(adaptive_review.valid_review_report(body + '\nThe current review is incomplete.', 'FAIL'))

    def test_report_finding_requires_a_retained_decision(self):
        body = ('CURRENT_REVIEW_STATUS: COMPLETE\n'
                'Scope: all candidate files reviewed. Findings: an issue needs triage. VERDICT: PASS-WITH-TRIAGE\n'
                'FINDING_DETAIL: INCOMPLETE PRODUCT BEHAVIOR | F-1 | non-blocker | triage')
        self.assertTrue(adaptive_review.valid_review_report(body, 'PASS-WITH-TRIAGE'))
        with self.assertRaisesRegex(ValueError, 'retained decision'):
            adaptive_review._require_finding_decision(body, {'findings': []})
        with self.assertRaisesRegex(ValueError, 'retained decision'):
            adaptive_review._require_finding_decision(body, {'findings': [{'finding_id': 'F-2', 'severity': 'non-blocker', 'disposition': 'triage'}]})
        with self.assertRaisesRegex(ValueError, 'retained decision'):
            adaptive_review._require_finding_decision(body, {'findings': [{'finding_id': 'F-1', 'severity': 'non-blocker', 'disposition': 'refuted'}]})
        adaptive_review._require_finding_decision(body, {'findings': [{'finding_id': 'F-1', 'severity': 'non-blocker', 'disposition': 'triage'}]})
        with self.assertRaisesRegex(ValueError, 'retained decision'):
            adaptive_review._require_finding_decision(body, {'findings': [{'finding_id': 'F-1', 'severity': 'non-blocker', 'disposition': 'Triage'}]})
        multi = body + '\nHISTORICAL_REVIEW_STATUS: DID_NOT_FINISH\nFINDING_DETAIL: INCOMPLETE VALIDATION | F-2 | nit | report-only'
        decisions = {'findings': [{'finding_id': 'F-1', 'severity': 'non-blocker', 'disposition': 'triage'}, {'finding_id': 'F-2', 'severity': 'nit', 'disposition': 'report-only'}]}
        self.assertTrue(adaptive_review.valid_review_report(multi, 'PASS-WITH-TRIAGE'))
        adaptive_review._require_finding_decision(multi, decisions)
        with self.assertRaisesRegex(ValueError, 'unique'):
            adaptive_review._require_finding_decision(body + '\nFINDING_DETAIL: INCOMPLETE VALIDATION | F-1 | non-blocker | triage', decisions)

    def test_crlf_footer_requires_matching_decision_and_nonclean_verdict(self):
        scope = {'candidate_commit': 'commit', 'candidate_tree': 'tree', 'diff_sha256': 'diff', 'changed_files': ['app.go', 'other.go']}
        identity = {'commit': 'commit', 'tree': 'tree', 'diff_sha256': 'diff'}
        body = ('CURRENT_REVIEW_STATUS: COMPLETE\r\n'
                'Scope: all candidate files reviewed. Findings: input defect. VERDICT: PASS\r\n'
                'FINDING_DETAIL: INCOMPLETE VALIDATION | F-1 | non-blocker | triage\r\n')
        packet = {'report': body, 'decisions': {'review_contract_version': 2, 'candidate_identity': identity, 'reviewed_files': ['app.go', 'other.go'], 'findings': []}}
        with self.assertRaises(ValueError):
            adaptive_review._parse_cli_packet(json.dumps(packet), scope)
        packet['report'] = body.replace('VERDICT: PASS', 'VERDICT: PASS-WITH-TRIAGE')
        with self.assertRaises(ValueError):
            adaptive_review._parse_cli_packet(json.dumps(packet), scope)
        packet['decisions']['findings'] = [{'finding_id': 'F-1', 'file': 'app.go', 'line': 2,
            'severity': 'non-blocker', 'rule': 'INPUT', 'summary': 'validation',
            'diagnosis': 'missing check', 'evidence': 'empty input returned success', 'impact': 'caller accepts malformed external input', 'disposition': 'triage', 'reason': 'tracked'}]
        self.assertEqual(adaptive_review._parse_cli_packet(json.dumps(packet), scope)[0], packet['report'])
        packet['report'] += 'FINDING_DETAIL: INCOMPLETE PRODUCT BEHAVIOR | F-2 | nit | report-only\r\n'
        with self.assertRaises(ValueError):
            adaptive_review._parse_cli_packet(json.dumps(packet), scope)
        packet['decisions']['findings'].append({'finding_id': 'F-2', 'file': 'other.go', 'line': 3,
            'severity': 'nit', 'rule': 'STYLE', 'summary': 'other issue',
            'diagnosis': 'incorrect label', 'impact': 'no identified effect', 'disposition': 'triage', 'reason': 'tracked'})
        with self.assertRaises(ValueError):
            adaptive_review._parse_cli_packet(json.dumps(packet), scope)

    def test_capability_ladder(self):
        self.assertEqual(select_runner(Capabilities(True, True, True, True))['runner_mode'], 'canonical-six-angle')
        self.assertEqual(select_runner(Capabilities(False, True, True, True))['runner_mode'], 'dispatched-six-angle')
        self.assertEqual(select_runner(Capabilities(False, False, True, False), 'claude')['adversarial_model'], 'codex')
        self.assertEqual(select_runner(Capabilities(False, False, False, True), 'codex')['adversarial_model'], 'claude')
        self.assertEqual(select_runner(Capabilities(False, False, True, False), 'codex')['adversarial_model'], 'codex')
        self.assertEqual(select_runner(Capabilities(False, False, False, False))['runner_mode'], 'incomplete')

    def test_cli_candidates_retry_host_cli_after_preferred_alternate(self):
        self.assertEqual(
            cli_candidates(Capabilities(False, False, True, True), 'codex', 'claude'),
            ['claude', 'codex'],
        )

    def test_output_validation_rejects_partial(self):
        good = 'REVIEWED SCOPE: 2 files\nFINDINGS: none\nThe change is safe and complete.\nVERDICT: PASS'
        self.assertTrue(valid_adversarial_output(good))
        for bad in ('', 'VERDICT: PASS', 'authentication failed', 'REVIEWED SCOPE\nFINDINGS'):
            self.assertFalse(valid_adversarial_output(bad))

    def test_review_decisions_require_explicit_refutation(self):
        scope = {'candidate_commit': 'c', 'candidate_tree': 't', 'diff_sha256': 'd'}
        blocker = {'file': 'a.go', 'line': 3, 'summary': 'broken', 'severity': 'blocker', 'rule': 'BUG', 'diagnosis': 'wrong', 'impact': 'caller receives invalid input', 'evidence': 'the returned message is missing the required field'}
        decisions = {'review_contract_version': 2, 'candidate_identity': {'commit': 'c', 'tree': 't', 'diff_sha256': 'd'}, 'findings': []}
        with self.assertRaises(ValueError):
            validate_review_decisions(decisions, scope, [blocker], 'PASS')
        decisions['findings'] = [{**blocker, 'disposition': 'open', 'reason': 'not refuted'}]
        with self.assertRaises(ValueError):
            validate_review_decisions(decisions, scope, [blocker], 'PASS')
        decisions['findings'][0]['disposition'] = 'refuted'
        decisions['findings'][0]['reason'] = 'evidence shows the caller cannot reach this branch'
        validate_review_decisions(decisions, scope, [blocker], 'PASS')

    def test_failed_review_keeps_every_raw_finding(self):
        scope = {'candidate_commit': 'c', 'candidate_tree': 't', 'diff_sha256': 'd'}
        finding = {'file': 'a.go', 'line': 3, 'summary': 'broken', 'severity': 'blocker', 'rule': 'BUG', 'diagnosis': 'wrong', 'impact': 'caller receives invalid input', 'evidence': 'the returned message is missing the required field'}
        decisions = {'review_contract_version': 2, 'candidate_identity': {'commit': 'c', 'tree': 't', 'diff_sha256': 'd'}, 'findings': []}
        with self.assertRaisesRegex(ValueError, 'no explicit disposition'):
            validate_review_decisions(decisions, scope, [finding], 'FAIL')
        decisions['findings'] = [{**finding, 'disposition': 'open', 'reason': 'still reproducible'}]
        validate_review_decisions(decisions, scope, [finding], 'FAIL')

    def test_cli_decisions_reject_omitted_manifest_file(self):
        scope = {'candidate_commit': 'c', 'candidate_tree': 't', 'diff_sha256': 'd', 'changed_files': ['one.go', 'two.go']}
        decisions = {'review_contract_version': 2, 'candidate_identity': {'commit': 'c', 'tree': 't', 'diff_sha256': 'd'}, 'reviewed_files': ['one.go'], 'findings': []}
        with self.assertRaisesRegex(ValueError, 'incomplete reviewed_files coverage'):
            validate_review_decisions(decisions, scope, [], 'PASS', require_reviewed_files=True)
        decisions['reviewed_files'].append('two.go')
        validate_review_decisions(decisions, scope, [], 'PASS', require_reviewed_files=True)

    def test_supplemental_context_must_be_a_repository_relative_path(self):
        with tempfile.TemporaryDirectory() as tmp:
            _, scope, _ = scope_fixture(Path(tmp))
            packet = review_packet(scope)
            for path in ('/outside.go', '../outside.go', 'x/../../outside.go'):
                with self.subTest(path=path):
                    packet['decisions']['reviewed_files'] = [*scope['changed_files'], path]
                    with self.assertRaisesRegex(ValueError, 'repository-relative') as caught:
                        adaptive_review._parse_cli_packet(json.dumps(packet), scope)
                    self.assertIn(path, str(caught.exception))

    def test_report_retains_validated_bytes_after_source_replacement(self):
        with tempfile.TemporaryDirectory() as tmp:
            root = Path(tmp)
            repo, scope, scope_file = scope_fixture(root)
            identity = review_packet(scope)['decisions']['candidate_identity']
            angles = root / 'angles.json'
            angles.write_text(json.dumps({name: {'review_contract_version': 2, 'candidate_identity': identity, 'reviewed_files': scope['changed_files'], 'findings': []} for name in 'abcdef'}))
            decisions = root / 'decisions.json'
            decisions.write_text(json.dumps({'review_contract_version': 2, 'candidate_identity': identity, 'findings': []}))
            body = root / 'body'
            body.write_text(review_packet(scope)['report'])
            report = root / 'report'
            diff = Path(scope['diff_path'])
            expected = {str(path): path.read_bytes() for path in (angles, diff)}
            original_read = adaptive_review.read_review_file
            def replace_after_read(path, limit):
                data = original_read(path, limit)
                if str(path) in expected:
                    Path(path).write_bytes(b'replaced')
                return data
            args = argparse.Namespace(runner_mode='dispatched-six-angle', specialists_completed=6, consolidator_completed=True,
                adversarial_model=None, fallback_reason='native Workflow unavailable', base_commit=scope['base_commit'], diff_path=str(diff), verdict='PASS',
                requested_model=None, effective_model=None, scope_file=str(scope_file), project_root=str(repo), source_root=str(repo),
                shark_project_root=None, angle_results=str(angles), review_decisions=str(decisions), body_file=str(body),
                review_output_path=str(report), branch='fixture')
            with patch('adaptive_review.read_review_file', side_effect=replace_after_read), contextlib.redirect_stdout(io.StringIO()):
                self.assertEqual(adaptive_review.write_report(args), 0)
            self.assertEqual(Path(str(report) + '.angles.json').read_bytes(), expected[str(angles)])
            self.assertEqual(Path(str(report) + '.diff').read_bytes(), expected[str(diff)])

    def test_retained_artifacts_reject_output_above_shared_limit(self):
        with tempfile.TemporaryDirectory() as tmp, patch('adaptive_review.MAX_ARTIFACT_BYTES', 4):
            path = Path(tmp) / 'evidence'
            with self.assertRaisesRegex(ValueError, 'exceeds size limit'):
                adaptive_review._write_new_bytes(path, b'12345')
            self.assertFalse(path.exists())

    def test_cli_success_persists_metadata(self):
        with tempfile.TemporaryDirectory() as tmp:
            root = Path(tmp)
            repo, scope, scope_file = scope_fixture(root)
            prompt = root / 'prompt.txt'
            prompt.write_text('review')
            fake = root / 'fake-reviewer'
            fake_reviewer(fake, review_packet(scope))
            report = root / 'report.md'
            proc = subprocess.run([
                sys.executable, str(HERE / 'adaptive_review.py'), 'run-cli',
                '--prompt-file', str(prompt), '--project-root', str(repo), '--source-root', str(repo), '--diff-path', scope['diff_path'],
                '--scope-file', str(scope_file), '--base-commit', scope['base_commit'], '--review-output-path', str(report), '--host', 'claude',
                '--codex-command', str(fake), '--timeout', '2', '--no-workflow-available', '--no-agent-dispatch-available',
            ], capture_output=True, text=True, check=False)
            self.assertEqual(proc.returncode, 0, proc.stderr)
            metadata = json.loads(proc.stdout)
            self.assertEqual(metadata['runner_mode'], 'adversarial-cli')
            self.assertIn('Base commit:', report.read_text())
            self.assertIn(scope['base_commit'], report.read_text())
            self.assertIn('Adversarial model:', report.read_text())
            self.assertIn('`codex`', report.read_text())

    def test_cli_retry_retains_attempts_without_promoting_unbound_model(self):
        with tempfile.TemporaryDirectory() as tmp:
            root = Path(tmp)
            repo, scope, scope_file = scope_fixture(root)
            prompt = root / 'prompt.txt'
            prompt.write_text('review')
            invalid = root / 'invalid-reviewer'
            invalid.write_text("#!/bin/sh\nprintf '%s\\n' 'not a packet'\n")
            invalid.chmod(invalid.stat().st_mode | stat.S_IXUSR)
            valid = root / 'valid-reviewer'
            fake_reviewer(valid, review_packet(scope))
            report = root / 'report.md'
            result = subprocess.run([
                sys.executable, str(HERE / 'adaptive_review.py'), 'run-cli',
                '--prompt-file', str(prompt), '--project-root', str(repo), '--source-root', str(repo), '--diff-path', scope['diff_path'],
                '--scope-file', str(scope_file), '--base-commit', scope['base_commit'], '--review-output-path', str(report), '--host', 'codex',
                '--claude-command', str(invalid), '--codex-command', str(valid), '--effective-model', 'unbound-marker',
                '--no-workflow-available', '--no-agent-dispatch-available',
            ], capture_output=True, text=True)
            self.assertEqual(result.returncode, 0, result.stderr)
            metadata = json.loads(result.stdout)
            self.assertIsNone(metadata['effective_model'])
            self.assertEqual(len(metadata['attempts']), 2)
            self.assertEqual([item['cli'] for item in metadata['attempts']], ['claude', 'codex'])
            self.assertEqual([item['outcome'] for item in metadata['attempts']], ['invalid_packet', 'accepted'])
            for attempt in metadata['attempts']:
                self.assertIsNone(attempt['observed_provider'])
                self.assertIsNone(attempt['observed_model'])
                self.assertIsNone(attempt['usage'])
                self.assertIsNone(attempt['cost'])
            self.assertNotIn('unbound-marker', report.read_text())
            attempts_path = Path(str(report) + '.attempts.json')
            retained = json.loads(attempts_path.read_text())
            self.assertEqual(retained, metadata['attempts'])
            required_report = root / 'identity-required-report.md'
            command = result.args[:]
            command[command.index(str(report))] = str(required_report)
            command.append('--require-verified-identity')
            required = subprocess.run(command, capture_output=True, text=True)
            self.assertEqual(required.returncode, 2, required.stderr)
            required_metadata = json.loads(required.stdout)
            self.assertEqual(required_metadata['verdict'], 'INCOMPLETE')
            self.assertIsNone(required_metadata['effective_model'])

    def test_codex_attempt_receipt_joins_event_worker_to_its_rollout(self):
        with tempfile.TemporaryDirectory() as tmp:
            root = Path(tmp)
            home = root / 'codex-home'
            session = '01a1f016-33fa-7d53-8a1b-1d1c1ee52e05'
            turn = 'turn-123'
            prompt_packet = json.dumps({'report': 'packet'})
            events = root / 'events.jsonl'
            events.write_text('\n'.join([
                json.dumps({'type': 'thread.started', 'thread_id': session}),
                json.dumps({'type': 'turn.started'}),
                json.dumps({'type': 'item.completed', 'item': {'type': 'agent_message', 'text': prompt_packet}}),
                json.dumps({'type': 'turn.completed', 'turn_id': turn, 'usage': {'input_tokens': 11}, 'cost': 0.02}),
            ]) + '\n')
            rollout = home / 'sessions' / '2026' / f'rollout-2026-11-23T00-00-00-{session}.jsonl'
            rollout.parent.mkdir(parents=True)
            rollout.write_text('\n'.join([
                json.dumps({'type': 'session_meta', 'payload': {'id': session, 'model_provider': 'openai'}}),
                json.dumps({'type': 'turn_context', 'payload': {'turn_id': turn, 'model': 'gpt-6.2-astra', 'effort': 'high'}}),
                json.dumps({'type': 'event_msg', 'payload': {'type': 'task_complete', 'turn_id': turn}}),
            ]) + '\n')

            packet, receipt = adaptive_review._codex_attempt_receipt(events, home)

            self.assertEqual(packet, prompt_packet)
            self.assertEqual(receipt, {
                'worker_id': session,
                'attempt_provider': 'openai',
                'attempt_model': 'gpt-6.2-astra',
                'observed_provider': 'openai',
                'observed_model': 'gpt-6.2-astra',
                'usage': {'input_tokens': 11},
                'cost': 0.02,
                'disposition': 'observed',
                'turn_id': turn,
            })

    def test_codex_attempt_receipt_keeps_identity_unknown_for_wrong_or_missing_rollout(self):
        with tempfile.TemporaryDirectory() as tmp:
            root = Path(tmp)
            events = root / 'events.jsonl'
            session = '01a1f016-33fa-7d53-8a1b-1d1c1ee52e05'
            events.write_text('\n'.join([
                json.dumps({'type': 'thread.started', 'thread_id': session}),
                json.dumps({'type': 'turn.started'}),
            ]) + '\n')
            home = root / 'codex-home'
            home.mkdir()

            _, missing_rollout = adaptive_review._codex_attempt_receipt(events, home)
            self.assertEqual(missing_rollout['worker_id'], session)
            self.assertEqual(missing_rollout['disposition'], 'unverified')
            self.assertIsNone(missing_rollout['observed_provider'])
            self.assertIsNone(missing_rollout['observed_model'])

            rollout = home / 'sessions' / f'rollout-wrong-{session}.jsonl'
            rollout.parent.mkdir()
            rollout.write_text(json.dumps({'type': 'session_meta', 'payload': {'id': 'different', 'model_provider': 'openai'}}) + '\n')
            _, wrong_rollout = adaptive_review._codex_attempt_receipt(events, home)
            self.assertEqual(wrong_rollout['worker_id'], session)
            self.assertEqual(wrong_rollout['disposition'], 'unverified')
            self.assertIsNone(wrong_rollout['observed_provider'])
            self.assertIsNone(wrong_rollout['observed_model'])

    def test_codex_attempt_receipt_keeps_available_accounting_when_rollout_is_missing(self):
        with tempfile.TemporaryDirectory() as tmp:
            root = Path(tmp)
            events = root / 'events.jsonl'
            session = '01a1f016-33fa-7d53-8a1b-1d1c1ee52e05'
            packet = json.dumps({'report': 'candidate packet'})
            events.write_text('\n'.join([
                json.dumps({'type': 'thread.started', 'thread_id': session}),
                json.dumps({'type': 'turn.started'}),
                json.dumps({'type': 'item.completed', 'item': {'type': 'agent_message', 'text': packet}}),
                json.dumps({'type': 'error', 'usage': {'input_tokens': 5}, 'cost': 0.03}),
            ]) + '\n')

            packet_output, receipt = adaptive_review._codex_attempt_receipt(events, root / 'codex-home')

            self.assertEqual(packet_output, packet)
            self.assertEqual(receipt['worker_id'], session)
            self.assertEqual(receipt['disposition'], 'unverified')
            self.assertIsNone(receipt['observed_provider'])
            self.assertIsNone(receipt['observed_model'])
            self.assertEqual(receipt['usage'], {'input_tokens': 5})
            self.assertEqual(receipt['cost'], 0.03)

    def test_codex_failed_attempt_keeps_attempt_identity_separate_from_observed_turn(self):
        with tempfile.TemporaryDirectory() as tmp:
            root = Path(tmp)
            home = root / 'codex-home'
            session = '01a1f016-33fa-7d53-8a1b-1d1c1ee52e05'
            events = root / 'events.jsonl'
            events.write_text('\n'.join([
                json.dumps({'type': 'thread.started', 'thread_id': session}),
                json.dumps({'type': 'turn.started'}),
                json.dumps({'type': 'error', 'usage': {'input_tokens': 3}, 'cost': 0.01}),
            ]) + '\n')
            rollout = home / 'sessions' / f'rollout-test-{session}.jsonl'
            rollout.parent.mkdir(parents=True)
            rollout.write_text('\n'.join([
                json.dumps({'type': 'session_meta', 'payload': {'id': session, 'model_provider': 'openai'}}),
                json.dumps({'type': 'turn_context', 'payload': {'turn_id': 'turn-denied', 'model': 'gpt-6-luna'}}),
            ]) + '\n')

            packet, receipt = adaptive_review._codex_attempt_receipt(events, home)

            self.assertIsNone(packet)
            self.assertEqual(receipt['attempt_provider'], 'openai')
            self.assertEqual(receipt['attempt_model'], 'gpt-6-luna')
            self.assertIsNone(receipt['observed_provider'])
            self.assertIsNone(receipt['observed_model'])
            self.assertEqual(receipt['usage'], {'input_tokens': 3})
            self.assertEqual(receipt['cost'], 0.01)

    @unittest.skipIf(os.name == 'nt', 'uses executable fixture')
    def test_run_cli_persists_selected_codex_attempt_identity_and_receipt(self):
        with tempfile.TemporaryDirectory() as tmp:
            root = Path(tmp)
            repo, scope, scope_file = scope_fixture(root)
            prompt = root / 'prompt.txt'
            prompt.write_text('review')
            packet_file = root / 'packet.json'
            packet_file.write_text(json.dumps(review_packet(scope)))
            fake_bin = root / 'bin'
            fake_bin.mkdir()
            codex = fake_bin / 'codex'
            claude = fake_bin / 'claude'
            session = '01a1f016-33fa-7d53-8a1b-1d1c1ee52e05'
            turn = 'turn-123'
            codex.write_text("""#!/usr/bin/env python3
import json, os
from pathlib import Path
session = %r
turn = %r
home = Path(os.environ['CODEX_HOME']) / 'sessions' / '2026'
home.mkdir(parents=True, exist_ok=True)
(home / ('rollout-test-' + session + '.jsonl')).write_text('\\n'.join([
    json.dumps({'type':'session_meta','payload':{'id':session,'model_provider':'openai'}}),
    json.dumps({'type':'turn_context','payload':{'turn_id':turn,'model':'gpt-6.2-astra','effort':'high'}}),
    json.dumps({'type':'event_msg','payload':{'type':'task_complete','turn_id':turn}}),
]) + '\\n')
packet = Path(os.environ['DEEP_REVIEW_FAKE_PACKET']).read_text()
for event in [
    {'type':'thread.started','thread_id':session},
    {'type':'turn.started'},
    {'type':'item.completed','item':{'type':'agent_message','text':packet}},
    {'type':'turn.completed','turn_id':turn,'usage':{'input_tokens':11},'cost':0.02},
]: print(json.dumps(event))
""" % (session, turn))
            codex.chmod(codex.stat().st_mode | stat.S_IXUSR)
            claude.write_text("""#!/usr/bin/env python3
import json
print(json.dumps({'session_id':'claude-attempt-1','provider':'anthropic','model':'claude-sonnet-5',
                  'usage':{'input_tokens':7},'total_cost_usd':0.01,'result':'not a review packet'}))
""")
            claude.chmod(claude.stat().st_mode | stat.S_IXUSR)
            report = root / 'report.md'
            env = clean_review_env(root, PATH=str(fake_bin) + os.pathsep + os.environ['PATH'],
                                   CODEX_HOME=str(root / 'codex-home'), DEEP_REVIEW_FAKE_PACKET=str(packet_file))
            result = subprocess.run([
                sys.executable, str(HERE / 'adaptive_review.py'), 'run-cli',
                '--prompt-file', str(prompt), '--project-root', str(repo), '--source-root', str(repo),
                '--diff-path', scope['diff_path'], '--scope-file', str(scope_file),
                '--base-commit', scope['base_commit'], '--review-output-path', str(report), '--host', 'codex',
                '--no-workflow-available', '--no-agent-dispatch-available',
            ], env=env, capture_output=True, text=True)

            self.assertEqual(result.returncode, 0, result.stderr)
            metadata = json.loads(result.stdout)
            self.assertEqual(len(metadata['attempts']), 2)
            failed_attempt, attempt = metadata['attempts']
            self.assertEqual(failed_attempt['outcome'], 'invalid_packet')
            self.assertEqual(failed_attempt['worker_id'], 'claude-attempt-1')
            self.assertEqual(failed_attempt['observed_provider'], 'anthropic')
            self.assertEqual(failed_attempt['observed_model'], 'claude-sonnet-5')
            self.assertEqual(failed_attempt['usage'], {'input_tokens': 7})
            self.assertEqual(failed_attempt['cost'], 0.01)
            self.assertEqual(attempt['outcome'], 'accepted')
            self.assertEqual(attempt['worker_id'], session)
            self.assertEqual(attempt['observed_provider'], 'openai')
            self.assertEqual(attempt['observed_model'], 'gpt-6.2-astra')
            self.assertEqual(attempt['usage'], {'input_tokens': 11})
            self.assertEqual(attempt['cost'], 0.02)
            self.assertEqual(metadata['effective_provider'], 'openai')
            self.assertEqual(metadata['effective_model'], 'gpt-6.2-astra')
            retained = json.loads(Path(str(report) + '.attempts.json').read_text())
            self.assertEqual(retained, metadata['attempts'])

            invalid_packet_file = root / 'invalid-packet.json'
            invalid_packet_file.write_text('not a packet')
            exhausted_report = root / 'exhausted-report.md'
            exhausted_command = result.args[:]
            exhausted_command[exhausted_command.index(str(report))] = str(exhausted_report)
            exhausted = subprocess.run(
                exhausted_command,
                env={**env, 'DEEP_REVIEW_FAKE_PACKET': str(invalid_packet_file)},
                capture_output=True,
                text=True,
            )

            self.assertEqual(exhausted.returncode, 2, exhausted.stderr)
            exhausted_metadata = json.loads(exhausted.stdout)
            self.assertEqual(exhausted_metadata['verdict'], 'INCOMPLETE')
            self.assertIsNone(exhausted_metadata.get('effective_provider'))
            self.assertIsNone(exhausted_metadata.get('effective_model'))
            first, second = exhausted_metadata['attempts']
            self.assertEqual([first['outcome'], second['outcome']], ['invalid_packet', 'invalid_packet'], exhausted_metadata)
            self.assertNotEqual(first['worker_id'], second['worker_id'])
            self.assertEqual((first['observed_provider'], first['observed_model']),
                             ('anthropic', 'claude-sonnet-5'))
            self.assertEqual((second['observed_provider'], second['observed_model']),
                             ('openai', 'gpt-6.2-astra'))
            self.assertEqual((first['usage'], first['cost']), ({'input_tokens': 7}, 0.01))
            self.assertEqual((second['usage'], second['cost']), ({'input_tokens': 11}, 0.02))
            exhausted_attempts = json.loads(Path(str(exhausted_report) + '.attempts.json').read_text())
            self.assertEqual(exhausted_attempts, exhausted_metadata['attempts'])

    def test_cli_retry_exhaustion_retains_attempts_without_winning_identity(self):
        with tempfile.TemporaryDirectory() as tmp:
            root = Path(tmp)
            repo, scope, scope_file = scope_fixture(root)
            prompt = root / 'prompt.txt'
            prompt.write_text('review')
            invalid = root / 'invalid-reviewer'
            invalid.write_text("#!/bin/sh\nprintf '%s\\n' 'not a packet'\n")
            invalid.chmod(invalid.stat().st_mode | stat.S_IXUSR)
            report = root / 'exhausted.md'

            result = subprocess.run([
                sys.executable, str(HERE / 'adaptive_review.py'), 'run-cli',
                '--prompt-file', str(prompt), '--project-root', str(repo), '--source-root', str(repo),
                '--diff-path', scope['diff_path'], '--scope-file', str(scope_file),
                '--base-commit', scope['base_commit'], '--review-output-path', str(report), '--host', 'codex',
                '--claude-command', str(invalid), '--codex-command', str(invalid),
                '--effective-model', 'unbound-marker', '--no-workflow-available', '--no-agent-dispatch-available',
            ], capture_output=True, text=True)

            self.assertEqual(result.returncode, 2, result.stderr)
            metadata = json.loads(result.stdout)
            self.assertEqual(metadata['verdict'], 'INCOMPLETE')
            self.assertIsNone(metadata['effective_model'])
            self.assertIsNone(metadata.get('effective_provider'))
            self.assertEqual([attempt['outcome'] for attempt in metadata['attempts']],
                             ['invalid_packet', 'invalid_packet'])
            self.assertEqual([attempt['attempt_ref'] for attempt in metadata['attempts']],
                             ['deep-review-cli:1', 'deep-review-cli:2'])
            for attempt in metadata['attempts']:
                self.assertIsNone(attempt['observed_provider'])
                self.assertIsNone(attempt['observed_model'])
                self.assertIsNone(attempt['usage'])
                self.assertIsNone(attempt['cost'])
            self.assertNotIn('unbound-marker', report.read_text())
            retained = json.loads(Path(str(report) + '.attempts.json').read_text())
            self.assertEqual(retained, metadata['attempts'])

    @unittest.skipIf(os.name == 'nt', 'uses executable fixture')
    def test_codex_missing_worker_id_keeps_attempt_reference_absent(self):
        with tempfile.TemporaryDirectory() as tmp:
            root = Path(tmp)
            repo, scope, scope_file = scope_fixture(root)
            prompt = root / 'prompt.txt'
            prompt.write_text('review')
            fake_bin = root / 'bin'
            fake_bin.mkdir()
            codex = fake_bin / 'codex'
            codex.write_text("#!/bin/sh\nprintf '%s\\n' '{\"type\":\"item.completed\",\"item\":{\"type\":\"agent_message\",\"text\":\"{}\"}}'\n")
            codex.chmod(codex.stat().st_mode | stat.S_IXUSR)
            claude = fake_bin / 'claude'
            claude.write_text('#!/bin/sh\nexit 1\n')
            claude.chmod(claude.stat().st_mode | stat.S_IXUSR)
            report = root / 'report.md'
            result = subprocess.run([
                sys.executable, str(HERE / 'adaptive_review.py'), 'run-cli',
                '--prompt-file', str(prompt), '--project-root', str(repo), '--source-root', str(repo),
                '--diff-path', scope['diff_path'], '--scope-file', str(scope_file),
                '--base-commit', scope['base_commit'], '--review-output-path', str(report), '--host', 'claude',
                '--claude-command', str(claude),
                '--no-workflow-available', '--no-agent-dispatch-available',
            ], env=clean_review_env(root, PATH=str(fake_bin) + os.pathsep + os.environ['PATH']),
               capture_output=True, text=True)

            self.assertEqual(result.returncode, 2)
            metadata = json.loads(result.stdout)
            self.assertEqual(metadata['verdict'], 'INCOMPLETE')
            self.assertGreaterEqual(len(metadata['attempts']), 1)
            attempt = metadata['attempts'][0]
            self.assertEqual(attempt['outcome'], 'unverified_identity')
            self.assertIsNone(attempt['worker_id'])
            self.assertNotIn('evidence_ref', attempt)
            self.assertNotIn('codex-rollout:None', report.read_text())

    def test_write_report_does_not_promote_unbound_effective_model(self):
        with tempfile.TemporaryDirectory() as tmp:
            root = Path(tmp)
            repo, scope, scope_file = scope_fixture(root)
            body = root / 'body.md'
            body.write_text(review_packet(scope)['report'])
            decisions = root / 'decisions.json'
            decisions.write_text(json.dumps(review_packet(scope)['decisions']))
            report = root / 'report.md'
            result = subprocess.run([
                sys.executable, str(HERE / 'adaptive_review.py'), 'write-report',
                '--body-file', str(body), '--project-root', str(repo), '--source-root', str(repo), '--diff-path', scope['diff_path'],
                '--scope-file', str(scope_file), '--base-commit', scope['base_commit'], '--review-output-path', str(report),
                '--runner-mode', 'adversarial-cli', '--specialists-completed', '0', '--consolidator-completed', 'true',
                '--adversarial-model', 'codex', '--fallback-reason', 'fixture fallback', '--verdict', 'PASS',
                '--effective-model', 'unbound-marker', '--review-decisions', str(decisions),
            ], capture_output=True, text=True)
            self.assertEqual(result.returncode, 2, result.stderr)
            metadata = json.loads(result.stdout)
            self.assertIsNone(metadata['effective_model'])
            self.assertEqual(metadata['verdict'], 'INCOMPLETE')
            self.assertNotIn('unbound-marker', report.read_text())
            self.assertIn('**Verified effective route:** `unknown/unknown`', report.read_text())

            attempts_file = root / 'attempts.json'
            attempts_file.write_text(json.dumps([{
                'attempt': 1, 'attempt_ref': 'deep-review-cli:1', 'cli': 'codex', 'outcome': 'accepted',
                'worker_id': '01a1f016-33fa-7d53-8a1b-1d1c1ee52e05', 'observed_provider': 'openai',
                'observed_model': 'gpt-6.2-astra', 'usage': {'input_tokens': 11}, 'cost': 0.02,
                'evidence_ref': 'codex-rollout:01a1f016-33fa-7d53-8a1b-1d1c1ee52e05',
            }]))
            accepted_report = root / 'accepted-report.md'
            command = result.args[:]
            command[command.index(str(report))] = str(accepted_report)
            command.extend(['--attempts-file', str(attempts_file)])
            legacy = subprocess.run(command, capture_output=True, text=True)
            self.assertEqual(legacy.returncode, 2, legacy.stdout)
            rejected = json.loads(legacy.stdout)
            self.assertEqual(rejected['verdict'], 'INCOMPLETE')
            self.assertIsNone(rejected['effective_model'])
            self.assertNotIn('attempts', rejected)
            self.assertNotIn('0.02', accepted_report.read_text())

    def test_cli_writer_requires_model_and_fallback_reason(self):
        for model, reason in [('', 'unavailable'), ('unknown', 'unavailable'), ('codex', ''), ('codex', 'none'), ('codex', '`unknown`'), ('codex', '` none `')]:
            args = argparse.Namespace(runner_mode='adversarial-cli', specialists_completed=0,
                                      consolidator_completed=True, adversarial_model=model, fallback_reason=reason, verdict='PASS')
            metadata = {'runner_mode': args.runner_mode, 'verdict': 'PASS', 'fallback_reason': reason}
            self.assertTrue(adaptive_review._writer_runner_state(args, metadata, None, False))
            self.assertEqual(metadata['verdict'], 'INCOMPLETE')
        args = argparse.Namespace(runner_mode='dispatched-six-angle', specialists_completed=6,
                                  consolidator_completed=True, adversarial_model=None, fallback_reason=None, verdict='PASS')
        metadata = {'runner_mode': args.runner_mode, 'verdict': 'PASS', 'fallback_reason': None}
        self.assertTrue(adaptive_review._writer_runner_state(args, metadata, None, False))
        self.assertEqual(metadata['verdict'], 'INCOMPLETE')

    def test_writer_rejects_unsupported_verdict(self):
        for verdict in ('BANANA', 'INCOMPLETE', ''):
            args = argparse.Namespace(runner_mode='adversarial-cli', specialists_completed=0,
                                      consolidator_completed=True, adversarial_model='codex',
                                      fallback_reason='native review unavailable', verdict=verdict)
            metadata = {'runner_mode': args.runner_mode, 'verdict': verdict, 'fallback_reason': args.fallback_reason}
            self.assertTrue(adaptive_review._writer_runner_state(args, metadata, None, False))
            self.assertEqual(metadata['verdict'], 'INCOMPLETE')
            self.assertEqual(metadata['runner_mode'], 'incomplete')

    def test_final_scope_must_remain_readable_and_identical(self):
        with tempfile.TemporaryDirectory() as tmp:
            root = Path(tmp)
            repo, scope, scope_file = scope_fixture(root)
            prompt = root / 'prompt.txt'
            prompt.write_text('review')
            reviewer = root / 'reviewer'
            changed = {**scope, 'repair_plan_sha256': 'a' * 64}
            for name, final_bytes, diagnostic in (
                ('unreadable', None, 'scope validation failed'),
                ('changed', json.dumps(changed), 'captured scope changed'),
                ('identical', json.dumps(scope), None),
            ):
                with self.subTest(name=name):
                    scope_file.write_text(json.dumps(scope))
                    reviewer.write_text(
                        '#!/usr/bin/env python3\nimport json\nfrom pathlib import Path\n'
                        f'path = Path({str(scope_file)!r})\n'
                        + ('path.unlink()\n' if final_bytes is None else f'path.write_text({final_bytes!r})\n')
                        + f'print(json.dumps({review_packet(scope)!r}))\n'
                    )
                    reviewer.chmod(0o700)
                    report = root / name
                    result = subprocess.run([
                        sys.executable, str(HERE / 'adaptive_review.py'), 'run-cli',
                        '--prompt-file', str(prompt), '--project-root', str(repo), '--source-root', str(repo),
                        '--diff-path', scope['diff_path'], '--scope-file', str(scope_file),
                        '--base-commit', scope['base_commit'], '--review-output-path', str(report),
                        '--host', 'claude', '--codex-command', str(reviewer), '--no-workflow-available',
                        '--no-agent-dispatch-available',
                    ], capture_output=True, text=True)
                    metadata = json.loads(result.stdout)
                    self.assertEqual(result.returncode, 2 if diagnostic else 0)
                    self.assertEqual(metadata['verdict'], 'INCOMPLETE' if diagnostic else 'PASS')
                    self.assertEqual(metadata['specialists_completed'], 0)
                    self.assertEqual(metadata['consolidator_completed'], diagnostic is None)
                    saved = report.read_text()
                    self.assertIn(f'`specialists_completed=0` `consolidator_completed={diagnostic is None}`', saved)
                    self.assertIn(f"**Verdict:** {metadata['verdict']}", saved)
                    if diagnostic:
                        self.assertIn(diagnostic, metadata['fallback_reason'])
                        self.assertIn(diagnostic, saved)

    @unittest.skipIf(os.name == 'nt', 'uses shell executable fixture')
    def test_cli_inspection_must_cover_the_frozen_manifest(self):
        with tempfile.TemporaryDirectory() as tmp:
            root = Path(tmp)
            repo, _, scope_file = scope_fixture(root)
            (repo / 'second').write_text('second changed file')
            subprocess.run(['git', 'add', 'second'], cwd=repo, check=True)
            subprocess.run(['git', 'commit', '-qm', 'add second file'], cwd=repo, check=True)
            capture = subprocess.check_output(['bash', str(HERE / 'get_diff.sh')], cwd=repo, env=clean_review_env(root))
            scope_file.write_bytes(capture)
            scope = json.loads(capture)
            self.assertEqual(set(scope['changed_files']), {'source', 'second'})
            prompt = root / 'prompt'
            prompt.write_text('Inspect every changed file: source and second.')
            for inspected, expected in [(['source', 'second'], 'PASS'), (['source'], 'INCOMPLETE')]:
                with self.subTest(inspected=inspected):
                    reviewer = root / 'reviewer'
                    reviewer.write_text(
                        '#!/usr/bin/env python3\nfrom pathlib import Path\nimport json, sys\n'
                        'assert "decisions.reviewed_files must list every frozen changed file" in sys.argv[-1]\n'
                        f'paths = {inspected!r}\npacket = {review_packet(scope)!r}\n'
                        'for path in paths: Path(path).read_text()\n'
                        'packet["decisions"]["reviewed_files"] = paths\n'
                        'packet["report"] = ("Scope inspected: " + ", ".join(paths) + '
                        '"\\nChecks: read each listed file and checked its contents.'
                        '\\nFindings: 0 defects found.\\nVerdict: PASS")\n'
                        'print(json.dumps(packet))\n'
                    )
                    reviewer.chmod(0o700)
                    report = root / f'report-{len(inspected)}.md'
                    result = subprocess.run([
                        sys.executable, str(HERE / 'adaptive_review.py'), 'run-cli',
                        '--prompt-file', str(prompt), '--project-root', str(repo), '--source-root', str(repo),
                        '--diff-path', scope['diff_path'], '--scope-file', str(scope_file),
                        '--base-commit', scope['base_commit'], '--review-output-path', str(report),
                        '--host', 'claude', '--codex-command', str(reviewer), '--claude-command', str(reviewer),
                        '--no-workflow-available', '--no-agent-dispatch-available',
                    ], env=clean_review_env(root), capture_output=True, text=True)
                    metadata = json.loads(result.stdout)
                    self.assertEqual(metadata['verdict'], expected, report.read_text())
                    self.assertEqual(result.returncode, 0 if expected == 'PASS' else 2)

    @unittest.skipIf(os.name == 'nt', 'uses shell executable fixture')
    def test_run_cli_verdict_matrix_requires_every_frozen_file_and_retains_valid_decisions(self):
        with tempfile.TemporaryDirectory() as tmp:
            root = Path(tmp)
            repo, _, scope_file = scope_fixture(root)
            (repo / 'second').write_text('second changed file')
            subprocess.run(['git', 'add', 'second'], cwd=repo, check=True)
            subprocess.run(['git', 'commit', '-qm', 'add second file'], cwd=repo, check=True)
            scope_bytes = subprocess.check_output(['bash', str(HERE / 'get_diff.sh')], cwd=repo, env=clean_review_env(root))
            scope_file.write_bytes(scope_bytes)
            scope = json.loads(scope_bytes)
            self.assertEqual(set(scope['changed_files']), {'source', 'second'})
            prompt = root / 'prompt'
            prompt.write_text('Inspect the frozen manifest and relevant callers.')
            for verdict in ('PASS', 'PASS-WITH-TRIAGE', 'FAIL'):
                for omitted in (False, True):
                    with self.subTest(verdict=verdict, omitted=omitted):
                        packet = verdict_packet(scope, verdict)
                        if omitted:
                            packet['decisions']['reviewed_files'] = [scope['changed_files'][0]]
                        reviewer = root / 'reviewer'
                        reviewer.write_text(
                            '#!/usr/bin/env python3\nfrom pathlib import Path\nimport json, sys\n'
                            'assert "decisions.reviewed_files must list every frozen changed file" in sys.argv[-1]\n'
                            f'packet = json.loads({json.dumps(json.dumps(packet))})\n'
                            'for path in packet["decisions"]["reviewed_files"]: Path(path).read_text()\n'
                            'print(json.dumps(packet))\n'
                        )
                        reviewer.chmod(0o700)
                        report = root / f'run-cli-{verdict}-{omitted}.md'
                        result = subprocess.run([
                            sys.executable, str(HERE / 'adaptive_review.py'), 'run-cli',
                            '--prompt-file', str(prompt), '--project-root', str(repo), '--source-root', str(repo),
                            '--diff-path', scope['diff_path'], '--scope-file', str(scope_file),
                            '--base-commit', scope['base_commit'], '--review-output-path', str(report),
                            '--host', 'claude', '--codex-command', str(reviewer), '--claude-command', str(reviewer),
                            '--no-workflow-available', '--no-agent-dispatch-available',
                        ], env=clean_review_env(root), capture_output=True, text=True)
                        metadata = json.loads(result.stdout)
                        expected = 'INCOMPLETE' if omitted else verdict
                        self.assertEqual(metadata['verdict'], expected, result.stdout + result.stderr)
                        self.assertEqual(metadata['runner_mode'], 'incomplete' if omitted else 'adversarial-cli')
                        self.assertEqual(result.returncode, 2 if omitted else 0)
                        saved_report = report.read_text()
                        self.assertIn(f'**Verdict:** {expected}', saved_report)
                        self.assertIn(f'`runner_mode={metadata["runner_mode"]}`', saved_report)
                        if omitted:
                            current_body = saved_report.split("---", 1)[1]
                            self.assertIn('CURRENT_REVIEW_STATUS: INCOMPLETE', current_body)
                            self.assertIn('VERDICT: INCOMPLETE', current_body)
                            self.assertNotRegex(current_body, r'CURRENT_REVIEW_STATUS:\s*COMPLETE')
                            self.assertNotRegex(current_body, r'VERDICT\s*:?\s*PASS(?:-WITH-TRIAGE)?\b')
                        if not omitted:
                            decisions_path = Path(metadata['retained_decisions'])
                            decisions_bytes = decisions_path.read_bytes()
                            decisions_digest = hashlib.sha256(decisions_bytes).hexdigest()
                            self.assertEqual(json.loads(decisions_bytes), packet['decisions'])
                            self.assertEqual(metadata['decisions_sha256'], decisions_digest)
                            self.assertRegex(saved_report, rf'Review decisions SHA-256:\*\* `{decisions_digest}`')

    @unittest.skipIf(os.name == 'nt', 'uses shell executable fixture')
    def test_public_writer_rejects_angle_finding_from_unreviewed_path(self):
        with tempfile.TemporaryDirectory() as tmp:
            root = Path(tmp)
            repo, _, scope_file = scope_fixture(root)
            (repo / 'second').write_text('second changed file')
            subprocess.run(['git', 'add', 'second'], cwd=repo, check=True)
            subprocess.run(['git', 'commit', '-qm', 'add second file'], cwd=repo, check=True)
            scope_bytes = subprocess.check_output(['bash', str(HERE / 'get_diff.sh')], cwd=repo, env=clean_review_env(root))
            scope_file.write_bytes(scope_bytes)
            scope = json.loads(scope_bytes)
            identity = {'commit': scope['candidate_commit'], 'tree': scope['candidate_tree'],
                        'diff_sha256': scope['diff_sha256']}
            raw_finding = {'file': 'second', 'line': 1, 'severity': 'non-blocker', 'rule': 'INPUT',
                           'summary': 'label', 'diagnosis': 'unclear label', 'impact': 'caller sees a misleading label',
                           'evidence': 'the label differs from the documented name'}
            angles = {name: {'review_contract_version': 2, 'candidate_identity': identity, 'reviewed_files': ['source', 'second'], 'findings': []}
                      for name in 'abcdef'}
            angles['a']['findings'] = [raw_finding]
            decisions = {'review_contract_version': 2, 'candidate_identity': identity, 'findings': [{**raw_finding, 'finding_id': 'F-1', 'origin': 'a',
                         'disposition': 'triage', 'reason': 'tracked for host triage'}]}
            body = root / 'body'
            body.write_text('CURRENT_REVIEW_STATUS: COMPLETE\nScope: all changed files were inspected. Findings: one substantive non-blocker. '
                            'The review checked candidate evidence and coverage. VERDICT: PASS-WITH-TRIAGE\n'
                            'FINDING_DETAIL: INCOMPLETE PRODUCT BEHAVIOR | F-1 | non-blocker | triage')
            angle_file, decision_file = root / 'angles.json', root / 'decisions.json'
            angle_file.write_text(json.dumps(angles))
            decision_file.write_text(json.dumps(decisions))
            for omitted, expected in [(False, 'PASS-WITH-TRIAGE'), (True, 'INCOMPLETE')]:
                with self.subTest(omitted=omitted):
                    current = json.loads(angle_file.read_text())
                    if omitted:
                        current['a']['reviewed_files'] = ['source']
                    angle_file.write_text(json.dumps(current))
                    report = root / f'writer-{omitted}.md'
                    result = subprocess.run([
                        sys.executable, str(HERE / 'adaptive_review.py'), 'write-report',
                        '--body-file', str(body), '--project-root', str(repo), '--source-root', str(repo),
                        '--review-output-path', str(report), '--runner-mode', 'dispatched-six-angle',
                        '--specialists-completed', '6', '--consolidator-completed', 'true',
                        '--fallback-reason', 'agent dispatch used for fixture',
                        '--base-commit', scope['base_commit'], '--diff-path', scope['diff_path'],
                        '--verdict', 'PASS-WITH-TRIAGE', '--scope-file', str(scope_file),
                        '--angle-results', str(angle_file), '--review-decisions', str(decision_file),
                    ], env=clean_review_env(root), capture_output=True, text=True)
                    self.assertEqual(json.loads(result.stdout)['verdict'], expected, result.stdout + result.stderr)
                    self.assertEqual(result.returncode, 0 if not omitted else 2)
                    metadata = json.loads(result.stdout)
                    self.assertEqual(metadata['specialists_completed'], 5 if omitted else 6)
                    self.assertEqual(metadata['consolidator_completed'], not omitted)
                    self.assertIn(f"`specialists_completed={metadata['specialists_completed']}`", report.read_text())
                    self.assertIn(f"`consolidator_completed={not omitted}`", report.read_text())
                    if omitted:
                        self.assertIn('angle a', metadata['fallback_reason'])
                        self.assertIn('second', metadata['fallback_reason'])
                        self.assertIn(metadata['fallback_reason'], report.read_text())
                    if omitted:
                        saved_report = report.read_text().split("---", 1)[1]
                        self.assertIn('CURRENT_REVIEW_STATUS: INCOMPLETE', saved_report)
                        self.assertIn('VERDICT: INCOMPLETE', saved_report)
                        self.assertNotRegex(saved_report, r'CURRENT_REVIEW_STATUS:\s*COMPLETE')
                        self.assertNotRegex(saved_report, r'VERDICT\s*:?\s*PASS(?:-WITH-TRIAGE)?\b')

    @unittest.skipIf(os.name == 'nt', 'uses shell executable fixture')
    def test_public_cli_writer_requires_complete_reviewed_file_manifest(self):
        with tempfile.TemporaryDirectory() as tmp:
            root = Path(tmp)
            repo, _, scope_file = scope_fixture(root)
            (repo / 'second').write_text('second changed file')
            subprocess.run(['git', 'add', 'second'], cwd=repo, check=True)
            subprocess.run(['git', 'commit', '-qm', 'add second file'], cwd=repo, check=True)
            scope_bytes = subprocess.check_output(['bash', str(HERE / 'get_diff.sh')], cwd=repo, env=clean_review_env(root))
            scope_file.write_bytes(scope_bytes)
            scope = json.loads(scope_bytes)
            decisions_path = root / 'decisions.json'
            for verdict in ('PASS', 'PASS-WITH-TRIAGE', 'FAIL'):
                packet = verdict_packet(scope, verdict)
                for omitted in (False, True):
                    with self.subTest(verdict=verdict, omitted=omitted):
                        decisions = json.loads(json.dumps(packet['decisions']))
                        if omitted:
                            decisions['reviewed_files'] = [scope['changed_files'][0]]
                        decisions_path.write_text(json.dumps(decisions))
                        body = root / f'body-{verdict}-{omitted}.md'
                        body.write_text(packet['report'])
                        packet_bytes = json.dumps({"report": packet["report"], "decisions": decisions}, separators=(",", ":"), sort_keys=True).encode("utf-8")
                        attempts_path = root / f'attempts-{verdict}-{omitted}.json'
                        attempts_bytes = (json.dumps([{
                            "attempt": 1, "attempt_ref": "deep-review-cli:1", "cli": "codex", "outcome": "accepted",
                            "worker_id": "recording-worker", "observed_provider": "openai", "observed_model": "observed-test",
                            "evidence_ref": "codex-rollout:recording-worker", "requested_model": None,
                            "fallback_reason": "native review unavailable",
                            "packet_sha256": hashlib.sha256(packet_bytes).hexdigest(),
                        }]) + "\n").encode("utf-8")
                        attempts_path.write_bytes(attempts_bytes)
                        report = root / f'cli-writer-{verdict}-{omitted}.md'
                        expected = 'INCOMPLETE' if omitted else verdict
                        result = subprocess.run([
                            sys.executable, str(HERE / 'adaptive_review.py'), 'write-report',
                            '--body-file', str(body), '--project-root', str(repo), '--source-root', str(repo),
                            '--review-output-path', str(report), '--runner-mode', 'adversarial-cli',
                            '--specialists-completed', '0', '--consolidator-completed', 'true',
                            '--adversarial-model', 'codex', '--fallback-reason', 'native review unavailable',
                            '--base-commit', scope['base_commit'], '--diff-path', scope['diff_path'],
                            '--verdict', verdict, '--scope-file', str(scope_file), '--review-decisions', str(decisions_path),
                            '--attempts-file', str(attempts_path), '--expected-attempts-sha256', hashlib.sha256(attempts_bytes).hexdigest(),
                        ], env=clean_review_env(root), capture_output=True, text=True)
                        metadata = json.loads(result.stdout)
                        self.assertEqual(metadata['verdict'], expected, result.stdout + result.stderr)
                        self.assertEqual(metadata['runner_mode'], 'incomplete' if omitted else 'adversarial-cli')
                        self.assertEqual(result.returncode, 2 if omitted else 0)
                        self.assertEqual(metadata['specialists_completed'], 0)
                        self.assertEqual(metadata['consolidator_completed'], not omitted)
                        self.assertIn(f'`consolidator_completed={not omitted}`', report.read_text())
                        if omitted:
                            self.assertIn(scope['changed_files'][1], metadata['fallback_reason'])
                            self.assertIn(metadata['fallback_reason'], report.read_text())
                        self.assertTrue(report.exists())
                        saved_report = report.read_text()
                        self.assertIn(f'**Verdict:** {expected}', saved_report)
                        self.assertIn(f'`runner_mode={metadata["runner_mode"]}`', saved_report)
                        if omitted:
                            current_body = saved_report.split("---", 1)[1]
                            self.assertIn('CURRENT_REVIEW_STATUS: INCOMPLETE', current_body)
                            self.assertIn('VERDICT: INCOMPLETE', current_body)
                            self.assertNotRegex(current_body, r'CURRENT_REVIEW_STATUS:\s*COMPLETE')
                            self.assertNotRegex(current_body, r'VERDICT\s*:?\s*PASS(?:-WITH-TRIAGE)?\b')
                        decisions_bytes = Path(metadata['retained_decisions']).read_bytes()
                        decisions_digest = hashlib.sha256(decisions_bytes).hexdigest()
                        self.assertEqual(json.loads(decisions_bytes), decisions)
                        self.assertEqual(metadata['decisions_sha256'], decisions_digest)
                        self.assertRegex(saved_report, rf'Review decisions SHA-256:\*\* `{decisions_digest}`')

    @unittest.skipIf(os.name == 'nt', 'uses shell executable fixture')
    def test_public_writers_reject_pass_with_triage_without_retained_findings(self):
        with tempfile.TemporaryDirectory() as tmp:
            root = Path(tmp)
            repo, scope, scope_file = scope_fixture(root)
            prompt = root / 'prompt'
            prompt.write_text('Inspect the frozen candidate and return a complete review.')
            packet = review_packet(scope)
            packet['report'] = ('CURRENT_REVIEW_STATUS: COMPLETE\n'
                                'Scope: every changed file and relevant caller was inspected. '
                                'Findings: none. The candidate satisfies the stated contract. '
                                'VERDICT: PASS-WITH-TRIAGE')
            packet['decisions']['findings'] = []
            reviewer = root / 'reviewer'
            fake_reviewer(reviewer, packet)
            run_cli_report = root / 'run-cli.md'
            run_cli = subprocess.run([
                sys.executable, str(HERE / 'adaptive_review.py'), 'run-cli',
                '--prompt-file', str(prompt), '--project-root', str(repo), '--source-root', str(repo),
                '--diff-path', scope['diff_path'], '--scope-file', str(scope_file),
                '--base-commit', scope['base_commit'], '--review-output-path', str(run_cli_report),
                '--host', 'claude', '--codex-command', str(reviewer), '--claude-command', str(reviewer),
                '--no-workflow-available', '--no-agent-dispatch-available',
            ], capture_output=True, text=True)
            run_cli_metadata = json.loads(run_cli.stdout)
            self.assertEqual(run_cli_metadata['verdict'], 'INCOMPLETE', run_cli.stdout + run_cli.stderr)
            self.assertEqual(run_cli.returncode, 2)
            self.assertNotIn('VERDICT: PASS-WITH-TRIAGE', run_cli_report.read_text())

            decisions = root / 'decisions.json'
            decisions.write_text(json.dumps(packet['decisions']))
            body = root / 'body.md'
            body.write_text(packet['report'])
            direct_report = root / 'write-report.md'
            direct = subprocess.run([
                sys.executable, str(HERE / 'adaptive_review.py'), 'write-report',
                '--body-file', str(body), '--project-root', str(repo), '--source-root', str(repo),
                '--review-output-path', str(direct_report), '--runner-mode', 'adversarial-cli',
                '--specialists-completed', '0', '--consolidator-completed', 'true',
                '--adversarial-model', 'codex', '--fallback-reason', 'fixture fallback',
                '--base-commit', scope['base_commit'], '--diff-path', scope['diff_path'],
                '--verdict', 'PASS-WITH-TRIAGE', '--scope-file', str(scope_file),
                '--review-decisions', str(decisions),
            ], capture_output=True, text=True)
            direct_metadata = json.loads(direct.stdout)
            self.assertEqual(direct_metadata['verdict'], 'INCOMPLETE', direct.stdout + direct.stderr)
            self.assertEqual(direct.returncode, 2)
            saved = direct_report.read_text()
            self.assertIn('**Verdict:** INCOMPLETE', saved)
            self.assertIn('VERDICT: INCOMPLETE', saved)
            self.assertNotIn('VERDICT: PASS-WITH-TRIAGE', saved)

    def test_cli_pass_with_open_blocker_is_incomplete(self):
        with tempfile.TemporaryDirectory() as tmp:
            root = Path(tmp)
            repo, scope, scope_file = scope_fixture(root)
            prompt = root / 'prompt.txt'
            prompt.write_text('review')
            packet = review_packet(scope)
            packet['report'] = 'REVIEWED SCOPE: all files. FINDINGS: blockers remain despite a thorough check of all callers. VERDICT: PASS'
            packet['decisions']['findings'] = [{'file': 'source', 'line': 1, 'severity': 'blocker', 'rule': 'BUG', 'summary': 'broken', 'diagnosis': 'wrong', 'impact': 'user data is lost', 'evidence': 'after write, the original record is missing', 'disposition': 'open', 'reason': 'not refuted'}]
            fake = root / 'reviewer'
            fake_reviewer(fake, packet)
            result = subprocess.run([
                sys.executable, str(HERE / 'adaptive_review.py'), 'run-cli',
                '--prompt-file', str(prompt), '--project-root', str(repo), '--source-root', str(repo), '--diff-path', scope['diff_path'],
                '--scope-file', str(scope_file), '--base-commit', scope['base_commit'],
                '--review-output-path', str(root / 'report.md'), '--host', 'claude',
                '--codex-command', str(fake), '--claude-command', str(fake),
                '--no-workflow-available', '--no-agent-dispatch-available',
            ], capture_output=True, text=True)
            self.assertEqual(result.returncode, 2)
            self.assertEqual(json.loads(result.stdout)['verdict'], 'INCOMPLETE')

    def test_cli_rejects_missing_scope_and_wrong_execution_root(self):
        with tempfile.TemporaryDirectory() as tmp:
            root = Path(tmp)
            repo, scope, scope_file = scope_fixture(root)
            prompt = root / 'prompt.txt'
            prompt.write_text('review')
            called = root / 'reviewer-called'
            fake = root / 'reviewer'
            fake.write_text(f'#!/bin/sh\ntouch "{called}"\n')
            fake.chmod(fake.stat().st_mode | stat.S_IXUSR)
            common = [sys.executable, str(HERE / 'adaptive_review.py'), 'run-cli',
                      '--prompt-file', str(prompt), '--source-root', str(repo), '--diff-path', scope['diff_path'],
                      '--base-commit', scope['base_commit'], '--review-output-path', str(root / 'report.md'),
                      '--host', 'claude', '--codex-command', str(fake),
                      '--no-workflow-available', '--no-agent-dispatch-available']
            for index, extra in enumerate((['--project-root', str(repo)],
                                           ['--project-root', str(root), '--scope-file', str(scope_file)])):
                invocation = common.copy()
                invocation[invocation.index('--review-output-path') + 1] = str(root / f'report-{index}.md')
                result = subprocess.run(invocation + extra, capture_output=True, text=True)
                self.assertEqual(result.returncode, 2, result.stderr)
                self.assertEqual(json.loads(result.stdout)['verdict'], 'INCOMPLETE')
                self.assertFalse(called.exists())

    def test_cli_failures_are_incomplete(self):
        cases = {
            "empty": "#!/bin/sh\nexit 0\n",
            "malformed": "#!/bin/sh\nprintf '%s\\n' 'VERDICT: PASS'\n",
            "auth": "#!/bin/sh\nprintf '%s\\n' 'authentication failed' >&2\nexit 1\n",
            "timeout": "#!/bin/sh\nsleep 2\n",
        }
        with tempfile.TemporaryDirectory() as tmp:
            root = Path(tmp)
            repo, scope, scope_file = scope_fixture(root)
            prompt = root / 'prompt.txt'
            prompt.write_text('review')
            for name, contents in cases.items():
                fake = root / name
                fake.write_text(contents)
                fake.chmod(fake.stat().st_mode | stat.S_IXUSR)
                report = root / f'{name}.md'
                proc = subprocess.run([
                    sys.executable, str(HERE / 'adaptive_review.py'), 'run-cli',
                    '--prompt-file', str(prompt), '--project-root', str(repo), '--source-root', str(repo), '--diff-path', scope['diff_path'],
                    '--scope-file', str(scope_file), '--base-commit', scope['base_commit'], '--review-output-path', str(report), '--host', 'claude',
                    '--codex-command', str(fake), '--timeout', '0.1', '--no-workflow-available', '--no-agent-dispatch-available',
                ], capture_output=True, text=True, check=False)
                self.assertEqual(proc.returncode, 2, name)
                self.assertIn('INCOMPLETE', report.read_text(), name)

    def test_cli_trace_stops_at_first_valid_candidate_packet(self):
        with tempfile.TemporaryDirectory() as tmp:
            root = Path(tmp)
            repo, scope, scope_file = scope_fixture(root)
            prompt = root / 'prompt.txt'
            prompt.write_text('review')
            trace = root / 'trace'
            for host, preferred in [('claude', 'codex'), ('codex', 'claude')]:
                for case in ('valid', 'nonzero', 'stale', 'both_stale'):
                    with self.subTest(host=host, case=case):
                        trace.write_text('')
                        for cli in ('codex', 'claude'):
                            packet = review_packet(scope)
                            if case == 'both_stale' or (case == 'stale' and cli == preferred):
                                packet['decisions']['candidate_identity']['commit'] = 'other'
                            stub = root / cli
                            fake_reviewer(stub, packet)
                            lines = stub.read_text().splitlines(keepends=True)
                            lines.insert(1, f'echo {cli} >> {shlex.quote(str(trace))}\n')
                            if case == 'nonzero' and cli == preferred:
                                lines.insert(2, 'exit 1\n')
                            stub.write_text(''.join(lines))

                        report = root / f'{host}-{case}.md'
                        result = subprocess.run([
                            sys.executable, str(HERE / 'adaptive_review.py'), 'run-cli',
                            '--prompt-file', str(prompt), '--project-root', str(repo),
                            '--source-root', str(repo), '--diff-path', scope['diff_path'],
                            '--scope-file', str(scope_file), '--base-commit', scope['base_commit'],
                            '--review-output-path', str(report), '--host', host,
                            '--codex-command', str(root / 'codex'), '--claude-command', str(root / 'claude'),
                            '--no-workflow-available', '--no-agent-dispatch-available',
                        ], text=True, capture_output=True)
                        meta = json.loads(result.stdout)
                        attempts = [preferred] if case == 'valid' else [preferred, host]
                        self.assertEqual(trace.read_text().splitlines(), attempts)
                        if case == 'both_stale':
                            self.assertEqual(result.returncode, 2)
                            self.assertIsNone(meta['adversarial_model'])
                            self.assertEqual(meta['verdict'], 'INCOMPLETE')
                            self.assertIn('INCOMPLETE', report.read_text())
                            for cli in attempts:
                                self.assertIn(f'{cli}: invalid structured review', meta['fallback_reason'])
                        else:
                            self.assertEqual(result.returncode, 0, result.stderr)
                            self.assertEqual(meta['adversarial_model'], attempts[-1])
                            self.assertEqual(meta['runner_mode'], 'adversarial-cli')
                            self.assertEqual(meta['verdict'], 'PASS')
                            if case == 'stale':
                                self.assertIn(f'{preferred}: invalid structured review', meta['fallback_reason'])

    def test_cli_retries_comparable_host_cli_after_preferred_failure(self):
        with tempfile.TemporaryDirectory() as tmp:
            root = Path(tmp)
            repo, scope, scope_file = scope_fixture(root)
            prompt = root / 'prompt.txt'
            prompt.write_text('review')
            failed = root / 'failed-reviewer'
            failed.write_text('#!/bin/sh\nexit 1\n')
            failed.chmod(failed.stat().st_mode | stat.S_IXUSR)
            successful = root / 'codex-reviewer'
            fake_reviewer(successful, review_packet(scope))
            report = root / 'report.md'
            proc = subprocess.run([
                sys.executable, str(HERE / 'adaptive_review.py'), 'run-cli',
                '--prompt-file', str(prompt), '--project-root', str(repo), '--source-root', str(repo), '--diff-path', scope['diff_path'],
                '--scope-file', str(scope_file), '--base-commit', scope['base_commit'], '--review-output-path', str(report), '--host', 'codex',
                '--claude-command', str(failed), '--codex-command', str(successful), '--timeout', '2',
                '--no-workflow-available', '--no-agent-dispatch-available',
            ], capture_output=True, text=True, check=False)
            self.assertEqual(proc.returncode, 0, proc.stderr)
            metadata = json.loads(proc.stdout)
            self.assertEqual(metadata['adversarial_model'], 'codex')
            self.assertIn('using codex CLI', report.read_text())

    def test_no_automated_runner_persists_incomplete(self):
        with tempfile.TemporaryDirectory() as tmp:
            root = Path(tmp)
            repo, scope, scope_file = scope_fixture(root)
            prompt = root / 'prompt.txt'
            prompt.write_text('review')
            report = root / 'report.md'
            env = clean_review_env(root, PATH='/nonexistent')
            proc = subprocess.run([
                sys.executable, str(HERE / 'adaptive_review.py'), 'run-cli',
                '--prompt-file', str(prompt), '--project-root', str(repo), '--source-root', str(repo), '--diff-path', scope['diff_path'],
                '--scope-file', str(scope_file), '--base-commit', scope['base_commit'], '--review-output-path', str(report), '--host', 'unknown',
                '--no-workflow-available', '--no-agent-dispatch-available',
            ], env=env, capture_output=True, text=True, check=False)
            self.assertEqual(proc.returncode, 2)
            self.assertIn('runner_mode=incomplete', report.read_text())


class ClaudeReceiptTests(IsolatedReviewTestCase):
    def test_model_usage_supplies_identity_the_host_omits_at_top_level(self):
        output = json.dumps({'session_id': 's-1', 'result': 'packet', 'modelUsage': {
            'claude-sonnet-5-5': {'provider': 'firstParty'}}})
        packet, receipt = adaptive_review._claude_attempt_receipt(output)
        self.assertEqual(packet, 'packet')
        self.assertEqual((receipt['observed_provider'], receipt['observed_model'], receipt['disposition']),
                         ('firstParty', 'claude-sonnet-5-5', 'observed'))

    def test_ambiguous_model_usage_stays_partial(self):
        output = json.dumps({'session_id': 's-1', 'result': 'p', 'modelUsage': {
            'a': {'provider': 'firstParty'}, 'b': {'provider': 'firstParty'}}})
        self.assertEqual(adaptive_review._claude_attempt_receipt(output)[1]['disposition'], 'partial')


class CliPerStreamByteLimitTest(IsolatedReviewTestCase):
    """B085/5301: each reviewer stream has its own inclusive 8,388,608-byte allowance."""
    LIMIT = 8388608  # oracle fixed independently of adaptive_review.MAX_REVIEW_OUTPUT_BYTES

    def _run(self, root, repo, scope, scope_file, specs, tag):
        """specs maps cli -> dict(stdout_len, stderr_len, exit, malformed)."""
        prompt = root / 'prompt'
        prompt.write_text('Inspect the frozen changes.')
        attempts = root / 'attempts'
        attempts.write_text('')

        def reviewer(cli):
            spec = specs[cli]
            packet = review_packet(scope)
            packet['report'] += '\nReview supplied by ' + cli
            if cli == 'claude':
                packet['decisions']['reviewed_files'].append('README-' + cli)
            wire = b'not json' if spec.get('malformed') else json.dumps(packet).encode()
            if spec.get('stdout_len'):
                wire = wire + b' ' * (spec['stdout_len'] - len(wire))
            path = root / cli
            path.write_text(
                '#!/usr/bin/env python3\nimport os, sys\n'
                'with open("source", "rb") as f: assert f.read() == b"new"\n'
                f'with open({str(attempts)!r}, "a") as f: print({cli!r}, file=f)\n'
                f'os.write(1, {wire!r})\n'
                f'os.write(2, bytes([233]) * {spec.get("stderr_len", 0)})\n'
                f'sys.exit({spec.get("exit", 0)})\n')
            path.chmod(0o700)
            return path

        report = root / (tag + '.md')
        result = subprocess.run([sys.executable, str(HERE / 'adaptive_review.py'), 'run-cli',
            '--project-root', str(repo), '--source-root', str(repo), '--base-commit', scope['base_commit'],
            '--scope-file', str(scope_file), '--diff-path', scope['diff_path'], '--prompt-file', str(prompt),
            '--review-output-path', str(report), '--no-workflow-available', '--no-agent-dispatch-available',
            '--host', 'claude', '--requested-model', 'requested', '--effective-model', 'verified-preferred',
            '--fallback-effective-model', 'verified-second',
            '--codex-command', str(reviewer('codex')), '--claude-command', str(reviewer('claude'))],
            capture_output=True, text=True)
        return result, json.loads(result.stdout), report.read_text(), attempts.read_text().split()

    def _expect(self, run, calls, selected):
        result, metadata, saved, seen = run
        self.assertEqual(seen, calls)
        self.assertEqual(metadata['specialists_completed'], 0)
        if selected is None:
            self.assertEqual(result.returncode, 2, result.stderr)
            self.assertEqual(metadata['verdict'], 'INCOMPLETE')
            self.assertFalse(metadata['consolidator_completed'])
            self.assertIsNone(metadata['adversarial_model'])
            self.assertIsNone(metadata['effective_model'])
            self.assertNotIn('retained_decisions', metadata)
            self.assertIn('**Verdict:** INCOMPLETE', saved)
            self.assertNotIn('Review supplied by', saved)
            return
        self.assertEqual(result.returncode, 0, result.stderr)
        self.assertEqual(metadata['verdict'], 'PASS')
        self.assertTrue(metadata['consolidator_completed'])
        self.assertEqual(metadata['adversarial_model'], selected)
        self.assertEqual(metadata['requested_model'], 'requested')
        self.assertEqual(metadata['effective_model'], 'verified-preferred' if selected == 'codex' else 'verified-second')
        self.assertIn('Review supplied by ' + selected, saved)
        self.assertNotIn('Review supplied by ' + ('claude' if selected == 'codex' else 'codex'), saved)
        sidecar = Path(metadata['retained_decisions']).read_bytes()
        self.assertEqual(hashlib.sha256(sidecar).hexdigest(), metadata['decisions_sha256'])
        self.assertIn(metadata['decisions_sha256'], saved)
        # Only the selected reviewer's own declaration is retained.
        self.assertEqual('README-claude' in json.loads(sidecar)['reviewed_files'], selected == 'claude')

    @unittest.skipIf(os.name == 'nt', 'uses POSIX process groups and executable fixtures')
    def test_each_stream_has_its_own_inclusive_limit_at_cli_selection(self):
        L = self.LIMIT
        with tempfile.TemporaryDirectory() as tmp:
            root = Path(tmp)
            repo, scope, scope_file = scope_fixture(root)

            def check(tag, specs, calls, selected):
                with self.subTest(case=tag):
                    self._expect(self._run(root, repo, scope, scope_file, specs, tag), calls, selected)

            ok = {}
            # 1. preferred stderr: exactly at the limit wins despite stdout+stderr exceeding it; one byte over falls back.
            check('preferred-stderr-at-limit', {'codex': {'stderr_len': L}, 'claude': ok}, ['codex'], 'codex')
            check('preferred-stderr-over', {'codex': {'stderr_len': L + 1}, 'claude': ok}, ['codex', 'claude'], 'claude')
            # 2. alternate boundary, behind each independent preferred failure.
            for name, failure in (('nonzero', {'exit': 3}), ('malformed', {'malformed': True})):
                check(name + '-alternate-stderr-at-limit', {'codex': failure, 'claude': {'stderr_len': L}},
                      ['codex', 'claude'], 'claude')
                check(name + '-alternate-stderr-over', {'codex': failure, 'claude': {'stderr_len': L + 1}},
                      ['codex', 'claude'], None)
            check('both-stderr-over', {'codex': {'stderr_len': L + 1}, 'claude': {'stderr_len': L + 1}},
                  ['codex', 'claude'], None)
            check('restored-producer', {'codex': {'stderr_len': L}, 'claude': {'stderr_len': L + 1}}, ['codex'], 'codex')
            # 3. stdout allowance is independent: legal JSON whitespace padding to exactly the limit.
            check('preferred-stdout-at-limit', {'codex': {'stdout_len': L}, 'claude': ok}, ['codex'], 'codex')
            check('preferred-stdout-over', {'codex': {'stdout_len': L + 1}, 'claude': ok}, ['codex', 'claude'], 'claude')
            check('alternate-stdout-at-limit', {'codex': {'exit': 3}, 'claude': {'stdout_len': L}},
                  ['codex', 'claude'], 'claude')
            check('alternate-stdout-over', {'codex': {'exit': 3}, 'claude': {'stdout_len': L + 1}},
                  ['codex', 'claude'], None)
            check('both-streams-at-limit', {'codex': {'stdout_len': L, 'stderr_len': L}, 'claude': ok}, ['codex'], 'codex')
            check('both-streams-at-limit-alternate', {'codex': {'exit': 3}, 'claude': {'stdout_len': L, 'stderr_len': L}},
                  ['codex', 'claude'], 'claude')


if __name__ == '__main__':
    unittest.main()


class HostCarryPlanTest(IsolatedReviewTestCase):
    """B087 B01: the Python host attaches a parent-supplied carry plan at write-report."""

    def _fixture(self, root):
        repo = root / 'repo'
        repo.mkdir()
        def git(*args, env=None):
            return subprocess.run(['git', '-c', 'commit.gpgsign=false', '-c', 'core.hooksPath=/dev/null', *args], cwd=repo, check=True, capture_output=True, text=True, env=env).stdout.strip()
        git('init', '-b', 'main')
        git('config', 'user.name', 'Test')
        git('config', 'user.email', 'test@example.invalid')
        (repo / 'leaf-a.md').write_text('a0')
        (repo / 'leaf-b.md').write_text('b0')
        git('add', '.')
        git('commit', '-m', 'base')
        git('checkout', '-b', 'candidate')
        (repo / 'leaf-a.md').write_text('a1')
        (repo / 'leaf-b.md').write_text('b1')
        git('commit', '-am', 'round one')
        predecessor = git('rev-parse', 'HEAD')
        (repo / 'leaf-b.md').write_text('b2')
        git('commit', '-am', 'round two')
        capture = subprocess.run(['bash', str(HERE / 'get_diff.sh')], cwd=repo, check=True, capture_output=True, text=True, env=clean_review_env(root, REVIEW_PREDECESSOR_COMMIT=predecessor))
        scope_file = root / 'scope.json'
        scope_file.write_text(capture.stdout)
        return repo, json.loads(capture.stdout), scope_file, predecessor

    def _write(self, root, repo, scope, scope_file, angles, plan, name):
        angle_file = root / f'angles-{name}.json'
        angle_file.write_text(json.dumps(angles))
        body = root / 'body.md'
        body.write_text('Reviewed scope: all files and callers. Findings: none. Detailed verification completed. VERDICT: PASS')
        report = root / f'report-{name}.md'
        decisions = root / 'decisions.json'
        decisions.write_text(json.dumps({'review_contract_version': 2, 'candidate_identity': angles['a']['candidate_identity'], 'findings': []}))
        argv = [sys.executable, str(HERE / 'adaptive_review.py'), 'write-report', '--runner-mode', 'canonical-six-angle',
                '--specialists-completed', '6', '--consolidator-completed', 'true', '--verdict', 'PASS',
                '--angle-results', str(angle_file), '--body-file', str(body), '--review-output-path', str(report),
                '--scope-file', str(scope_file), '--review-decisions', str(decisions), '--project-root', str(repo), '--source-root', str(repo),
                '--diff-path', scope['diff_path'], '--base-commit', scope['base_commit']]
        if plan is not None:
            plan_file = root / f'plan-{name}.json'
            plan_file.write_text(json.dumps(plan))
            argv += ['--carry-plan', str(plan_file)]
        result = subprocess.run(argv, env=clean_review_env(root), capture_output=True, text=True)
        return result, report, angle_file

    def test_tc004_write_report_reads_parent_preview_over_two_mebibytes(self):
        with tempfile.TemporaryDirectory() as tmp:
            root = Path(tmp)
            with patch.dict(os.environ, {
                'REVIEW_SHARK_PROJECT_ROOT': '/outside/checkout',
                'REVIEW_PARENT_PREVIEW_PATH': str(root / 'missing-preview.json'),
                'REVIEW_PARENT_PREVIEW_REQUIRED': '1',
                'REVIEW_BASE': 'a' * 40,
                'REVIEW_PREDECESSOR_COMMIT': 'b' * 40,
            }):
                repo, scope, scope_file, predecessor = self._fixture(root)
                identity = {'commit': scope['candidate_commit'], 'tree': scope['candidate_tree'], 'diff_sha256': scope['diff_sha256']}
                packet = {'review_contract_version': 2, 'candidate_identity': identity, 'reviewed_files': ['leaf-b.md'], 'cross_file_fresh': True, 'findings': []}
                unit = {'version': 1, 'path': 'leaf-a.md', 'obligation': 'file_local', 'inputs': [], 'dynamic_lookup': False,
                        'predecessor_commit': predecessor, 'predecessor_run_id': 'review-a', 'predecessor_operation_digest': 'b' * 64}
                # The documented host step passes the whole preview, whose unit rows grow with the manifest.
                preview = {'carry_units': {label: [unit] for label in 'abcdef'}, 'units': 'x' * (3 * 1024 * 1024)}
                result, _, _ = self._write(root, repo, scope, scope_file, {label: packet for label in 'abcdef'}, preview, 'large')
            self.assertEqual(result.returncode, 0, result.stdout + result.stderr)
            self.assertEqual(json.loads(result.stdout)['verdict'], 'PASS')

    def test_write_report_credits_the_unchanged_leaf_only_with_a_parent_plan(self):
        with tempfile.TemporaryDirectory() as tmp:
            root = Path(tmp)
            repo, scope, scope_file, predecessor = self._fixture(root)
            self.assertEqual(scope['successor_delta']['changed_files'], ['leaf-b.md'])
            self.assertEqual(sorted(scope['changed_files']), ['leaf-a.md', 'leaf-b.md'])
            identity = {'commit': scope['candidate_commit'], 'tree': scope['candidate_tree'], 'diff_sha256': scope['diff_sha256']}
            packet = {'review_contract_version': 2, 'candidate_identity': identity, 'reviewed_files': ['leaf-b.md'], 'cross_file_fresh': True, 'findings': []}
            angles = {label: packet for label in 'abcdef'}
            unit = {'version': 1, 'path': 'leaf-a.md', 'obligation': 'file_local', 'inputs': [], 'dynamic_lookup': False,
                    'predecessor_commit': predecessor, 'predecessor_run_id': 'review-a', 'predecessor_operation_digest': 'b' * 64}
            # Without the parent plan the unchanged leaf is not inspected: the writer refuses success.
            result, report, _ = self._write(root, repo, scope, scope_file, angles, None, 'none')
            self.assertEqual(result.returncode, 2, result.stderr)
            self.assertEqual(json.loads(result.stdout)['verdict'], 'INCOMPLETE')
            # With it the same reviewer replies pass, and the saved bytes carry the plan the admission reads.
            result, report, angle_file = self._write(root, repo, scope, scope_file, angles, [unit], 'plan')
            self.assertEqual(result.returncode, 0, result.stderr)
            metadata = json.loads(result.stdout)
            self.assertEqual(metadata['verdict'], 'PASS')
            self.assertEqual(metadata['specialists_completed'], 6)
            saved = json.loads(Path(metadata['retained_angles']).read_bytes())
            for label in 'abcdef':
                self.assertEqual(saved[label]['carried_units'], [unit])
                self.assertEqual(saved[label]['reviewed_files'], ['leaf-b.md'])
                self.assertIs(saved[label]['cross_file_fresh'], True)
            self.assertIn(hashlib.sha256(Path(metadata['retained_angles']).read_bytes()).hexdigest(), report.read_text())
            # A reviewed path stays fresh even when proposed; another predecessor is refused.
            changed = {**unit, 'path': 'leaf-b.md'}
            result, _, _ = self._write(root, repo, scope, scope_file, angles, [changed], 'changed')
            self.assertEqual(result.returncode, 2)  # leaf-a remains uncovered
            # With leaf-a credited, the proposed reviewed path is dropped: accepted, and only leaf-a is carried.
            result, _, _ = self._write(root, repo, scope, scope_file, angles, [unit, changed], 'changed-covered')
            self.assertEqual(result.returncode, 0, result.stderr)
            saved = json.loads(Path(json.loads(result.stdout)['retained_angles']).read_bytes())
            self.assertEqual(saved['a']['carried_units'], [unit])
            # A unit whose path is not a string is refused cleanly, not with a traceback.
            result, _, _ = self._write(root, repo, scope, scope_file, angles, [{**unit, 'path': ['leaf-a.md']}], 'nonstring')
            self.assertNotEqual(result.returncode, 0)
            self.assertNotIn('Traceback', result.stderr)
            result, _, _ = self._write(root, repo, scope, scope_file, angles, [{**unit, 'predecessor_commit': 'c' * 40}], 'other')
            self.assertEqual(result.returncode, 2)


class MaterialPacketWriterTest(IsolatedReviewTestCase):
    """B087 B07: the shipped writer retains both material packets and binds their digests in the header."""

    def test_write_report_binds_both_material_packets(self):
        with tempfile.TemporaryDirectory() as tmp:
            root = Path(tmp)
            repo, scope, scope_file = scope_fixture(root)
            reply = review_packet(scope)['decisions']
            decisions = root / 'decisions.json'
            decisions.write_text(json.dumps(reply))
            angles = root / 'angles.json'
            angles.write_text(json.dumps({label: reply for label in 'abcdef'}))
            body = root / 'body.md'
            body.write_text('Reviewed scope: all files and callers. Findings: none. Detailed verification completed.\nMATERIAL_DECISION: DEC-1\nVERDICT: PASS')
            impacts, dispositions = root / 'impacts.json', root / 'dispositions.json'
            impacts.write_bytes(b'{"decisions": []}\n')
            dispositions.write_bytes(b'{"decisions": [] }')

            def write(name, *extra):
                report = root / f'{name}.md'
                result = subprocess.run([
                    sys.executable, str(HERE / 'adaptive_review.py'), 'write-report', '--runner-mode', 'canonical-six-angle',
                    '--specialists-completed', '6', '--consolidator-completed', 'true', '--verdict', 'PASS',
                    '--angle-results', str(angles), '--review-decisions', str(decisions), '--body-file', str(body),
                    '--review-output-path', str(report), '--scope-file', str(scope_file), '--project-root', str(repo),
                    '--source-root', str(repo), '--diff-path', scope['diff_path'], '--base-commit', scope['base_commit'], *extra,
                ], capture_output=True, text=True)
                return result, report

            result, report = write('both', '--material-impacts', str(impacts), '--material-dispositions', str(dispositions))
            self.assertEqual(result.returncode, 0, result.stderr)
            metadata = json.loads(result.stdout)
            header = report.read_text().split('\n---\n')[0]
            for label, path, key in (('Expected material impacts', impacts, 'retained_material_impacts'), ('Material dispositions', dispositions, 'retained_material_dispositions')):
                retained = Path(metadata[key])
                self.assertEqual(retained.read_bytes(), path.read_bytes())
                self.assertIn(f'**{label} SHA-256:** `{hashlib.sha256(path.read_bytes()).hexdigest()}`', header)
            # One packet alone cannot support a material decision: the report is INCOMPLETE and binds nothing.
            result, report = write('one', '--material-impacts', str(impacts))
            self.assertEqual(result.returncode, 2, result.stderr)
            self.assertEqual(json.loads(result.stdout)['verdict'], 'INCOMPLETE')
            self.assertNotIn('material impacts SHA-256', report.read_text())
            # Without packets the header is unchanged from the legacy writer.
            result, report = write('none')
            self.assertEqual(result.returncode, 0, result.stderr)
            self.assertNotIn('material', report.read_text().split('\n---\n')[0].lower())


class CarriedCreditShapeTest(IsolatedReviewTestCase):
    """Shared versioned fixture; the Go admission and native workflow tests read the same file."""

    MESSAGES = {
        "cross_file": "fresh cross-file", "closed_inputs": "closed input list", "version": "credit version",
        "identity": "predecessor identity", "path": "changed since the predecessor", "input": "declared input",
        "duplicate": "duplicated", "overlap": "both fresh and carried", "missing": "incomplete reviewed_files coverage",
    }

    def test_shared_credit_cases(self):
        doc = json.loads((Path(__file__).parent / "testdata" / "credit_cases.json").read_text())
        scope = {"changed_files": doc["changed_files"], "successor_delta": doc["successor_delta"]}
        for case in doc["cases"]:
            with self.subTest(case=case["name"]):
                if case["error_key"] is None:
                    adaptive_review._check_angle_coverage(case["angle"], scope)
                else:
                    with self.assertRaisesRegex(ValueError, self.MESSAGES[case["error_key"]]):
                        adaptive_review._check_angle_coverage(case["angle"], scope)

    def test_credit_requires_a_captured_delta(self):
        doc = json.loads((Path(__file__).parent / "testdata" / "credit_cases.json").read_text())
        angle = doc["cases"][0]["angle"]
        with self.assertRaisesRegex(ValueError, "captured successor delta"):
            adaptive_review._check_angle_coverage(angle, {"changed_files": doc["changed_files"]})


class ConsolidationDiscoveryWriterTest(IsolatedReviewTestCase):
    """B087 B02: the host writer refuses a discovery without the responsible angle's fresh inspection."""

    def test_write_report_requires_a_fresh_responsible_inspection(self):
        with tempfile.TemporaryDirectory() as tmp:
            root = Path(tmp)
            repo, scope, scope_file = scope_fixture(root)
            reply = review_packet(scope)['decisions']
            site = {'file': 'internal/foo.go', 'start_line': 10, 'end_line': 12}
            observation = 'concrete callback is never registered when parse fails'
            inspection = {**site, 'observation': observation, 'tree': scope['candidate_tree'], 'assigned_angle': 'a', 'responder_angle': 'a'}
            body = root / 'body.md'
            body.write_text('Reviewed scope: all files and callers. Findings: none. Detailed verification completed.\nVERDICT: PASS')

            def write(name, *, packet_a, discovery):
                decisions = root / f'{name}-decisions.json'
                decisions.write_text(json.dumps({**reply, 'discoveries': discovery}))
                angles = root / f'{name}-angles.json'
                angles.write_text(json.dumps({label: (packet_a if label == 'a' else reply) for label in 'abcdef'}))
                report = root / f'{name}.md'
                result = subprocess.run([
                    sys.executable, str(HERE / 'adaptive_review.py'), 'write-report', '--runner-mode', 'canonical-six-angle',
                    '--specialists-completed', '6', '--consolidator-completed', 'true', '--verdict', 'PASS',
                    '--angle-results', str(angles), '--review-decisions', str(decisions), '--body-file', str(body),
                    '--review-output-path', str(report), '--scope-file', str(scope_file), '--project-root', str(repo),
                    '--source-root', str(repo), '--diff-path', scope['diff_path'], '--base-commit', scope['base_commit'],
                ], capture_output=True, text=True)
                return result

            discovery = [{**site, 'angle': 'a', 'observation': observation}]
            ok = write('ok', packet_a={**reply, 'site_inspections': [inspection]}, discovery=discovery)
            self.assertEqual(ok.returncode, 0, ok.stderr)
            self.assertEqual(json.loads(ok.stdout)['verdict'], 'PASS')
            for name, packet, found in (
                ('withheld', reply, discovery),
                ('neighbor', {**reply, 'site_inspections': [{**inspection, 'start_line': 20, 'end_line': 22}]}, discovery),
                ('other-tree', {**reply, 'site_inspections': [{**inspection, 'tree': 'f' * 40}]}, discovery),
                ('answered-by-e', {**reply, 'site_inspections': [{**inspection, 'responder_angle': 'e'}]}, discovery),
                ('substituted', {**reply, 'site_inspections': [inspection]}, [{**discovery[0], 'observation': 'another plausible observation'}]),
                ('removed', {**reply, 'site_inspections': [inspection]}, [{**discovery[0], 'observation': ''}]),
            ):
                with self.subTest(name):
                    result = write(name, packet_a=packet, discovery=found)
                    self.assertEqual(result.returncode, 2, result.stderr)
                    metadata = json.loads(result.stdout)
                    self.assertEqual(metadata['verdict'], 'INCOMPLETE')
                    self.assertEqual(metadata['specialists_completed'], 6)

class TC003PacketScopeTest(IsolatedReviewTestCase):
    def test_v3_scope_and_cross_file_equality(self):
        scope = {'candidate_commit': 'c', 'candidate_tree': 't', 'diff_sha256': 'd', 'changed_files': ['a.go']}
        identity = {'commit': 'c', 'tree': 't', 'diff_sha256': 'd'}
        finding = {'file': 'a.go', 'line': 1, 'severity': 'blocker', 'rule': 'BUG', 'summary': 'bad', 'diagnosis': 'wrong', 'impact': 'incorrect', 'evidence': 'observed', 'related_files': ['lib.go']}
        decision = {**finding, 'origin': 'a', 'finding_id': 'F-1', 'disposition': 'open', 'reason': 'confirmed'}
        packet = {'review_contract_version': 3, 'candidate_identity': identity, 'findings': [decision]}
        validate_review_decisions(packet, scope, [{**finding, 'origin': 'a'}], 'FAIL')
        for invalid in (None, ['../escape'], ['lib.go', 'lib.go']):
            with self.subTest(invalid=invalid), self.assertRaises(ValueError):
                validate_review_decisions({**packet, 'findings': [{**decision, 'related_files': invalid}]}, scope, [{**finding, 'origin': 'a'}], 'FAIL')
        with self.assertRaises(ValueError):
            validate_review_decisions({**packet, 'findings': [{**decision, 'related_files': []}]}, scope, [{**finding, 'origin': 'a'}], 'FAIL')

    def test_v2_credit_unit_shape_is_accepted(self):
        unit = {'version': 2, 'obligation': 'file_local', 'path': 'a.go', 'inputs': [], 'dynamic_lookup': False,
                'predecessor_commit': 'c', 'predecessor_run_id': 'r', 'predecessor_operation_digest': 'a' * 64}
        delta = {'predecessor_commit': 'c', 'changed_files': []}
        self.assertEqual(adaptive_review._check_carried_unit(unit, delta, {'a.go'}, set()), 'a.go')
        with self.assertRaises(ValueError):
            adaptive_review._check_carried_unit({**unit, 'version': True}, delta, {'a.go'}, set())

    def test_writer_rejects_mixed_angle_and_decision_versions(self):
        with tempfile.TemporaryDirectory() as tmp:
            root = Path(tmp)
            repo, scope, scope_file = scope_fixture(root)
            identity = {'commit': scope['candidate_commit'], 'tree': scope['candidate_tree'], 'diff_sha256': scope['diff_sha256']}
            angles = {name: {'review_contract_version': 3, 'candidate_identity': identity, 'reviewed_files': scope['changed_files'], 'findings': []} for name in 'abcdef'}
            decisions = {'review_contract_version': 2, 'candidate_identity': identity, 'findings': []}
            angle_file, decision_file, body = root / 'angles.json', root / 'decisions.json', root / 'body.txt'
            angle_file.write_text(json.dumps(angles)); decision_file.write_text(json.dumps(decisions))
            body.write_text('Scope: all changed files and callers were inspected in the candidate. Findings: none were found. VERDICT: PASS')
            result = subprocess.run([sys.executable, str(HERE / 'adaptive_review.py'), 'write-report', '--body-file', str(body),
                '--project-root', str(repo), '--source-root', str(repo), '--review-output-path', str(root / 'report.md'),
                '--runner-mode', 'dispatched-six-angle', '--specialists-completed', '6', '--consolidator-completed', 'true',
                '--fallback-reason', 'host dispatch', '--base-commit', scope['base_commit'], '--diff-path', scope['diff_path'], '--verdict', 'PASS',
                '--scope-file', str(scope_file), '--angle-results', str(angle_file), '--review-decisions', str(decision_file)],
                capture_output=True, text=True)
            metadata = json.loads(result.stdout)
            self.assertEqual(metadata['verdict'], 'INCOMPLETE', result.stdout + result.stderr)
            self.assertIn('versions differ', metadata['fallback_reason'])
            self.assertEqual(result.returncode, 2)

    def test_public_writer_accepts_v3_finding_scopes_and_rejects_mismatch(self):
        with tempfile.TemporaryDirectory() as tmp:
            root = Path(tmp)
            repo, scope, scope_file = scope_fixture(root)
            identity = {'commit': scope['candidate_commit'], 'tree': scope['candidate_tree'], 'diff_sha256': scope['diff_sha256']}
            finding = {'file': 'source', 'line': 1, 'severity': 'blocker', 'rule': 'BUG', 'summary': 'bad', 'diagnosis': 'wrong', 'impact': 'bad result', 'evidence': 'observed'}
            body = root / 'body.txt'
            body.write_text('Scope: all changed files and callers were inspected in the candidate. Findings: one confirmed blocker. VERDICT: FAIL')
            for name, file_path, raw_paths, decision_paths, expected in [
                ('single', 'source', [], [], 'FAIL'),
                ('cross', 'source', ['lib.go'], ['lib.go'], 'FAIL'),
                ('mismatch', 'source', ['lib.go'], [], 'INCOMPLETE'),
                ('unknown-primary', 'unresolved-review-path.go', [], [], 'INCOMPLETE'),
                ('unknown-related', 'source', ['unresolved-review-path.go'], ['unresolved-review-path.go'], 'INCOMPLETE'),
            ]:
                with self.subTest(name=name):
                    item = {**finding, 'file': file_path}
                    raw = {**item, 'related_files': raw_paths}
                    angles = {label: {'review_contract_version': 3, 'candidate_identity': identity, 'reviewed_files': scope['changed_files'], 'findings': [raw] if label == 'a' else []} for label in 'abcdef'}
                    decision = {**item, 'related_files': decision_paths, 'origin': 'a', 'finding_id': 'F-1', 'disposition': 'open', 'reason': 'confirmed'}
                    decisions = {'review_contract_version': 3, 'candidate_identity': identity, 'findings': [decision]}
                    angle_file, decision_file = root / 'angles.json', root / 'decisions.json'
                    angle_file.write_text(json.dumps(angles)); decision_file.write_text(json.dumps(decisions))
                    result = subprocess.run([sys.executable, str(HERE / 'adaptive_review.py'), 'write-report', '--body-file', str(body),
                        '--project-root', str(repo), '--source-root', str(repo), '--review-output-path', str(root / (name + '.md')),
                        '--runner-mode', 'dispatched-six-angle', '--specialists-completed', '6', '--consolidator-completed', 'true', '--fallback-reason', 'host dispatch',
                        '--base-commit', scope['base_commit'], '--diff-path', scope['diff_path'], '--verdict', 'FAIL',
                        '--scope-file', str(scope_file), '--angle-results', str(angle_file), '--review-decisions', str(decision_file)],
                        env=clean_review_env(root), capture_output=True, text=True)
                    metadata = json.loads(result.stdout)
                    self.assertEqual(metadata['verdict'], expected, result.stdout + result.stderr)
                    self.assertEqual(result.returncode, 0 if expected == 'FAIL' else 2)
                    if name == 'cross':
                        retained = json.loads(Path(metadata['retained_decisions']).read_text())
                        self.assertEqual(retained['findings'][0]['related_files'], ['lib.go'])
                    if name == 'mismatch':
                        self.assertIn('scope differ', metadata['fallback_reason'])
                    if name in ('unknown-primary', 'unknown-related'):
                        self.assertIn('does not resolve', metadata['fallback_reason'])

    def test_writer_resolves_baseline_deletion_rename_and_predecessor_paths(self):
        with tempfile.TemporaryDirectory() as tmp:
            root = Path(tmp)
            repo = root / 'repo'
            repo.mkdir()
            def git(*args):
                return subprocess.run(['git', '-c', 'commit.gpgsign=false', '-c', 'core.hooksPath=/dev/null', *args], cwd=repo, check=True, capture_output=True, text=True).stdout.strip()
            git('init', '-b', 'main')
            git('config', 'commit.gpgsign', 'false')
            git('config', 'user.name', 'Test')
            git('config', 'user.email', 'test@example.invalid')
            (repo / 'dep.go').write_text('package p\n')
            (repo / 'removed.go').write_text('package p\n')
            (repo / 'old_name.go').write_text('package p\n')
            git('add', 'dep.go', 'removed.go', 'old_name.go')
            git('commit', '-m', 'base')
            base = git('rev-parse', 'HEAD')
            (repo / 'temp.go').write_text('package p\n')
            git('add', 'temp.go')
            git('commit', '-m', 'pred')
            pred = git('rev-parse', 'HEAD')
            git('rm', 'removed.go', 'temp.go')
            git('mv', 'old_name.go', 'new_name.go')
            (repo / 'changed.go').write_text('package p\n')
            git('add', 'changed.go')
            git('commit', '-m', 'candidate')
            capture = subprocess.run(['bash', str(HERE / 'get_diff.sh')], cwd=repo, env=clean_review_env(root, REVIEW_BASE=base, REVIEW_PREDECESSOR_COMMIT=pred), check=True, capture_output=True, text=True)
            scope = json.loads(capture.stdout)
            scope_file = root / 'scope.json'
            scope_file.write_text(capture.stdout)
            identity = {'commit': scope['candidate_commit'], 'tree': scope['candidate_tree'], 'diff_sha256': scope['diff_sha256']}
            body = root / 'body.txt'
            body.write_text('Scope: all changed files and callers were inspected in the candidate. Findings: one confirmed blocker. VERDICT: FAIL')
            for idx, (primary, related) in enumerate([
                ('dep.go', []),
                ('removed.go', ['dep.go']),
                ('old_name.go', ['new_name.go']),
                ('temp.go', ['changed.go']),
            ]):
                with self.subTest(primary=primary, related=related):
                    finding = {'file': primary, 'line': 1, 'severity': 'blocker', 'rule': 'BUG', 'summary': 'bad', 'diagnosis': 'wrong', 'impact': 'bad result', 'evidence': 'observed', 'related_files': related}
                    angles = {label: {'review_contract_version': 3, 'candidate_identity': identity, 'reviewed_files': [*scope['changed_files'], *adaptive_review._successor_only_paths(scope)], 'findings': [finding] if label == 'a' else []} for label in 'abcdef'}
                    decision = {**finding, 'origin': 'a', 'finding_id': 'F-1', 'disposition': 'open', 'reason': 'confirmed'}
                    decisions = {'review_contract_version': 3, 'candidate_identity': identity, 'findings': [decision]}
                    angle_file, decision_file = root / f'angles-{idx}.json', root / f'decisions-{idx}.json'
                    angle_file.write_text(json.dumps(angles)); decision_file.write_text(json.dumps(decisions))
                    result = subprocess.run([sys.executable, str(HERE / 'adaptive_review.py'), 'write-report', '--body-file', str(body),
                        '--project-root', str(repo), '--source-root', str(repo), '--review-output-path', str(root / f'report-{idx}.md'),
                        '--runner-mode', 'dispatched-six-angle', '--specialists-completed', '6', '--consolidator-completed', 'true', '--fallback-reason', 'host dispatch',
                        '--base-commit', scope['base_commit'], '--diff-path', scope['diff_path'], '--verdict', 'FAIL',
                        '--scope-file', str(scope_file), '--angle-results', str(angle_file), '--review-decisions', str(decision_file)],
                        env=clean_review_env(root), capture_output=True, text=True)
                    metadata = json.loads(result.stdout)
                    self.assertEqual(metadata['verdict'], 'FAIL', result.stdout + result.stderr)
                    self.assertEqual(result.returncode, 0)

    def test_write_report_caches_finding_tree_lookups_across_angles_and_decisions(self):
        with tempfile.TemporaryDirectory() as tmp:
            root = Path(tmp)
            repo, scope, scope_file = scope_fixture(root)
            identity = {'commit': scope['candidate_commit'], 'tree': scope['candidate_tree'], 'diff_sha256': scope['diff_sha256']}
            finding = {'file': 'source', 'line': 1, 'severity': 'blocker', 'rule': 'BUG', 'summary': 'bad', 'diagnosis': 'wrong', 'impact': 'bad result', 'evidence': 'observed', 'related_files': ['lib.go']}
            angles = {label: {'review_contract_version': 3, 'candidate_identity': identity, 'reviewed_files': scope['changed_files'], 'findings': [{**finding, 'evidence': f'seen in {label}'}]} for label in 'abcdef'}
            decisions = {'review_contract_version': 3, 'candidate_identity': identity, 'findings': [{**finding, 'evidence': f'seen in {label}', 'origin': label, 'finding_id': f'F-{idx}', 'disposition': 'open', 'reason': 'confirmed'} for idx, label in enumerate('abcdef', 1)]}
            body = root / 'body.txt'
            body.write_text('Scope: all changed files and callers were inspected in the candidate. Findings: confirmed blockers. VERDICT: FAIL')
            angle_file, decision_file = root / 'angles.json', root / 'decisions.json'
            angle_file.write_text(json.dumps(angles)); decision_file.write_text(json.dumps(decisions))
            args = adaptive_review.parser().parse_args([
                'write-report', '--body-file', str(body), '--project-root', str(repo), '--source-root', str(repo),
                '--review-output-path', str(root / 'cached.md'), '--runner-mode', 'dispatched-six-angle',
                '--specialists-completed', '6', '--consolidator-completed', 'true', '--fallback-reason', 'host dispatch',
                '--base-commit', scope['base_commit'], '--diff-path', scope['diff_path'], '--verdict', 'FAIL',
                '--scope-file', str(scope_file), '--angle-results', str(angle_file), '--review-decisions', str(decision_file),
            ])
            calls = []
            orig = adaptive_review.run_bounded_git
            def counting(argv, **kw):
                if 'ls-tree' in argv:
                    calls.append(argv[-1])
                return orig(argv, **kw)
            with patch.object(adaptive_review, 'run_bounded_git', side_effect=counting):
                buf = io.StringIO()
                with contextlib.redirect_stdout(buf):
                    rc = adaptive_review.write_report(args)
            self.assertEqual(rc, 0, buf.getvalue())
            self.assertEqual(calls, [scope['candidate_tree']])

    def test_successor_only_paths_required_in_python_six_angle_cli_and_assignments(self):
        scope = {
            'candidate_commit': 'c' * 40,
            'candidate_tree': 't' * 40,
            'diff_sha256': 'd' * 64,
            'changed_files': ['keep.go', 'edited.go'],
            'successor_delta': {'predecessor_commit': 'p' * 40, 'changed_files': ['edited.go', 'restored.go', 'temp.go']},
        }
        identity = {'commit': scope['candidate_commit'], 'tree': scope['candidate_tree'], 'diff_sha256': scope['diff_sha256']}
        unit = {
            'version': 2, 'path': 'keep.go', 'obligation': 'file_local', 'inputs': [], 'dynamic_lookup': False,
            'predecessor_commit': 'p' * 40, 'predecessor_run_id': 'r1', 'predecessor_operation_digest': 'a' * 64,
        }
        for use_carry in (False, True):
            base_files = ['edited.go'] if use_carry else ['keep.go', 'edited.go']
            bad_packet = {'review_contract_version': 2, 'candidate_identity': identity, 'reviewed_files': base_files, 'findings': []}
            good_packet = {'review_contract_version': 2, 'candidate_identity': identity, 'reviewed_files': [*base_files, 'restored.go', 'temp.go'], 'findings': []}
            if use_carry:
                bad_packet.update(carried_units=[unit], cross_file_fresh=True)
                good_packet.update(carried_units=[unit], cross_file_fresh=True)
            with self.assertRaisesRegex(ValueError, 'restored.go'):
                adaptive_review._check_angle_coverage(bad_packet, scope)
            adaptive_review._check_angle_coverage(good_packet, scope)
        cli_bad = {'review_contract_version': 2, 'candidate_identity': identity, 'reviewed_files': ['keep.go', 'edited.go'], 'findings': []}
        cli_good = {'review_contract_version': 2, 'candidate_identity': identity, 'reviewed_files': ['keep.go', 'edited.go', 'restored.go', 'temp.go'], 'findings': []}
        with self.assertRaisesRegex(ValueError, 'temp.go'):
            adaptive_review.validate_review_decisions(cli_bad, scope, [], 'PASS', require_reviewed_files=True)
        adaptive_review.validate_review_decisions(cli_good, scope, [], 'PASS', require_reviewed_files=True)

        import review_assignments
        with tempfile.TemporaryDirectory() as tmp:
            root = Path(tmp)
            repo = root / 'repo'
            repo.mkdir()
            def git(*args):
                return subprocess.run(['git', '-c', 'commit.gpgsign=false', '-c', 'core.hooksPath=/dev/null', '-C', str(repo), *args], check=True, capture_output=True, text=True).stdout.strip()
            git('init', '-b', 'main')
            git('config', 'user.name', 'Test')
            git('config', 'user.email', 'test@example.invalid')
            (repo / 'keep.go').write_text('package p\n')
            (repo / 'edited.go').write_text('package p\n')
            git('add', '.')
            git('commit', '-m', 'base')
            base = git('rev-parse', 'HEAD')
            (repo / 'keep.go').write_text('package p\n// pred keep\n')
            (repo / 'edited.go').write_text('package p\n// pred edit\n')
            (repo / 'temp.go').write_text('package p\n// temp\n')
            git('add', '.')
            git('commit', '-m', 'pred')
            pred = git('rev-parse', 'HEAD')
            git('rm', '-q', 'temp.go')
            (repo / 'edited.go').write_text('package p\n// cand edit\n')
            git('commit', '-am', 'cand')
            cand = git('rev-parse', 'HEAD')
            run_dir = root / 'run'
            run_dir.mkdir()
            base_patch = subprocess.run(['git', '--literal-pathspecs', '-C', str(repo), 'diff', '--no-ext-diff', '--no-renames', '--binary', base, cand, '--', 'keep.go', 'edited.go'], check=True, capture_output=True).stdout
            delta_patch = subprocess.run(['git', '--literal-pathspecs', '-C', str(repo), 'diff', '--no-ext-diff', '--no-renames', '--binary', pred, cand, '--', 'edited.go', 'temp.go'], check=True, capture_output=True).stdout
            bp = run_dir / 'base.patch'; bp.write_bytes(base_patch)
            dp = run_dir / 'delta.patch'; dp.write_bytes(delta_patch)
            bsha = hashlib.sha256(base_patch).hexdigest(); dsha = hashlib.sha256(delta_patch).hexdigest()
            assign_scope = {
                'project_root': str(repo), 'base_commit': base, 'candidate_commit': cand, 'candidate_tree': git('rev-parse', cand + '^{tree}'),
                'changed_files': ['keep.go', 'edited.go'], 'successor_delta': {'predecessor_commit': pred, 'changed_files': ['edited.go', 'temp.go']},
            }
            preview = {
                'run_id': 'run-1', 'scope_digest': 's' * 64, 'candidate_commit': cand, 'candidate_tree': assign_scope['candidate_tree'],
                'successor_only_paths': ['temp.go'], 'successor_only_count': 1,
                'carry_units': {k: [] for k in 'abcdef'},
                'units': [{'path': p, 'angle': k, 'disposition': 'fresh'} for k in 'abcdef' for p in ('keep.go', 'edited.go')],
                'review_assignments': {
                    'run_id': 'run-1', 'scope_digest': 's' * 64,
                    'angles': {k: {
                        'fresh_paths': ['keep.go', 'edited.go'], 'delta_paths': ['edited.go', 'temp.go'],
                        'successor_only_paths': ['temp.go'], 'base_context_paths': [], 'delta_context_paths': [],
                        'base_diff_path': str(bp), 'base_diff_sha256': bsha, 'delta_diff_path': str(dp), 'delta_diff_sha256': dsha,
                    } for k in 'abcdef'},
                },
            }
            receipt = {'run_id': 'run-1', 'scope_digest': 's' * 64}
            review_assignments.verify_assignments(assign_scope, preview, receipt, run_dir)
            bad_preview = json.loads(json.dumps(preview))
            bad_preview['review_assignments']['angles']['a']['successor_only_paths'] = []
            with self.assertRaisesRegex(ValueError, 'successor-only'):
                review_assignments.verify_assignments(assign_scope, bad_preview, receipt, run_dir)

            # Retained pre-fix R100 scope (omitting pre_temp.go from delta) still requires pre_temp.go.
            (repo / 'pre_temp.go').write_text('package p\n// r100 pred line 1\n// r100 pred line 2\n')
            git('add', 'pre_temp.go')
            git('commit', '-m', 'pred rename source')
            rpred = git('rev-parse', 'HEAD')
            git('mv', 'pre_temp.go', 'moved_temp.go')
            git('commit', '-m', 'r100 rename')
            rcand = git('rev-parse', 'HEAD')
            legacy_scope = {
                'project_root': str(repo), 'base_commit': base, 'candidate_commit': rcand,
                'candidate_tree': git('rev-parse', rcand + '^{tree}'), 'diff_sha256': 'd' * 64,
                'changed_files': ['keep.go', 'moved_temp.go'],
                'successor_delta': {'predecessor_commit': rpred, 'changed_files': ['moved_temp.go']},
            }
            self.assertEqual(adaptive_review._successor_only_paths(legacy_scope), ['pre_temp.go'])
            with self.assertRaisesRegex(ValueError, 'pre_temp.go'):
                adaptive_review._check_angle_coverage({'review_contract_version': 3, 'candidate_identity': {'commit': rcand, 'tree': legacy_scope['candidate_tree'], 'diff_sha256': 'd' * 64}, 'reviewed_files': ['keep.go', 'moved_temp.go'], 'findings': []}, legacy_scope)
            adaptive_review._check_angle_coverage({'review_contract_version': 3, 'candidate_identity': {'commit': rcand, 'tree': legacy_scope['candidate_tree'], 'diff_sha256': 'd' * 64}, 'reviewed_files': ['keep.go', 'moved_temp.go', 'pre_temp.go'], 'findings': []}, legacy_scope)

    def test_rename_sources_called_once_and_fails_closed_when_tree_missing(self):
        with tempfile.TemporaryDirectory() as tmp:
            repo = Path(tmp) / 'repo'
            repo.mkdir()
            def git(*a):
                return subprocess.check_output(
                    ['git', '-c', 'user.name=T', '-c', 'user.email=t@e.invalid', '-c', 'commit.gpgsign=false', '-C', str(repo), *a],
                    text=True,
                ).strip()
            git('init', '-b', 'main')
            (repo / 'keep.go').write_text('package p\n')
            (repo / 'carry.go').write_text('package p\nfunc carry() {}\n')
            git('add', 'keep.go', 'carry.go')
            git('commit', '-m', 'base')
            base = git('rev-parse', 'HEAD')
            (repo / 'pre_temp.go').write_text('package p\n// pred line 1\n// pred line 2\nfunc pred() {}\n')
            git('add', 'pre_temp.go')
            git('commit', '-m', 'pred')
            pred_commit, pred_tree = git('rev-parse', 'HEAD'), git('rev-parse', 'HEAD^{tree}')
            git('mv', 'pre_temp.go', 'moved_temp.go')
            git('commit', '-m', 'rename')
            cand_commit, cand_tree = git('rev-parse', 'HEAD'), git('rev-parse', 'HEAD^{tree}')
            scope = {
                'project_root': str(repo), 'base_commit': base, 'candidate_commit': cand_commit,
                'candidate_tree': cand_tree, 'diff_sha256': 'd' * 64,
                'changed_files': ['keep.go', 'carry.go', 'moved_temp.go'],
                'successor_delta': {'predecessor_commit': pred_commit, 'predecessor_tree': pred_tree, 'changed_files': ['moved_temp.go']},
            }
            identity = {'commit': cand_commit, 'tree': cand_tree, 'diff_sha256': 'd' * 64}
            fresh_packets = {name: {'review_contract_version': 3, 'candidate_identity': identity, 'reviewed_files': ['keep.go', 'carry.go', 'moved_temp.go', 'pre_temp.go'], 'findings': []} for name in 'abcdef'}
            with patch.object(adaptive_review, 'rename_sources', wraps=adaptive_review.rename_sources) as spy:
                _, completed, errors = adaptive_review.inspect_angle_packets(json.dumps(fresh_packets).encode(), scope)
                self.assertEqual((completed, errors), (6, []))
                self.assertEqual(spy.call_count, 1)

            carry_unit = {'version': 2, 'path': 'carry.go', 'obligation': 'file_local', 'inputs': [], 'dynamic_lookup': False, 'predecessor_commit': pred_commit, 'predecessor_run_id': 'r1', 'predecessor_operation_digest': 'e' * 64}
            mixed_packets = {
                **fresh_packets,
                'a': {'review_contract_version': 3, 'candidate_identity': identity, 'reviewed_files': ['keep.go', 'moved_temp.go', 'pre_temp.go'], 'carried_units': [carry_unit], 'cross_file_fresh': True, 'findings': []},
            }
            with patch.object(adaptive_review, 'rename_sources', wraps=adaptive_review.rename_sources) as spy:
                _, completed, errors = adaptive_review.inspect_angle_packets(json.dumps(mixed_packets).encode(), scope)
                self.assertEqual((completed, errors), (6, []))
                self.assertEqual(spy.call_count, 1)

            broken_scope = {**scope, 'successor_delta': {'predecessor_commit': 'deadbeef' * 5, 'predecessor_tree': 'deadbeef' * 5, 'changed_files': ['moved_temp.go']}}
            omitted_packets = {name: {'review_contract_version': 3, 'candidate_identity': identity, 'reviewed_files': ['keep.go', 'carry.go', 'moved_temp.go'], 'findings': []} for name in 'abcdef'}
            _, _, errs = adaptive_review.inspect_angle_packets(json.dumps(omitted_packets).encode(), broken_scope)
            self.assertEqual(len(errs), 6)
            self.assertIn('successor rename', errs[0])
            with self.assertRaisesRegex(ValueError, 'successor rename'):
                validate_review_decisions({'review_contract_version': 3, 'candidate_identity': identity, 'reviewed_files': ['keep.go', 'carry.go', 'moved_temp.go'], 'findings': []}, broken_scope, [], 'PASS', require_reviewed_files=True)

    def test_additional_predecessors_union_successor_only_paths(self):
        with tempfile.TemporaryDirectory() as tmp:
            repo = Path(tmp) / 'repo'
            repo.mkdir()
            def git(*a):
                return subprocess.check_output(['git', '-c', 'user.name=T', '-c', 'user.email=t@e.invalid', '-c', 'commit.gpgsign=false', '-C', str(repo), *a], text=True).strip()
            git('init', '-b', 'main')
            (repo / 'keep.go').write_text('package p\n')
            (repo / 'first_only.go').write_text('package p\n')
            git('add', 'keep.go', 'first_only.go')
            git('commit', '-m', 'base')
            base = git('rev-parse', 'HEAD')
            (repo / 'mid_only.go').write_text('package p\nfunc midOnly() {}\n')
            git('add', 'mid_only.go')
            git('commit', '-m', 'mid')
            mid = git('rev-parse', 'HEAD')
            git('rm', 'mid_only.go')
            (repo / 'keep.go').write_text('package p\n// changed\n')
            git('add', 'keep.go')
            git('commit', '-m', 'cand')
            cand, tree = git('rev-parse', 'HEAD'), git('rev-parse', 'HEAD^{tree}')
            delta = adaptive_review.successor_delta(str(repo), base, base, cand, additional_commits=[mid])
            self.assertEqual([e['predecessor_commit'] for e in delta['additional_predecessors']], [mid])
            scope = {'project_root': str(repo), 'base_commit': base, 'candidate_commit': cand, 'candidate_tree': tree, 'changed_files': ['keep.go'], 'successor_delta': delta}
            _, extra, err = adaptive_review._resolve_successor_paths(scope)
            self.assertIsNone(err)
            self.assertEqual(extra, ['mid_only.go'])
            self.assertEqual(adaptive_review._finding_scope_trees(scope)[-1], delta['additional_predecessors'][0]['predecessor_tree'])

            import review_assignments
            run_dir = Path(tmp) / 'run'
            run_dir.mkdir()
            bp, dp, ep = run_dir / 'b.patch', run_dir / 'd.patch', run_dir / 'e.patch'
            bp.write_bytes(review_assignments._patch(str(repo), base, cand, ['keep.go']))
            dp.write_bytes(review_assignments._patch(str(repo), base, cand, ['keep.go']))
            extra_paths = delta['additional_predecessors'][0]['changed_files']
            ep.write_bytes(review_assignments._patch(str(repo), mid, cand, extra_paths))
            sha = lambda p: hashlib.sha256(p.read_bytes()).hexdigest()
            assign_preview = {
                'run_id': 'r1', 'scope_digest': 's' * 64, 'candidate_commit': cand, 'candidate_tree': tree,
                'successor_only_paths': ['mid_only.go'], 'successor_only_count': 1,
                'carry_units': {k: [] for k in 'abcdef'},
                'units': [{'path': 'keep.go', 'angle': k, 'disposition': 'fresh'} for k in 'abcdef'],
                'review_assignments': {
                    'run_id': 'r1', 'scope_digest': 's' * 64,
                    'angles': {k: {
                        'fresh_paths': ['keep.go'], 'delta_paths': delta['changed_files'], 'successor_only_paths': ['mid_only.go'],
                        'base_context_paths': [], 'delta_context_paths': [],
                        'base_diff_path': str(bp), 'base_diff_sha256': sha(bp),
                        'delta_diff_path': str(dp), 'delta_diff_sha256': sha(dp),
                        'additional_delta_diffs': [{
                            'predecessor_commit': mid,
                            'predecessor_tree': delta['additional_predecessors'][0]['predecessor_tree'],
                            'delta_paths': extra_paths, 'delta_context_paths': [],
                            'delta_diff_path': str(ep), 'delta_diff_sha256': sha(ep),
                        }],
                    } for k in 'abcdef'},
                },
            }
            review_assignments.verify_assignments(scope, assign_preview, {'run_id': 'r1', 'scope_digest': 's' * 64}, run_dir)
            tampered = json.loads(json.dumps(assign_preview))
            tampered['review_assignments']['angles']['a']['additional_delta_diffs'][0]['delta_diff_sha256'] = '0' * 64
            with self.assertRaisesRegex(ValueError, 'frozen Git objects'):
                review_assignments.verify_assignments(scope, tampered, {'run_id': 'r1', 'scope_digest': 's' * 64}, run_dir)

            pf = Path(tmp) / 'prompt.md'
            sf = Path(tmp) / 'scope.json'
            pf.write_text('review prompt')
            full_scope = {**scope, 'diff_sha256': 'd' * 64, 'repair_plan_sha256': 'p' * 64}
            sf.write_text(json.dumps(full_scope))
            cli_prompt = adaptive_review._cli_prompt(argparse.Namespace(prompt_file=str(pf), scope_file=str(sf)), full_scope, 'c' * 64)
            self.assertIn('SUCCESSOR_ONLY_PATHS:', cli_prompt)
            self.assertIn('mid_only.go', cli_prompt)

    def test_nonobject_capture_receipt_fails_validation(self):
        with tempfile.TemporaryDirectory() as tmp:
            with patch.dict(os.environ, {'REVIEW_SHARK_PROJECT_ROOT': '/outside/checkout', 'REVIEW_BASE': 'a' * 40, 'REVIEW_PREDECESSOR_COMMIT': 'b' * 40}):
                root, scope, scope_path = scope_fixture(Path(tmp))
            receipt_path = Path(tmp) / 'receipt.json'
            receipt_path.write_text('[]', encoding='utf-8')
            env = clean_review_env(tmp, REVIEW_PARENT_CAPTURE_SCOPE=str(scope_path), REVIEW_PARENT_CAPTURE_RECEIPT=str(receipt_path))
            result = subprocess.run(
                [sys.executable, str(HERE / 'adaptive_review.py'), 'validate-scope',
                 '--scope-file', str(scope_path), '--project-root', str(root), '--source-root', str(root)],
                env=env, capture_output=True, text=True,
            )
            self.assertEqual(result.returncode, 2, result.stdout + result.stderr)
            payload = json.loads(result.stdout)
            self.assertFalse(payload['valid'])
            self.assertIn('JSON object', payload['error'])

            metadata = {'verdict': 'PASS', 'runner_mode': 'canonical-six-angle'}
            with patch.dict(os.environ, env, clear=True):
                bind_err = adaptive_review.bind_scope(metadata, argparse.Namespace(scope_file=str(scope_path), base_commit=scope['base_commit'], diff_path=scope['diff_path'], project_root=str(root), source_root=str(root), shark_project_root=str(root)))
            self.assertIn('JSON object', bind_err)
            self.assertEqual(metadata['verdict'], 'INCOMPLETE')
            self.assertEqual(metadata['runner_mode'], 'incomplete')
