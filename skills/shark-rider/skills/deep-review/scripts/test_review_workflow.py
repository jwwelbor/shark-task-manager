import itertools
import json
import os
from pathlib import Path
import shutil
import subprocess
import tempfile
import unittest

from adaptive_review import valid_adversarial_output, valid_review_report

SCRIPT = Path(__file__).with_name('review_workflow.js')


class NativeWorkflowTest(unittest.TestCase):
    def test_consolidator_receives_ordered_inspections_and_observations_by_angle(self):
        paths = ['retired.txt', 'source', 'tests']
        identity = {'commit': 'commit', 'tree': 'tree', 'diff_sha256': 'digest'}
        packets = {}
        for label, order in zip('abcdef', itertools.permutations(paths)):
            packets[label] = {
                'review_contract_version': 2, 'candidate_identity': identity, 'reviewed_files': order,
                'findings': [{'file': 'source', 'line': 1, 'severity': 'blocker',
                              'rule': 'CORRECTNESS', 'summary': 'wrong total',
                              'diagnosis': 'returned 1', 'impact': 'consumer gets the wrong total', 'evidence': f'operation {label}'}],
            }
        harness = r'''
const fs = require('fs');
const source = fs.readFileSync(process.argv[1], 'utf8');
const run = new (Object.getPrototypeOf(async function(){}).constructor)(
    'args', 'phase', 'parallel', 'agent', 'log', source.slice(source.indexOf('// ─── Args')));
const input = JSON.parse(fs.readFileSync(0, 'utf8'));
const calls = [];
const agent = async (prompt, options) => {
    calls.push({prompt, options});
    if (options.label !== 'consolidator') return input.packets[options.label[0].toLowerCase()];
    return {report: 'Scope: all three changed files inspected. Findings: 0 defects found after checking all callers. VERDICT: PASS',
            decisions: {review_contract_version: 2, candidate_identity: input.packets.a.candidate_identity, findings: []}};
};
run(input.args, ()=>{}, tasks => Promise.all(tasks.map(task => task())), agent, ()=>{})
    .then(result => process.stdout.write(JSON.stringify({calls, result})));
'''
        def exercise(angles, **options):
            args = dict(diff_path='diff', skill_dir='skill', candidate_commit='commit',
                        candidate_tree='tree', diff_sha256='digest', changed_files=paths, **options)
            result = subprocess.run(['node', '-e', harness, str(SCRIPT)],
                                    input=json.dumps({'args': args, 'packets': angles}),
                                    capture_output=True, text=True, check=True)
            return json.loads(result.stdout)

        observed = exercise(packets, effort='medium')
        calls = observed['calls']
        self.assertEqual([call['options']['effort'] for call in calls], ['medium'] * 7)
        prompt = calls[-1]['prompt']
        marker = '- ANGLE_RESULTS:'
        with self.subTest(handoff='labeled specialist results'):
            self.assertIn(marker, prompt)
            delivered, _ = json.JSONDecoder().raw_decode(prompt.split(marker, 1)[1].lstrip())
            self.assertEqual(delivered, json.loads(json.dumps(packets)))
        clean = {label: dict(packet, findings=[]) for label, packet in packets.items()}
        observed = exercise(clean)
        self.assertEqual(len(observed['calls']), 7)
        self.assertTrue(all('effort' not in call['options'] for call in observed['calls']))
        with self.subTest(handoff='consolidation schema'):
            schema = observed['calls'][-1]['options']['schema']['properties']['decisions']
            self.assertNotIn('reviewed_files', schema['required'])
            self.assertEqual(schema['properties']['reviewed_files'], {'type': 'array', 'items': {'type': 'string'}})
        with self.subTest(handoff='six angle declarations suffice'):
            self.assertEqual(observed['result']['runner_mode'], 'canonical-six-angle')
            self.assertTrue(observed['result']['consolidator_completed'])
        for path in paths:
            with self.subTest(missing=path):
                incomplete = dict(clean, b=dict(clean['b'], reviewed_files=[p for p in paths if p != path]))
                observed = exercise(incomplete)
                self.assertEqual(len(observed['calls']), 6)
                result = observed['result']
                self.assertEqual(result['runner_mode'], 'incomplete')
                self.assertEqual(result['specialists_completed'], 5)
                self.assertFalse(result['consolidator_completed'])
                self.assertIn('angle b', result['report'].lower())
                self.assertIn(path, result['report'])

    def test_optional_consolidator_manifest_preserves_literal_git_names(self):
        with tempfile.TemporaryDirectory() as tmp:
            root = Path(tmp)
            def git(*args):
                return subprocess.check_output(['git', '-c', 'user.name=Test', '-c',
                    'user.email=test@example.invalid', '-c', 'commit.gpgsign=false', *args], cwd=root)
            git('init', '-q')
            git('commit', '--allow-empty', '-qm', 'base')
            (root / 'ordinary').write_text('supplement')
            git('add', '--', 'ordinary')
            git('commit', '-qm', 'tracked supplement')
            (root / ' ').write_text('changed')
            git('add', '--', ' ')
            git('commit', '-qm', 'candidate')
            names = git('diff', '--name-only', '-z', 'HEAD^', 'HEAD')
            self.assertEqual(names, b' \0')
            paths = names.decode().split('\0')[:-1]
            args = {'changed_files': paths, 'candidate_commit': git('rev-parse', 'HEAD').decode().strip(),
                    'candidate_tree': git('rev-parse', 'HEAD^{tree}').decode().strip(),
                    'diff_path': 'diff', 'diff_sha256': 'digest', 'skill_dir': str(SCRIPT.parent.parent)}
            harness = r'''
const fs = require('fs');
const src = fs.readFileSync(process.argv[1], 'utf8');
const run = new (Object.getPrototypeOf(async function() {}).constructor)(
    'args', 'phase', 'parallel', 'agent', 'log', src.slice(src.indexOf('// ─── Args')));
const {args, optional, bFiles} = JSON.parse(fs.readFileSync(0, 'utf8'));
const identity = {commit: args.candidate_commit, tree: args.candidate_tree, diff_sha256: args.diff_sha256};
const calls = [];
const agent = async (_, options) => {
    calls.push(options.label);
    if (options.label === 'consolidator') {
        return {report: 'Scope: the frozen single-space path was inspected. Findings: 0 defects found in its changed content. Verdict: PASS',
                decisions: {review_contract_version: 2, candidate_identity: identity, findings: [], ...optional}};
    }
    return {review_contract_version: 2, candidate_identity: identity, findings: [],
            reviewed_files: options.label.startsWith('B:') ? bFiles : args.changed_files};
};
run(args, () => {}, tasks => Promise.all(tasks.map(task => task())), agent, () => {})
    .then(result => process.stdout.write(JSON.stringify({calls, result})));
'''
            def check(optional, complete=True, missing_b=False):
                trial = {'args': args, 'optional': optional, 'bFiles': ['ordinary'] if missing_b else paths}
                output = json.loads(subprocess.check_output(['node', '-e', harness, str(SCRIPT)],
                                    input=json.dumps(trial), text=True))
                result = output['result']
                self.assertEqual(len(output['calls']), 6 if missing_b else 7)
                self.assertEqual(output['calls'].count('consolidator'), 0 if missing_b else 1)
                self.assertEqual(result['specialists_completed'], 5 if missing_b else 6)
                self.assertEqual(result['consolidator_completed'], complete)
                self.assertEqual(result['runner_mode'], 'canonical-six-angle' if complete else 'incomplete')
                if complete:
                    self.assertIn('Verdict: PASS', result['report'])
                    self.assertEqual({k: v for k, v in result['decisions'].items() if k == 'reviewed_files'}, optional)
                else:
                    self.assertIn('INCOMPLETE', result['report'])
                if not complete:
                    self.assertIn('angle b' if missing_b else 'consolidator', result['report'].lower())
                    if missing_b or optional.get('reviewed_files') in ([], ['wrong']):
                        self.assertIn('" "', result['report'])

            check({})
            check({'reviewed_files': [' ']})
            check({'reviewed_files': [' ', 'ordinary']})
            check({'reviewed_files': ['ordinary', ' ']})
            for value in ([], ['wrong'], None, [' ', None], [' ', '../unsafe']):
                with self.subTest(consolidator_paths=value):
                    check({'reviewed_files': value}, complete=False)
            check({'reviewed_files': [' ']}, complete=False, missing_b=True)
            check({'reviewed_files': [' ']})

    def test_missing_result_vector_is_unknown_not_zero_specialists(self):
        """B085/5272: a dispatch with no result vector differs from six replies that were all null."""
        harness = r'''
const fs = require('fs');
const src = fs.readFileSync(process.argv[1], 'utf8');
const AsyncFunction = Object.getPrototypeOf(async function(){}).constructor;
const run = new AsyncFunction('args', 'phase', 'parallel', 'agent', 'log', src.slice(src.indexOf('// ─── Args')));
const mode = process.argv[2];
const parallel = async () => mode === 'undefined' ? undefined : mode === 'null' ? null : mode === 'object' ? {} : mode === 'string' ? 'x' : mode === 'throw' ? (() => { throw Error('dispatch down') })() : Array(6).fill(null);
let calls = 0;
const agent = async () => { calls++; throw Error('must not consolidate') };
run({diff_path:'d', skill_dir:'s', candidate_commit:'c', candidate_tree:'t', diff_sha256:'h', changed_files:['f']}, () => {}, parallel, agent, () => {})
  .then(report => process.stdout.write(JSON.stringify({report, calls}))).catch(e => { console.error(e); process.exit(1); });
'''
        for mode, expected in [('undefined', 'unknown'), ('null', 'unknown'), ('object', 'unknown'), ('string', 'unknown'),
                               ('throw', 'unknown'), ('six-null', 0)]:
            with self.subTest(mode=mode):
                proc = subprocess.run(['node', '-e', harness, str(SCRIPT), mode], capture_output=True, text=True, check=True)
                observed = json.loads(proc.stdout)
                result = observed['report']
                self.assertEqual(observed['calls'], 0)
                self.assertEqual(result['runner_mode'], 'incomplete')
                self.assertEqual(result['specialists_completed'], expected)
                self.assertFalse(result['consolidator_completed'])
                self.assertTrue(result['report'].startswith('INCOMPLETE'))

    def test_partial_and_malformed_results_never_reach_consolidator(self):
        harness = r'''
const fs = require('fs');
const src = fs.readFileSync(process.argv[1], 'utf8');
const body = src.slice(src.indexOf('// ─── Args'));
const AsyncFunction = Object.getPrototypeOf(async function(){}).constructor;
const run = new AsyncFunction('args', 'phase', 'parallel', 'agent', 'log', body);
let calls = 0;
const trace = [];
const mode = process.argv[2];
const angle = {review_contract_version:2, candidate_identity:{commit:'abc',tree:'tree',diff_sha256:'hash',repair_plan_sha256:'a'.repeat(64)}, findings: [], reviewed_files: ['file']};
const parallel = async funcs => mode.startsWith('context') ? Promise.all(funcs.map(f => f())) : mode === 'missing' ? [angle, angle, null, angle, angle, angle] :
  mode === 'malformed' ? [angle, angle, {}, angle, angle, angle] :
  mode === 'empty' ? [angle, angle, {...angle, reviewed_files: []}, angle, angle, angle] :
  mode === 'partial_one_angle' ? [angle, angle, {...angle, reviewed_files: ['file'], findings:[{file:'second', line:1, severity:'blocker', rule:'RISK', summary:'omitted file finding', diagnosis:'named by finding but not inspected'}]}, angle, angle, angle] :
  mode === 'identity' ? [angle, angle, {...angle, candidate_identity: {...angle.candidate_identity, tree:'wrong'}}, angle, angle, angle] :
  ['blocker','open','refuted','fail_missing','fail_open'].includes(mode) ? [{...angle, findings:[{file:'file', line:1, severity:'blocker', rule:'RISK', summary:'bad', diagnosis:'broken', impact:'wrong total delivered', evidence:'adding 7 and 3 returned 7'}]}, angle, angle, angle, angle, angle] : Array(6).fill(angle);
const agent = async (prompt, options) => {
  calls++;
  trace.push([options.label, options.effort ?? null]);
  if (mode === 'context_invalid' && options.label.startsWith('B:')) return {};
  if (mode.startsWith('context') && options.label !== 'consolidator') {
    if (!prompt.includes('plan-id') || !prompt.includes('research-id') || !prompt.includes('CANDIDATE_TREE: tree')) throw Error('missing context');
    return angle;
  }
  if (mode === 'context' && (!prompt.includes('plan-id') || !prompt.includes('CANDIDATE_TREE: tree'))) throw Error('missing consolidation context');
  if (mode === 'consolidator_error') throw Error('failed consolidation');
  const report = mode.startsWith('detail_') ? ('CURRENT_REVIEW_STATUS: COMPLETE\nScope: all files. Findings: validation issue retained. VERDICT: PASS-WITH-TRIAGE\nFINDING_DETAIL: INCOMPLETE VALIDATION | F-1 | non-blocker | triage' + (mode === 'detail_multi' ? '\nHISTORICAL_REVIEW_STATUS: DID_NOT_FINISH\nFINDING_DETAIL: INCOMPLETE PRODUCT BEHAVIOR | F-2 | non-blocker | triage' : '')) : mode === 'fixture' ? process.argv[3] : mode === 'short' ? 'VERDICT: PASS' : mode === 'conflict' ? 'Scope and coverage: all files and callers inspected. Findings: conflicting report. VERDICT: PASS then VERDICT: FAIL' : mode.startsWith('fail_') ? 'Reviewed scope: all candidate files. Findings: a blocking defect requires repair. **Verdict:** FAIL' : 'Reviewed scope: all candidate files. Findings: none. Detailed checks establish complete coverage. **Verdict:** PASS';
  const findings = mode.startsWith('detail_') ? [{finding_id:mode === 'detail_unrelated' ? 'F-2' : 'F-1', file:'file', line:1, severity:'non-blocker', rule:'RISK', summary:'validation issue', diagnosis:'missing input check', impact:'invalid input accepted', evidence:'empty input returned success', disposition:mode === 'detail_case' ? 'Triage' : 'triage', reason:'tracked'}, ...(mode === 'detail_multi' ? [{finding_id:'F-2', file:'file', line:2, severity:'non-blocker', rule:'LOGGING', summary:'no diagnostic', diagnosis:'no log on denial', impact:'operator cannot identify the denied input', evidence:'empty log after denial', disposition:'triage', reason:'tracked'}] : [])] : ['open','refuted','fail_open'].includes(mode) ? [{file:'file', line:1, severity:'blocker', rule:'RISK', summary:'bad', diagnosis:'broken', impact:'wrong total delivered', evidence:'adding 7 and 3 returned 7', disposition:mode === 'fail_open' ? 'open' : mode, reason:'evidence'}] : [];
  return {report, decisions:{review_contract_version:2, candidate_identity:angle.candidate_identity, findings}};
};
run({effort: mode === 'context_max' ? 'max' : undefined, diff_path:'/tmp/diff', skill_dir:'/tmp/skill', candidate_commit:'abc', candidate_tree:'tree', diff_sha256:'hash', repair_plan_sha256:'a'.repeat(64), entity_type:'bug', repair_context:{plan:'plan-id', plan_revision:'sha256:'+'a'.repeat(64), research:'research-id', coverage:'coverage-id', prior_findings:[]}, changed_files:['file']}, () => {}, parallel, agent, () => {})
  .then(report => process.stdout.write(JSON.stringify({report, calls, trace}))).catch(e => { console.error(e); process.exit(1); });
'''
        for mode, effort in [('context', None), ('context_max', 'max'), ('context_invalid', None)]:
            with self.subTest(native_handoff=mode):
                proc = subprocess.run(['node', '-e', harness, str(SCRIPT), mode],
                                      capture_output=True, text=True, check=True)
                result = json.loads(proc.stdout)
                trace = result['trace']
                self.assertEqual([label.split(':')[0] for label, _ in trace[:6]], list('ABCDEF'))
                self.assertEqual([value for _, value in trace], [effort] * len(trace))
                if mode == 'context_invalid':
                    self.assertEqual(len(trace), 6)
                    self.assertEqual(result['report']['runner_mode'], 'incomplete')
                    self.assertEqual(result['report']['specialists_completed'], 5)
                    self.assertFalse(result['report']['consolidator_completed'])
                else:
                    self.assertEqual(trace[6:], [['consolidator', effort]])
                    self.assertEqual(result['report']['runner_mode'], 'canonical-six-angle')
        fixtures = json.loads((SCRIPT.parent / 'testdata' / 'report_bodies.json').read_text())
        for fixture in fixtures:
            with self.subTest(report_fixture=fixture['name']):
                proc = subprocess.run(['node', '-e', harness, str(SCRIPT), 'fixture', fixture['body']], capture_output=True, text=True, check=True)
                result = json.loads(proc.stdout)['report']
                self.assertEqual(result['runner_mode'] == 'canonical-six-angle', fixture['valid'])
                self.assertEqual(valid_review_report(fixture['body'], 'PASS'), fixture['valid'])
                self.assertEqual(valid_adversarial_output(fixture['body']), fixture['valid'])
        for mode, expected in [('detail_match', 'canonical-six-angle'), ('detail_unrelated', 'incomplete'), ('detail_case', 'incomplete'), ('detail_multi', 'canonical-six-angle')]:
            with self.subTest(mode=mode):
                proc = subprocess.run(['node', '-e', harness, str(SCRIPT), mode], capture_output=True, text=True, check=True)
                self.assertEqual(json.loads(proc.stdout)['report']['runner_mode'], expected)
        for mode in ('missing', 'malformed', 'empty', 'partial_one_angle', 'identity', 'short', 'blocker', 'open', 'conflict', 'consolidator_error', 'refuted', 'complete', 'context', 'fail_missing', 'fail_open'):
            with self.subTest(mode=mode):
                proc = subprocess.run(['node', '-e', harness, str(SCRIPT), mode], capture_output=True, text=True, check=True)
                result = json.loads(proc.stdout)
                if mode in ('complete', 'context', 'refuted', 'fail_open'):
                    self.assertIn('Verdict:** FAIL' if mode == 'fail_open' else 'Verdict:** PASS', result['report']['report'])
                    self.assertEqual(len(result['report']['angle_results']), 6)
                    self.assertEqual(result['calls'], 7 if mode == 'context' else 1)
                else:
                    self.assertIn('INCOMPLETE', result['report']['report'])
                    self.assertEqual(result['calls'], 1 if mode in ('short', 'blocker', 'open', 'conflict', 'consolidator_error', 'fail_missing') else 0)
                    if mode == 'consolidator_error':
                        self.assertEqual(len(result['report']['angle_results']), 6)


