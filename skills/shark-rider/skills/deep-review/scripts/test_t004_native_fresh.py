import json
import subprocess
import unittest
from pathlib import Path

SCRIPT = Path(__file__).with_name('review_workflow.js')
ASSIGNMENT_HARNESS = r'''
const fs=require('fs'); const src=fs.readFileSync(process.argv[1],'utf8');
const run=new (Object.getPrototypeOf(async function(){}).constructor)('args','phase','parallel','agent','log',src.slice(src.indexOf('// ─── Args')));
const id={commit:'c',tree:'t',diff_sha256:'h'};
const u={version:2,path:'keep',obligation:'file_local',inputs:[],dynamic_lookup:false,predecessor_commit:'p',predecessor_run_id:'r',predecessor_operation_digest:'a'.repeat(64)};
const assignments=Object.fromEntries([...'abcdef'].map(k=>[k,{fresh_paths:['new'],delta_paths:['new','restored'],successor_only_paths:['restored'],base_context_paths:[],delta_context_paths:['old-name'],base_diff_path:'/owned/'+k+'.patch',base_diff_sha256:'b'.repeat(64),delta_diff_path:'/owned/'+k+'-delta.patch',delta_diff_sha256:'c'.repeat(64)}]));
const args={diff_path:'/full.diff',skill_dir:'s',candidate_commit:'c',candidate_tree:'t',diff_sha256:'h',changed_files:['keep','new'],successor_delta:{predecessor_commit:'p',changed_files:['new','restored']},review_preview_required:true,capture_binding:{run_id:'run',scope_digest:'good'},review_preview:{run_id:'run',scope_digest:process.argv[2],candidate_commit:'c',candidate_tree:'t',successor_only_paths:['restored'],successor_only_count:1,carry_units:Object.fromEntries([...'abcdef'].map(k=>[k,[u]]))},review_assignments:{run_id:'run',scope_digest:process.argv[3],angles:assignments}};
const calls=[];const agent=async(prompt,opt)=>{calls.push({prompt,label:opt.label});const site={file:'keep',start_line:1,end_line:2};if(opt.label.includes('site follow-up'))return {candidate_identity:id,site_inspection:{...site,observation:'seen'}};
if(opt.label==='consolidator'&&process.argv[4]==='discover')return {report:'x',decisions:{discoveries:[{angle:'a',...site,observation:'found'}]}};
const reviewed = process.argv[4]==='omit-restored' && opt.label.startsWith('B:') ? ['new'] : ['new','restored'];
return opt.label.startsWith('consolidator')?{report:'Reviewed scope: all candidate files. Findings: none. Detailed checks establish complete coverage. **Verdict:** PASS',decisions:{review_contract_version:2,candidate_identity:id,findings:[]}}:{review_contract_version:2,candidate_identity:id,findings:[],reviewed_files:reviewed,cross_file_fresh:true}};
run(args,()=>{},tasks=>Promise.all(tasks.map(f=>f())),agent,()=>{}).then(result=>process.stdout.write(JSON.stringify({result,calls})));
'''


def dispatch(preview_digest='good', assignment_digest='good', mode=''):
    command = ['node', '-e', ASSIGNMENT_HARNESS, str(SCRIPT), preview_digest, assignment_digest, mode]
    return json.loads(subprocess.check_output(command, text=True))