class NativeCarriedCreditTest(unittest.TestCase):
    HARNESS = r'''
const fs = require('fs');
const src = fs.readFileSync(process.argv[1], 'utf8');
const body = src.slice(src.indexOf('// ─── Args'));
const AsyncFunction = Object.getPrototypeOf(async function(){}).constructor;
const run = new AsyncFunction('args', 'phase', 'parallel', 'agent', 'log', body);
const spec = JSON.parse(process.argv[2]);
const identity = {commit:'abc', tree:'tree', diff_sha256:'hash', repair_plan_sha256:'a'.repeat(64)};
const parallel = async funcs => Array.from('abcdef', label => ({review_contract_version: 2, candidate_identity: identity, findings: [], ...spec.angle, ...(spec.angle_by_label?.[label] || {})}));
const agent = async () => ({report: 'Reviewed scope: all candidate files. Findings: none. Detailed checks establish complete coverage. **Verdict:** PASS', decisions: {review_contract_version: 2, candidate_identity: identity, findings: []}});
const args = {diff_path:'/tmp/diff', skill_dir:'/tmp/skill', candidate_commit:'abc', candidate_tree:'tree', diff_sha256:'hash', repair_plan_sha256:'a'.repeat(64), entity_type:'bug',
  repair_context:{plan:'p', plan_revision:'sha256:'+'a'.repeat(64), research:'r', coverage:'c', prior_findings:[]}, changed_files: spec.changed_files, ...spec.extra};
run(args, () => {}, parallel, agent, () => {}).then(report => process.stdout.write(JSON.stringify(report))).catch(e => { console.error(e); process.exit(1); });
'''
    MESSAGES = {
        "cross_file": "fresh cross-file", "closed_inputs": "closed input list", "version": "credit version",
        "identity": "predecessor identity", "path": "changed since the predecessor", "input": "declared input",
        "duplicate": "duplicated", "overlap": "both fresh and carried", "missing": "missing required paths|incomplete reviewed_files coverage",
    }

    def run_workflow(self, spec):
        proc = subprocess.run(['node', '-e', self.HARNESS, str(SCRIPT), json.dumps(spec)], capture_output=True, text=True, check=True)
        return json.loads(proc.stdout)

    def test_shared_credit_cases_at_native_dispatch(self):
        doc = json.loads((SCRIPT.parent / 'testdata' / 'credit_cases.json').read_text())
        for case in doc['cases']:
            with self.subTest(case=case['name']):
                report = self.run_workflow({'angle': case['angle'], 'changed_files': doc['changed_files'], 'extra': {'successor_delta': doc['successor_delta']}})
                if case['error_key'] is None:
                    self.assertEqual(report['runner_mode'], 'canonical-six-angle')
                else:
                    self.assertEqual(report['runner_mode'], 'incomplete')
                    self.assertRegex(report['report'], self.MESSAGES[case['error_key']])

    def test_tc005_malformed_angle_still_reports_every_path_gap(self):
        every = 'missing required paths ["a.go","b.go"]'
        cases = {
            'omitted list': ({'reviewed_files': None}, ['missing reviewed_files declaration', every]),
            'invalid path': ({'reviewed_files': ['../x', 'a.go']}, ['invalid reviewed path', 'missing required paths ["b.go"]']),
            'version': ({'review_contract_version': 9, 'reviewed_files': ['a.go']}, ['unsupported review contract version', 'missing required paths ["b.go"]']),
            'identity': ({'candidate_identity': None, 'reviewed_files': ['a.go']}, ['incorrect candidate identity', 'missing required paths ["b.go"]']),
            'findings': ({'findings': None, 'reviewed_files': ['a.go']}, ['malformed findings', 'missing required paths ["b.go"]']),
            'carried without delta': ({'carried_units': [{}], 'reviewed_files': ['a.go']}, ['captured successor delta', 'missing required paths ["b.go"]']),
            'bad carried unit': ({'carried_units': [{'path': 'b.go'}], 'reviewed_files': None}, ['missing reviewed_files declaration', every]),
        }
        for name, (broken, expected) in cases.items():
            with self.subTest(case=name):
                report = self.run_workflow({'angle': {'reviewed_files': ['a.go', 'b.go']}, 'changed_files': ['a.go', 'b.go'],
                                            'angle_by_label': {'a': broken}, 'extra': {}})
                self.assertEqual(report['runner_mode'], 'incomplete')
                for message in expected:
                    self.assertIn(message, report['report'])

    def test_parent_preview_attaches_only_each_angles_units(self):
        doc = json.loads((SCRIPT.parent / 'testdata' / 'credit_cases.json').read_text())
        unit = doc['cases'][0]['angle']['carried_units'][0]
        preview = {'run_id': 'run', 'scope_digest': 'scope', 'candidate_commit': 'abc', 'candidate_tree': 'tree', 'carry_units': {'a': [unit]}}
        assignments = {'run_id': 'run', 'scope_digest': 'scope', 'angles': {
            label: {'fresh_paths': ['leaf-b.md'] if label == 'a' else doc['changed_files'],
                    'delta_paths': doc['successor_delta']['changed_files'], 'base_diff_path': f'/tmp/{label}.patch',
                    'base_context_paths': [], 'delta_context_paths': [],
                    'base_diff_sha256': 'a' * 64, 'delta_diff_path': f'/tmp/{label}-delta.patch', 'delta_diff_sha256': 'b' * 64}
            for label in 'abcdef'}}
        spec = {'angle': {'reviewed_files': ['leaf-b.md'], 'cross_file_fresh': True}, 'changed_files': doc['changed_files'],
                'angle_by_label': {label: {'reviewed_files': doc['changed_files']} for label in 'bcdef'},
                'extra': {'successor_delta': doc['successor_delta'], 'review_preview': preview, 'review_assignments': assignments, 'capture_binding': {'run_id': 'run', 'scope_digest': 'scope'}}}
        result = self.run_workflow(spec)
        self.assertEqual(result['runner_mode'], 'canonical-six-angle')
        self.assertEqual(result['angle_results']['a']['carried_units'], [unit])
        self.assertNotIn('carried_units', result['angle_results']['b'])

    def test_dispatcher_attaches_parent_carry_plan(self):
        doc = json.loads((SCRIPT.parent / 'testdata' / 'credit_cases.json').read_text())
        unit = doc['cases'][0]['angle']['carried_units'][0]
        spec = {'angle': {'reviewed_files': ['leaf-b.md'], 'cross_file_fresh': True}, 'changed_files': doc['changed_files'],
                'extra': {'successor_delta': doc['successor_delta'], 'carry_units': [unit]}}
        self.assertEqual(self.run_workflow(spec)['runner_mode'], 'canonical-six-angle')
        del spec['extra']['successor_delta']
        report = self.run_workflow(spec)
        self.assertEqual(report['runner_mode'], 'incomplete')
        self.assertIn('captured successor delta', report['report'])

    def test_invalid_parent_preview_falls_back_to_fresh(self):
        doc = json.loads((SCRIPT.parent / 'testdata' / 'credit_cases.json').read_text())
        unit = doc['cases'][0]['angle']['carried_units'][0]
        for preview in (None, {'candidate_commit': 'other', 'candidate_tree': 'tree', 'carry_units': {'a': [unit]}},
                        {'candidate_commit': 'abc', 'candidate_tree': 'tree', 'carry_units': {'a': 'invalid'}},
                        {'candidate_commit': 'abc', 'candidate_tree': 'tree', 'carry_units': {'a': [None]}},
                        {'candidate_commit': 'abc', 'candidate_tree': 'tree', 'carry_units': {'a': [{}]}},
                        {'candidate_commit': 'abc', 'candidate_tree': 'tree', 'carry_units': {'a': [{'path': '../escape'}]}}):
            spec = {'angle': {'reviewed_files': doc['changed_files']}, 'changed_files': doc['changed_files'],
                    'extra': {'successor_delta': doc['successor_delta'], 'review_preview': preview,
                              'review_preview_required': True, 'carry_units': [unit]}}
            result = self.run_workflow(spec)
            self.assertEqual(result['runner_mode'], 'canonical-six-angle')
            for angle in 'abcdef':
                self.assertNotIn('carried_units', result['angle_results'][angle])


class NativeConsolidationDiscoveryTest(unittest.TestCase):
    """B02: a site first found by the consolidator is inspected by its responsible angle."""

    HARNESS = r'''
const fs = require('fs');
const src = fs.readFileSync(process.argv[1], 'utf8');
const body = src.slice(src.indexOf('// ─── Args'));
const AsyncFunction = Object.getPrototypeOf(async function(){}).constructor;
const run = new AsyncFunction('args', 'phase', 'parallel', 'agent', 'log', body);
const mode = process.argv[2];
const identity = {commit:'abc', tree:'tree', diff_sha256:'hash', repair_plan_sha256:'a'.repeat(64)};
const angle = {review_contract_version: 2, candidate_identity: identity, findings: [], reviewed_files: ['file']};
const site = {file:'internal/foo.go', start_line:10, end_line:12};
const found = 'callback skips registration in the error branch';
const report = 'Reviewed scope: all candidate files. Findings: none. Detailed checks establish complete coverage. **Verdict:** PASS';
const calls = [];
const parallel = async () => Array(6).fill(angle);
const agent = async (prompt, options) => {
  calls.push({label: options.label, prompt});
  if (options.label === 'consolidator') return {report, decisions: {review_contract_version: 2, candidate_identity: identity, findings: [], discoveries: [{angle:'a', ...site, observation: found}]}};
  if (options.label.includes('site follow-up')) {
    if (mode === 'withheld') throw Error('no reply');
    const range = mode === 'neighbor' ? {start_line: 20, end_line: 22} : {};
    return {candidate_identity: identity, site_inspection: {...site, ...range, observation: 'concrete callback is never registered when parse fails'}};
  }
  const observation = mode === 'substituted' ? 'a different plausible observation' : mode === 'removed' ? '' : 'concrete callback is never registered when parse fails';
  const discoveries = mode === 'dropped' ? [] : [{angle:'a', ...site, observation}];
  return {report, decisions: {review_contract_version: 2, candidate_identity: identity, findings: [], discoveries}};
};
run({diff_path:'/tmp/diff', skill_dir:'/tmp/skill', candidate_commit:'abc', candidate_tree:'tree', diff_sha256:'hash', repair_plan_sha256:'a'.repeat(64), entity_type:'bug', effort:'high',
  repair_context:{plan:'plan-id', plan_revision:'sha256:'+'a'.repeat(64), research:'r', coverage:'c', prior_findings:[]}, changed_files:['file']}, () => {}, parallel, agent, () => {})
  .then(result => process.stdout.write(JSON.stringify({result, calls}))).catch(e => { console.error(e); process.exit(1); });
'''

    def run_mode(self, mode):
        proc = subprocess.run(['node', '-e', self.HARNESS, str(SCRIPT), mode], capture_output=True, text=True, check=True)
        return json.loads(proc.stdout)

    def test_fresh_responsible_angle_inspection_precedes_second_consolidation(self):
        out = self.run_mode('ok')
        result, calls = out['result'], out['calls']
        self.assertEqual(result['runner_mode'], 'canonical-six-angle')
        self.assertTrue(result['consolidator_completed'])
        self.assertEqual([c['label'].split(':')[0] for c in calls], ['consolidator', 'A', 'consolidator (reconsolidation)'])
        follow_up = calls[1]['prompt']
        for needle in ('ASSIGNED_ANGLE: a', 'CANDIDATE_TREE: tree', 'PATH: internal/foo.go', 'lines 10-12', 'plan-id'):
            self.assertIn(needle, follow_up)
        self.assertIn('concrete callback is never registered', calls[2]['prompt'])
        inspections = result['angle_results']['a']['site_inspections']
        self.assertEqual(inspections[0]['responder_angle'], 'a')
        self.assertEqual(inspections[0]['tree'], 'tree')
        self.assertEqual(len(result['angle_results']), 6)
        self.assertNotIn('site_inspections', result['angle_results']['e'])

    def test_each_defect_is_incomplete_and_keeps_the_discovery_and_six_specialists(self):
        for mode, text in (('withheld', 'follow-up failed'), ('neighbor', 'did not inspect internal/foo.go:10-12'),
                           ('substituted', 'did not account'), ('removed', 'did not account'), ('dropped', 'did not account')):
            with self.subTest(mode=mode):
                result = self.run_mode(mode)['result']
                self.assertEqual(result['runner_mode'], 'incomplete')
                self.assertFalse(result['consolidator_completed'])
                self.assertIn(text, result['report'])
                self.assertEqual(result['specialists_completed'], 6)
                self.assertEqual(result['discoveries'][0]['file'], 'internal/foo.go')
                self.assertEqual(len(result['angle_results']), 6)