class NativeFreshTest(unittest.TestCase):
    def test_tc003_reviewer_direct_inspection_is_not_replaced_by_carry(self):
        harness = r'''
const fs = require('fs');
const src = fs.readFileSync(process.argv[1], 'utf8');
const run = new (Object.getPrototypeOf(async function(){}).constructor)('args','phase','parallel','agent','log',src.slice(src.indexOf('// ─── Args')));
const identity = {commit:'c',tree:'t',diff_sha256:'h'};
const unit = {version:2,path:'keep',obligation:'file_local',inputs:[],dynamic_lookup:false,predecessor_commit:'p',predecessor_run_id:'r',predecessor_operation_digest:'a'.repeat(64)};
const args = {diff_path:'d',skill_dir:'s',candidate_commit:'c',candidate_tree:'t',diff_sha256:'h',changed_files:['keep','new'],successor_delta:{predecessor_commit:'p',changed_files:['new']},carry_units:[unit]};
const packet = {review_contract_version:2,candidate_identity:identity,findings:[],reviewed_files:['keep','new'],cross_file_fresh:true};
const agent = async () => ({report:'Reviewed all relevant files. Findings: none. Detailed inspection showed no defects. Verdict: PASS',decisions:{review_contract_version:2,candidate_identity:identity,findings:[]}});
run(args,()=>{}, async () => Array(6).fill(packet),agent,()=>{}).then(result => process.stdout.write(JSON.stringify(result)));
'''
        result = json.loads(subprocess.check_output(['node', '-e', harness, str(SCRIPT)], text=True))
        self.assertEqual(result['angle_results']['a']['reviewed_files'], ['keep', 'new'])
        self.assertFalse(result['angle_results']['a'].get('carried_units'))

    def test_tc004_scope_digest_mismatch_rejects_preview_credit(self):
        harness = r'''
const fs=require('fs'); const src=fs.readFileSync(process.argv[1],'utf8');
const run=new (Object.getPrototypeOf(async function(){}).constructor)('args','phase','parallel','agent','log',src.slice(src.indexOf('// ─── Args')));
const id={commit:'c',tree:'t',diff_sha256:'h'};
const u={version:2,path:'keep',obligation:'file_local',inputs:[],dynamic_lookup:false,predecessor_commit:'p',predecessor_run_id:'r',predecessor_operation_digest:'a'.repeat(64)};
const args={diff_path:'d',skill_dir:'s',candidate_commit:'c',candidate_tree:'t',diff_sha256:'h',changed_files:['keep','new'],successor_delta:{predecessor_commit:'p',changed_files:['new']},review_preview_required:true,capture_binding:{run_id:'run',scope_digest:'good'},review_preview:{run_id:'run',scope_digest:'other',candidate_commit:'c',candidate_tree:'t',carry_units:Object.fromEntries([...'abcdef'].map(k=>[k,[u]]))}};
const packet={review_contract_version:2,candidate_identity:id,findings:[],reviewed_files:['new'],cross_file_fresh:true};
const agent=async()=>({report:'Reviewed files and found no issues. All relevant checks completed. Verdict: PASS',decisions:{review_contract_version:2,candidate_identity:id,findings:[]}});
run(args,()=>{},async()=>Array(6).fill(packet),agent,()=>{}).then(x=>process.stdout.write(JSON.stringify(x)));
'''
        result = json.loads(subprocess.check_output(['node', '-e', harness, str(SCRIPT)], text=True))
        self.assertEqual(result['runner_mode'], 'incomplete')
        self.assertFalse(result['angle_results']['a'].get('carried_units'))

    def test_tc004_native_receives_per_angle_frozen_assignment(self):
        result = dispatch()
        self.assertEqual(result['result']['runner_mode'], 'canonical-six-angle', result['result'])
        prompt = result['calls'][0]['prompt']
        self.assertIn('/owned/a.patch', prompt)
        self.assertIn('restored', prompt)
        self.assertIn('old-name', prompt)
        self.assertNotIn('/full.diff', prompt)
        self.assertNotIn('["keep","new"]', prompt)

    def test_tc004_site_follow_up_keeps_the_responsible_angle_assignment(self):
        calls = dispatch(mode='discover')['calls']
        prompt = next(c['prompt'] for c in calls if 'site follow-up' in c['label'])
        self.assertIn('/owned/a.patch', prompt)
        self.assertIn('PATH: keep', prompt)
        self.assertNotIn('/full.diff', prompt)
        self.assertNotIn('["keep","new"]', prompt)

    def test_tc004_omitted_successor_only_restored_path_rejects_carry_review(self):
        result = dispatch(mode='omit-restored')['result']
        self.assertEqual(result['runner_mode'], 'incomplete')
        self.assertEqual(result['specialists_completed'], 5)
        self.assertIn('restored', result['report'])

    def test_tc004_foreign_scope_digest_never_narrows_reviewer_work(self):
        for digests in (('other', 'good'), ('good', 'other')):
            with self.subTest(preview=digests[0], assignments=digests[1]):
                prompt = dispatch(*digests)['calls'][0]['prompt']
                self.assertIn('["keep","new"]', prompt)
                self.assertNotIn('/owned/a.patch', prompt)