class TC003NativeScopeTest(unittest.TestCase):
    def test_v3_packets_and_v2_carry_reach_consolidation(self):
        harness = r'''
const fs = require('fs');
const src = fs.readFileSync(process.argv[1], 'utf8');
const run = new (Object.getPrototypeOf(async function(){}).constructor)('args','phase','parallel','agent','log',src.slice(src.indexOf('// ─── Args')));
const plan = 'a'.repeat(64), identity = {commit:'c',tree:'t',diff_sha256:'d',repair_plan_sha256:plan};
const unit = {version:2,path:'a.go',obligation:'file_local',inputs:[],dynamic_lookup:false,predecessor_commit:'p',predecessor_run_id:'r',predecessor_operation_digest:'b'.repeat(64)};
const args = {diff_path:'d',skill_dir:'s',candidate_commit:'c',candidate_tree:'t',diff_sha256:'d',repair_plan_sha256:plan,changed_files:['a.go','b.go'],entity_type:'bug',repair_context:{plan:'p',plan_revision:'sha256:'+plan,research:'r',coverage:'c',prior_findings:[]},carry_units:[unit],successor_delta:{predecessor_commit:'p',changed_files:['b.go']}};
const agent = async (_,opt) => opt.label === 'consolidator' ? {report:'Scope: all changed files and callers inspected. Findings: none after careful review. VERDICT: PASS',decisions:{review_contract_version:3,candidate_identity:identity,findings:[]}} : {review_contract_version:3,candidate_identity:identity,reviewed_files:['b.go'],cross_file_fresh:true,findings:[]};
run(args,()=>{},tasks=>Promise.all(tasks.map(f=>f())),agent,()=>{}).then(x=>process.stdout.write(JSON.stringify(x)));
'''
        result = json.loads(subprocess.check_output(['node', '-e', harness, str(SCRIPT)], text=True))
        self.assertEqual(result['runner_mode'], 'canonical-six-angle')
        self.assertTrue(result['consolidator_completed'])

    def test_v3_finding_scope_and_mixed_versions_fail_closed(self):
        harness = r'''
const fs = require('fs'), cp = require('child_process'), path = require('path');
const src = fs.readFileSync(process.argv[1], 'utf8');
const run = new (Object.getPrototypeOf(async function(){}).constructor)('args','phase','parallel','agent','log',src.slice(src.indexOf('// ─── Args')));
const mode=process.argv[2], repo=process.argv[3], plan='a'.repeat(64);
const git = (...a) => cp.execFileSync('git', ['-c','user.name=T','-c','user.email=t@e.invalid','-c','commit.gpgsign=false','-C',repo,...a], {encoding:'utf8'}).trim();
const base=git('rev-parse','main'), pred=git('rev-parse','pred'), commit=git('rev-parse','HEAD'), tree=git('rev-parse','HEAD^{tree}');
const identity={commit,tree,diff_sha256:'d',repair_plan_sha256:plan};
const args={diff_path:'d',skill_dir:'s',project_root:repo,base_commit:base,candidate_commit:commit,candidate_tree:tree,diff_sha256:'d',repair_plan_sha256:plan,changed_files:['a.go'],entity_type:'bug',successor_delta:{predecessor_commit:pred,changed_files:['a.go']},repair_context:{plan:'p',plan_revision:'sha256:'+plan,research:'r',coverage:'c',prior_findings:[]}};
const scopeByMode = {
  'valid': {file:'a.go', related:['lib.go']},
  'deleted-base': {file:'removed.go', related:['lib.go']},
  'deleted-pred': {file:'temp.go', related:['a.go']},
  'unknown-primary': {file:'unresolved-review-path.go', related:[]},
  'unknown-related': {file:'a.go', related:['unresolved-review-path.go']},
};
const sel = scopeByMode[mode] || scopeByMode['valid'];
const finding={file:sel.file,line:1,severity:'blocker',rule:'BUG',summary:'bad',diagnosis:'wrong',impact:'bad',evidence:'observed',related_files:sel.related};
const agent=async (_,opt)=>{
 if(opt.label==='consolidator') return {report:'Scope: all changed files and their callers inspected. Findings: a confirmed defect remains. VERDICT: FAIL',decisions:{review_contract_version:mode==='mixed-decision'?2:3,candidate_identity:identity,findings:[{...finding,related_files:mode==='mismatch'?[]:sel.related,origin:'a',finding_id:'F-1',disposition:'open',reason:'confirmed'}]}};
 const label=opt.label[0].toLowerCase(), item={...finding}; if(mode==='missing') delete item.related_files;
 return {review_contract_version:mode==='mixed-angle' && label==='b'?2:3,candidate_identity:identity,reviewed_files:['a.go'],findings:label==='a'?[item]:[]};
};
run(args,()=>{},tasks=>Promise.all(tasks.map(f=>f())),agent,()=>{}).then(x=>process.stdout.write(JSON.stringify(x)));
'''
        with tempfile.TemporaryDirectory() as tmp:
            repo = Path(tmp) / 'repo'
            repo.mkdir()
            def git(*a):
                return subprocess.check_output(['git', '-c', 'user.name=T', '-c', 'user.email=t@e.invalid', '-c', 'commit.gpgsign=false', '-C', str(repo), *a], text=True).strip()
            git('init', '-b', 'main')
            (repo / 'lib.go').write_text('package p\n')
            (repo / 'removed.go').write_text('package p\n// removed base file\nfunc removed() {}\n')
            git('add', 'lib.go', 'removed.go')
            git('commit', '-m', 'base')
            git('branch', 'pred')
            git('checkout', '-q', 'pred')
            (repo / 'temp.go').write_text('package p\n// pred temp file\nfunc temp() {}\n')
            git('add', 'temp.go')
            git('commit', '-m', 'pred')
            git('checkout', '-q', '-b', 'candidate')
            git('rm', '-q', 'removed.go', 'temp.go')
            (repo / 'a.go').write_text('package p\n')
            git('add', 'a.go')
            git('commit', '-m', 'candidate')
            def run(mode):
                return json.loads(subprocess.check_output(['node', '-e', harness, str(SCRIPT), mode, str(repo)], text=True))
            for mode in ('valid', 'deleted-base', 'deleted-pred'):
                with self.subTest(mode=mode):
                    self.assertEqual(run(mode)['runner_mode'], 'canonical-six-angle')
            for mode in ('mismatch', 'missing', 'mixed-angle', 'mixed-decision', 'unknown-primary', 'unknown-related'):
                with self.subTest(mode=mode):
                    self.assertEqual(run(mode)['runner_mode'], 'incomplete')

    def test_native_git_deadline_diagnostics_unavailable_and_cache(self):
        harness = r'''
const fs = require('fs'), cp = require('child_process');
const src = fs.readFileSync(process.argv[1], 'utf8');
const run = new (Object.getPrototypeOf(async function(){}).constructor)('args','phase','parallel','agent','log',src.slice(src.indexOf('// ─── Args')));
const repo = process.argv[2], unavailable = process.argv[3] === 'unavailable', empty = process.argv[4] === 'empty', plan = 'a'.repeat(64);
const git = (...a) => cp.execFileSync('git', ['-c','user.name=T','-c','user.email=t@e.invalid','-c','commit.gpgsign=false','-C',repo,...a], {encoding:'utf8'}).trim();
const base=git('rev-parse','main'), commit=git('rev-parse','HEAD'), tree=git('rev-parse','HEAD^{tree}');
const identity={commit,tree,diff_sha256:'d',repair_plan_sha256:plan};
const args={diff_path:'d',skill_dir:'s',project_root:repo,base_commit:base,candidate_commit:commit,candidate_tree:tree,diff_sha256:'d',repair_plan_sha256:plan,changed_files:['a.go'],entity_type:'bug',git_runner_unavailable:unavailable,repair_context:{plan:'p',plan_revision:'sha256:'+plan,research:'r',coverage:'c',prior_findings:[]}};
const finding={file:'a.go',line:1,severity:'blocker',rule:'BUG',summary:'bad',diagnosis:'wrong',impact:'bad',evidence:'observed',related_files:['lib.go']};
const agent=async (_,opt)=>{
 if(opt.label==='consolidator') return {report:'Scope: all changed files and their callers inspected. Findings: reviewed cleanly. VERDICT: '+(empty?'PASS':'FAIL'),decisions:{review_contract_version:3,candidate_identity:identity,findings:empty?[]:[{...finding,origin:'a',finding_id:'F-1',disposition:'open',reason:'confirmed'}]}};
 return {review_contract_version:3,candidate_identity:identity,reviewed_files:['a.go'],findings:!empty && opt.label.startsWith('A:')?[finding]:[]};
};
run(args,()=>{},tasks=>Promise.all(tasks.map(f=>f())),agent,()=>{}).then(x=>process.stdout.write(JSON.stringify(x)));
'''
        with tempfile.TemporaryDirectory() as tmp:
            root = Path(tmp)
            repo = root / 'repo'
            repo.mkdir()
            def git(*a):
                return subprocess.check_output(['git', '-c', 'user.name=T', '-c', 'user.email=t@e.invalid', '-c', 'commit.gpgsign=false', '-C', str(repo), *a], text=True).strip()
            git('init', '-b', 'main')
            (repo / 'lib.go').write_text('package p\n')
            git('add', 'lib.go')
            git('commit', '-m', 'base')
            (repo / 'a.go').write_text('package p\n')
            git('add', 'a.go')
            git('commit', '-m', 'candidate')
            real_git = shutil.which('git')
            bin_dir = root / 'bin'
            bin_dir.mkdir()
            log_file = root / 'git-calls.log'
            wrapper = bin_dir / 'git'
            wrapper.write_text(
                f"#!/usr/bin/env python3\n"
                f"import os, subprocess, sys, time\n"
                f"if 'ls-tree' in sys.argv:\n"
                f"    with open({str(log_file)!r}, 'a') as f: f.write('ls-tree\\n')\n"
                f"    if os.environ.get('FAKE_GIT_DELAY') == '1': time.sleep(0.18)\n"
                f"    if os.environ.get('FAKE_GIT_FAIL') == '1':\n"
                f"        sys.stderr.write('fatal: bad tree object abc\\n'); sys.exit(128)\n"
                f"sys.exit(subprocess.call([{real_git!r}, *sys.argv[1:]]))\n"
            )
            wrapper.chmod(0o700)
            def run_case(extra_env=None, unavailable=False, empty=False):
                env = {**os.environ, 'PATH': f'{bin_dir}:{os.environ["PATH"]}'}
                if extra_env:
                    env.update(extra_env)
                return json.loads(subprocess.check_output(
                    ['node', '-e', harness, str(SCRIPT), str(repo), 'unavailable' if unavailable else 'real', 'empty' if empty else 'finding'],
                    env=env, text=True))

            ok = run_case()
            self.assertEqual(ok['runner_mode'], 'canonical-six-angle')
            self.assertEqual(log_file.read_text().splitlines(), ['ls-tree'])

            timed_out = run_case({'FAKE_GIT_DELAY': '1', 'SHARK_REVIEW_GIT_TIMEOUT': '0.04'})
            self.assertEqual(timed_out['runner_mode'], 'incomplete')
            self.assertIn('timed out', timed_out['report'])

            invalid_timeout = run_case({'SHARK_REVIEW_GIT_TIMEOUT': '0'})
            self.assertEqual(invalid_timeout['runner_mode'], 'incomplete')
            self.assertIn('SHARK_REVIEW_GIT_TIMEOUT', invalid_timeout['report'])

            failed = run_case({'FAKE_GIT_FAIL': '1'})
            self.assertEqual(failed['runner_mode'], 'incomplete')
            self.assertIn('exited 128', failed['report'])
            self.assertIn('fatal: bad tree object', failed['report'])

            unavail = run_case(unavailable=True)
            self.assertEqual(unavail['runner_mode'], 'incomplete')
            self.assertIn('unavailable', unavail['report'])

            self.assertEqual(run_case(unavailable=True, empty=True)['runner_mode'], 'canonical-six-angle')

    def test_detected_rename_requires_source_path_in_native_workflow(self):
        harness = r'''
const fs = require('fs'), cp = require('child_process');
const src = fs.readFileSync(process.argv[1], 'utf8');
const run = new (Object.getPrototypeOf(async function(){}).constructor)('args','phase','parallel','agent','log',src.slice(src.indexOf('// ─── Args')));
const repo = process.argv[2], coverSource = process.argv[3] === 'cover', plan = 'a'.repeat(64);
const git = (...a) => cp.execFileSync('git', ['-c','user.name=T','-c','user.email=t@e.invalid','-c','commit.gpgsign=false','-C',repo,...a], {encoding:'utf8'}).trim();
const base=git('rev-parse','main'), pred=git('rev-parse','pred'), commit=git('rev-parse','HEAD'), tree=git('rev-parse','HEAD^{tree}');
const identity={commit,tree,diff_sha256:'d',repair_plan_sha256:plan};
const args={diff_path:'d',skill_dir:'s',project_root:repo,base_commit:base,candidate_commit:commit,candidate_tree:tree,diff_sha256:'d',repair_plan_sha256:plan,changed_files:['keep.go','moved_temp.go'],entity_type:'bug',successor_delta:{predecessor_commit:pred,changed_files:['moved_temp.go']},repair_context:{plan:'p',plan_revision:'sha256:'+plan,research:'r',coverage:'c',prior_findings:[]}};
const files = coverSource ? ['keep.go','moved_temp.go','pre_temp.go'] : ['keep.go','moved_temp.go'];
const agent=async (_,opt)=> opt.label==='consolidator' ? {report:'Scope: all changed files and related callers were inspected. Findings: none after careful verification. VERDICT: PASS',decisions:{review_contract_version:3,candidate_identity:identity,findings:[]}} : {review_contract_version:3,candidate_identity:identity,reviewed_files:files,findings:[]};
run(args,()=>{},tasks=>Promise.all(tasks.map(f=>f())),agent,()=>{}).then(x=>process.stdout.write(JSON.stringify(x)));
'''
        with tempfile.TemporaryDirectory() as tmp:
            repo = Path(tmp) / 'repo'
            repo.mkdir()
            def git(*a):
                return subprocess.check_output(['git', '-c', 'user.name=T', '-c', 'user.email=t@e.invalid', '-c', 'commit.gpgsign=false', '-C', str(repo), *a], text=True).strip()
            git('init', '-b', 'main')
            (repo / 'keep.go').write_text('package p\n')
            git('add', 'keep.go')
            git('commit', '-m', 'base')
            (repo / 'pre_temp.go').write_text('package p\n// pred line 1\n// pred line 2\nfunc pred() {}\n')
            git('add', 'pre_temp.go')
            git('commit', '-m', 'pred')
            git('branch', 'pred')
            git('mv', 'pre_temp.go', 'moved_temp.go')
            git('commit', '-m', 'rename')
            bad = json.loads(subprocess.check_output(['node', '-e', harness, str(SCRIPT), str(repo), 'omit'], text=True))
            self.assertEqual(bad['runner_mode'], 'incomplete')
            self.assertIn('pre_temp.go', bad['report'])
            good = json.loads(subprocess.check_output(['node', '-e', harness, str(SCRIPT), str(repo), 'cover'], text=True))
            self.assertEqual(good['runner_mode'], 'canonical-six-angle')

    def test_unavailable_predecessor_rename_fails_closed_in_native_workflow(self):
        harness = r'''
const fs = require('fs'), cp = require('child_process');
const src = fs.readFileSync(process.argv[1], 'utf8');
const run = new (Object.getPrototypeOf(async function(){}).constructor)('args','phase','parallel','agent','log',src.slice(src.indexOf('// ─── Args')));
const repo = process.argv[2], pred = process.argv[3], mode = process.argv[4], plan = 'a'.repeat(64);
const git = (...a) => cp.execFileSync('git', ['-C',repo,...a], {encoding:'utf8'}).trim();
const base=git('rev-parse','main'), commit=git('rev-parse','HEAD'), tree=git('rev-parse','HEAD^{tree}');
const identity={commit,tree,diff_sha256:'d',repair_plan_sha256:plan};
const files=mode==='cover'?['keep.go','moved_temp.go','pre_temp.go']:['keep.go','moved_temp.go'];
let agentCalls = 0;
const args={diff_path:'d',skill_dir:'s',project_root:repo,base_commit:base,candidate_commit:commit,candidate_tree:tree,diff_sha256:'d',repair_plan_sha256:plan,changed_files:['keep.go','moved_temp.go'],entity_type:'bug',git_runner_unavailable:mode==='no-git',successor_delta:{predecessor_commit:pred,changed_files:['moved_temp.go']},repair_context:{plan:'p',plan_revision:'sha256:'+plan,research:'r',coverage:'c',prior_findings:[]}};
const agent=async (_,opt)=>{
  agentCalls++;
  if (opt.label==='consolidator') return {report:'Scope: all changed files and related callers were inspected. Findings: none after careful verification. VERDICT: PASS',decisions:{review_contract_version:3,candidate_identity:identity,findings:[]}};
  return {review_contract_version:3,candidate_identity:identity,reviewed_files:files,findings:[]};
};
run(args,()=>{},tasks=>Promise.all(tasks.map(f=>f())),agent,()=>{}).then(x=>process.stdout.write(JSON.stringify({...x,agent_calls:agentCalls})));
'''
        with tempfile.TemporaryDirectory() as tmp:
            repo = Path(tmp) / 'repo'
            repo.mkdir()
            def git(*a):
                return subprocess.check_output(['git', '-c', 'user.name=T', '-c', 'user.email=t@e.invalid', '-c', 'commit.gpgsign=false', '-C', str(repo), *a], text=True).strip()
            git('init', '-b', 'main')
            (repo / 'keep.go').write_text('package p\n')
            git('add', 'keep.go')
            git('commit', '-m', 'base')
            (repo / 'pre_temp.go').write_text('package p\n// pred line 1\n// pred line 2\nfunc pred() {}\n')
            git('add', 'pre_temp.go')
            git('commit', '-m', 'pred')
            pred = git('rev-parse', 'HEAD')
            git('mv', 'pre_temp.go', 'moved_temp.go')
            git('commit', '-m', 'rename')
            control = json.loads(subprocess.check_output(['node', '-e', harness, str(SCRIPT), str(repo), pred, 'cover'], text=True))
            self.assertEqual(control['runner_mode'], 'canonical-six-angle')
            self.assertEqual(control['agent_calls'], 7)
            missing = json.loads(subprocess.check_output(['node', '-e', harness, str(SCRIPT), str(repo), 'deadbeef' * 5, 'git'], text=True))
            self.assertEqual(missing['runner_mode'], 'incomplete')
            self.assertIn('unable to inspect successor rename history', missing['report'])
            self.assertEqual(missing['agent_calls'], 0)
            no_runner = json.loads(subprocess.check_output(['node', '-e', harness, str(SCRIPT), str(repo), pred, 'no-git'], text=True))
            self.assertEqual(no_runner['runner_mode'], 'incomplete')
            self.assertIn('git runner unavailable for successor rename inspection', no_runner['report'])
            self.assertEqual(no_runner['agent_calls'], 0)

    def test_additional_predecessors_union_in_native_workflow(self):
        harness = r'''
const fs = require('fs');
const cp = require('child_process');
const crypto = require('crypto');
const src = fs.readFileSync(process.argv[1], 'utf8');
const run = new (Object.getPrototypeOf(async function(){}).constructor)('args','phase','parallel','agent','log',src.slice(src.indexOf('// ─── Args')));
const [repo, base, mid, commit, tree, mode, extraMode] = process.argv.slice(2);
const plan = 'a'.repeat(64);
const identity = {commit, tree, diff_sha256: 'd', repair_plan_sha256: plan};
const files = mode === 'cover' ? ['keep.go', 'mid_only.go'] : ['keep.go'];
const baseDiff = cp.execFileSync('git', ['-C', repo, 'diff', '--binary', base, commit, '--', 'keep.go']);
const extraDiff = cp.execFileSync('git', ['-C', repo, 'diff', '--binary', mid, commit, '--', 'mid_only.go']);
const bp = '/tmp/r-base.patch', dp = '/tmp/r-delta.patch', ep = '/tmp/r-extra.patch';
fs.writeFileSync(bp, baseDiff); fs.writeFileSync(dp, baseDiff); fs.writeFileSync(ep, extraDiff);
const sha = b => crypto.createHash('sha256').update(b).digest('hex');
const extraEntry = {predecessor_commit: mid, delta_paths: extraMode === 'bad-extra' ? [] : ['mid_only.go'], delta_context_paths: [], delta_diff_path: ep, delta_diff_sha256: sha(extraDiff)};
const angles = Object.fromEntries([...'abcdef'].map(k => [k, {
  fresh_paths: ['keep.go'], delta_paths: ['keep.go'], successor_only_paths: ['mid_only.go'],
  base_context_paths: [], delta_context_paths: [], base_diff_path: bp, base_diff_sha256: sha(baseDiff),
  delta_diff_path: dp, delta_diff_sha256: sha(baseDiff),
  ...(extraMode === 'no-extra' ? {} : {additional_delta_diffs: [extraEntry]}),
}]));
const args = {
  diff_path: 'd', skill_dir: 's', project_root: repo, base_commit: base, candidate_commit: commit, candidate_tree: tree,
  diff_sha256: 'd', repair_plan_sha256: plan, changed_files: ['keep.go'], entity_type: 'bug',
  capture_binding: {run_id: 'r1', scope_digest: 's'.repeat(64)},
  review_preview: {run_id: 'r1', scope_digest: 's'.repeat(64), candidate_commit: commit, candidate_tree: tree, successor_only_paths: ['mid_only.go'], successor_only_count: 1, carry_units: Object.fromEntries([...'abcdef'].map(k => [k, []]))},
  review_assignments: {run_id: 'r1', scope_digest: 's'.repeat(64), angles},
  successor_delta: {predecessor_commit: base, changed_files: ['keep.go'], additional_predecessors: [{predecessor_commit: mid, changed_files: ['mid_only.go']}]},
  repair_context: {plan: 'p', plan_revision: 'sha256:' + plan, research: 'r', coverage: 'c', prior_findings: []},
};
let firstPrompt = '';
const agent = async (prompt, opt) => {
  if (opt.label.startsWith('A:')) firstPrompt = prompt;
  if (opt.label === 'consolidator') return {report: 'Scope: all changed files and related callers were inspected. Findings: none after careful verification. VERDICT: PASS', decisions: {review_contract_version: 3, candidate_identity: identity, findings: []}};
  return {review_contract_version: 3, candidate_identity: identity, reviewed_files: files, findings: []};
};
run(args, () => {}, tasks => Promise.all(tasks.map(f => f())), agent, () => {}).then(x => process.stdout.write(JSON.stringify({...x, first_prompt: firstPrompt})));
'''
        with tempfile.TemporaryDirectory() as tmp:
            repo = Path(tmp) / 'repo'
            repo.mkdir()
            def git(*a):
                return subprocess.check_output(['git', '-c', 'user.name=T', '-c', 'user.email=t@e.invalid', '-c', 'commit.gpgsign=false', '-C', str(repo), *a], text=True).strip()
            git('init', '-b', 'main')
            (repo / 'keep.go').write_text('package p\n')
            git('add', 'keep.go')
            git('commit', '-m', 'base')
            base = git('rev-parse', 'HEAD')
            (repo / 'mid_only.go').write_text('package p\n')
            git('add', 'mid_only.go')
            git('commit', '-m', 'mid')
            mid = git('rev-parse', 'HEAD')
            git('rm', 'mid_only.go')
            (repo / 'keep.go').write_text('package p\n// changed\n')
            git('add', 'keep.go')
            git('commit', '-m', 'cand')
            head, tree = git('rev-parse', 'HEAD'), git('rev-parse', 'HEAD^{tree}')
            omit = json.loads(subprocess.check_output(['node', '-e', harness, str(SCRIPT), str(repo), base, mid, head, tree, 'omit', 'ok'], text=True))
            self.assertEqual(omit['runner_mode'], 'incomplete')
            self.assertIn('mid_only.go', omit['report'])
            cover = json.loads(subprocess.check_output(['node', '-e', harness, str(SCRIPT), str(repo), base, mid, head, tree, 'cover', 'ok'], text=True))
            self.assertEqual(cover['runner_mode'], 'canonical-six-angle')
            self.assertIn('- ADDITIONAL_SUCCESSOR_DIFFS:', cover['first_prompt'])
            self.assertIn(mid, cover['first_prompt'])
            missing_extra = json.loads(subprocess.check_output(['node', '-e', harness, str(SCRIPT), str(repo), base, mid, head, tree, 'cover', 'no-extra'], text=True))
            self.assertNotIn('- ADDITIONAL_SUCCESSOR_DIFFS:', missing_extra['first_prompt'])
            bad_extra = json.loads(subprocess.check_output(['node', '-e', harness, str(SCRIPT), str(repo), base, mid, head, tree, 'cover', 'bad-extra'], text=True))
            self.assertNotIn('- ADDITIONAL_SUCCESSOR_DIFFS:', bad_extra['first_prompt'])

    def test_rename_context_preserves_canonical_order_for_assignments(self):
        harness = r'''
const fs = require('fs');
const src = fs.readFileSync(process.argv[1], 'utf8');
const run = new (Object.getPrototypeOf(async function(){}).constructor)('args','phase','parallel','agent','log',src.slice(src.indexOf('// ─── Args')));
const [repo, base, pred, commit, tree] = process.argv.slice(2);
const plan = 'a'.repeat(64);
const identity = {commit, tree, diff_sha256: 'd', repair_plan_sha256: plan};
const u = {version: 2, path: 'keep.go', obligation: 'file_local', inputs: [], dynamic_lookup: false, predecessor_commit: pred, predecessor_run_id: 'r1', predecessor_operation_digest: 'b'.repeat(64)};
const angles = Object.fromEntries([...'abcdef'].map(k => [k, {
  fresh_paths: ['a.go'], delta_paths: ['a.go', 'b.go'], successor_only_paths: ['b.go', 'z.go'],
  base_context_paths: [], delta_context_paths: ['z.go'], base_diff_path: '/tmp/ok-b.patch', base_diff_sha256: 'c'.repeat(64),
  delta_diff_path: '/tmp/ok-d.patch', delta_diff_sha256: 'd'.repeat(64),
}]));
const args = {
  diff_path: 'd', skill_dir: 's', project_root: repo, base_commit: base, candidate_commit: commit, candidate_tree: tree,
  diff_sha256: 'd', repair_plan_sha256: plan, changed_files: ['a.go', 'keep.go'], entity_type: 'bug',
  review_preview_required: true, capture_binding: {run_id: 'r1', scope_digest: 's'.repeat(64)},
  review_preview: {run_id: 'r1', scope_digest: 's'.repeat(64), candidate_commit: commit, candidate_tree: tree, successor_only_paths: ['b.go', 'z.go'], successor_only_count: 2, carry_units: Object.fromEntries([...'abcdef'].map(k => [k, [u]]))},
  review_assignments: {run_id: 'r1', scope_digest: 's'.repeat(64), angles},
  successor_delta: {predecessor_commit: pred, changed_files: ['a.go', 'b.go']},
  repair_context: {plan: 'p', plan_revision: 'sha256:' + plan, research: 'r', coverage: 'c', prior_findings: []},
};
const agent = async (_, opt) => opt.label === 'consolidator'
  ? {report: 'Scope: all changed files and related callers were inspected. Findings: none after careful verification. VERDICT: PASS', decisions: {review_contract_version: 3, candidate_identity: identity, findings: []}}
  : {review_contract_version: 3, candidate_identity: identity, reviewed_files: ['a.go', 'b.go', 'z.go'], cross_file_fresh: true, findings: []};
run(args, () => {}, tasks => Promise.all(tasks.map(f => f())), agent, () => {}).then(x => process.stdout.write(JSON.stringify(x)));
'''
        with tempfile.TemporaryDirectory() as tmp:
            repo = Path(tmp) / 'repo'
            repo.mkdir()
            def git(*a):
                return subprocess.check_output(['git', '-c', 'user.name=T', '-c', 'user.email=t@e.invalid', '-c', 'commit.gpgsign=false', '-C', str(repo), *a], text=True).strip()
            git('init', '-b', 'main')
            (repo / 'keep.go').write_text('package p\n')
            git('add', 'keep.go')
            git('commit', '-m', 'base')
            base = git('rev-parse', 'HEAD')
            (repo / 'z.go').write_text('package p\n// rename line 1\n// rename line 2\nfunc renamedFn() {}\n')
            (repo / 'b.go').write_text('package p\nfunc deletedB() {}\n')
            git('add', 'z.go', 'b.go')
            git('commit', '-m', 'pred')
            pred = git('rev-parse', 'HEAD')
            git('mv', 'z.go', 'a.go')
            git('rm', 'b.go')
            git('commit', '-m', 'cand')
            out = json.loads(subprocess.check_output(['node', '-e', harness, str(SCRIPT), str(repo), base, pred, git('rev-parse', 'HEAD'), git('rev-parse', 'HEAD^{tree}')], text=True))
            self.assertEqual(out['runner_mode'], 'canonical-six-angle')
            self.assertEqual([u['path'] for u in out['angle_results']['a']['carried_units']], ['keep.go'])
