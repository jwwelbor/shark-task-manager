package contracts

import (
	"bufio"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	"github.com/jwwelbor/shark-task-manager/internal/gaterun"
	"github.com/stretchr/testify/require"
)

const tc006InvokeNativeWorkflow = `import subprocess
native_path=os.path.join(os.path.dirname(os.path.realpath(__file__)), 'native-review.js')
workflow=os.path.join(os.environ['DEEP_REVIEW_SKILL_DIR'], 'scripts', 'review_workflow.js')
validator=os.path.join(os.environ['DEEP_REVIEW_SKILL_DIR'], 'scripts', 'adaptive_review.py')
verified=json.loads(subprocess.run(['python3',validator,'validate-scope','--scope-file',os.environ['REVIEW_PARENT_CAPTURE_SCOPE'],'--preview-file',os.environ['REVIEW_PARENT_PREVIEW_PATH'],'--project-root',str(root),'--source-root',os.environ['TC004_SOURCE']],text=True,capture_output=True,check=True).stdout)
assert 'review_assignments' in verified, verified
payload={'scope':scope,'preview':verified['review_preview'],'binding':verified['capture_binding'],'assignments':verified['review_assignments'],'angles':angles,'decisions':decisions,'outcome':os.environ.get('TC004_OUTCOME','pass')}
native=subprocess.run(['node',native_path,workflow],input=json.dumps(payload),text=True,capture_output=True,check=True)
validated=json.loads(native.stdout)
assert validated['runner_mode']=='canonical-six-angle', validated
angles,decisions=validated['angle_results'],validated['decisions']`

const tc006NativeWorkflow = `
const fs = require('fs'), cp = require('child_process'), path = require('path');
const source = fs.readFileSync(process.argv[2], 'utf8');
const input = JSON.parse(fs.readFileSync(0, 'utf8'));
const s = input.scope, preview = input.preview;
const run = new (Object.getPrototypeOf(async function(){}).constructor)('args','phase','parallel','agent','log',source.slice(source.indexOf('// ─── Args')));
const args = {diff_path:'/tmp/diff', skill_dir:process.env.DEEP_REVIEW_SKILL_DIR, project_root:s.project_root, base_commit:s.base_commit, entity_type:'bug',
  candidate_commit:s.candidate_commit, candidate_tree:s.candidate_tree, diff_sha256:s.diff_sha256,
  repair_plan_sha256:s.repair_plan_sha256, changed_files:s.changed_files, successor_delta:s.successor_delta,
  review_preview:preview, capture_binding:input.binding, review_assignments:input.assignments, review_preview_required:true,
  repair_context:{plan:'accepted', plan_revision:'sha256:'+s.repair_plan_sha256, research:'accepted', coverage:'accepted', prior_findings:[]}};
// A reviewer gets only what the workflow's prompt tells it, never the harness input.
const assignmentFrom = prompt => {
  const field = name => (prompt.match(new RegExp('^(?:- )?'+name+':[ \\t]*(.*)$','m')) || [])[1];
  return {fresh_paths: JSON.parse(prompt.match(/^- CHANGED_FILES:\n(.*)$/m)[1]),
    base_diff_path: field('DIFF_PATH'), base_diff_sha256: field('ASSIGNED_DIFF_SHA256'),
    delta_diff_path: field('SUCCESSOR_DIFF_PATH'), delta_diff_sha256: field('SUCCESSOR_DIFF_SHA256')};
};
const agent = async (prompt, options) => {
  if (options.label === 'consolidator') return {report:'Scope: all candidate files and callers inspected. Findings: review completed. VERDICT: '+input.outcome.toUpperCase(), decisions:input.decisions};
  const angle = options.label[0].toLowerCase();
  const child = cp.spawnSync(process.execPath, [path.join(path.dirname(process.argv[1]), 'angle-reviewer.js')],
    {input:JSON.stringify({angle,packet:input.angles[angle],preview,assignment:assignmentFrom(prompt)}),encoding:'utf8',maxBuffer:8*1024*1024});
  if (child.status !== 0) throw new Error(child.stderr || 'reviewer failed');
  return JSON.parse(child.stdout);
};
run(args,()=>{},tasks=>Promise.all(tasks.map(task=>task())),agent,()=>{})
 .then(result=>process.stdout.write(JSON.stringify(result))).catch(error=>{console.error(error);process.exit(1)});
`

const tc006AngleReviewer = `
const fs = require('fs'), path = require('path');
const input = JSON.parse(fs.readFileSync(0, 'utf8'));
const preview = JSON.parse(fs.readFileSync(process.env.REVIEW_PARENT_PREVIEW_PATH, 'utf8'));
if (preview.scope_digest !== input.preview.scope_digest || preview.candidate_commit !== input.packet.candidate_identity.commit || preview.candidate_tree !== input.packet.candidate_identity.tree) process.exit(2);
const crypto = require('crypto');
for (const kind of ['base','delta']) {
  const bytes = fs.readFileSync(input.assignment[kind+'_diff_path']);
  if (crypto.createHash('sha256').update(bytes).digest('hex') !== input.assignment[kind+'_diff_sha256']) process.exit(3);
}
for (const file of input.assignment.fresh_paths) { if (fs.existsSync(file)) fs.readFileSync(file); }
const patched = ['base','delta'].flatMap(kind => Array.from(fs.readFileSync(input.assignment[kind+'_diff_path'],'utf8').matchAll(/^diff --git a\/.* b\/(.*)$/gm), match => match[1]));
fs.appendFileSync(path.join(process.env.TC004_SOURCE,'.shark','tc006-reviewer-trace.jsonl'), JSON.stringify({fresh_paths:input.assignment.fresh_paths,patched_paths:patched,angle:input.angle,commit:preview.candidate_commit,tree:preview.candidate_tree,scope:preview.scope_digest,pid:process.pid,preview_path:process.env.REVIEW_PARENT_PREVIEW_PATH})+'\n');
process.stdout.write(JSON.stringify(input.packet));
`

func tc006AssertReviewerProcesses(t *testing.T, root, firstDir, secondDir string, first, second *gaterun.CaptureReceipt) {
	t.Helper()
	file, err := os.Open(filepath.Join(root, ".shark", "tc006-reviewer-trace.jsonl"))
	require.NoError(t, err)
	defer file.Close()
	seen := map[string]map[string]bool{}
	pids := map[int]bool{}
	paths := map[string]string{}
	scanner := bufio.NewScanner(file)
	for scanner.Scan() {
		var event struct {
			Angle, Commit, Tree, Scope string
			PreviewPath                string `json:"preview_path"`
			PID                        int
			FreshPaths                 []string `json:"fresh_paths"`
			PatchedPaths               []string `json:"patched_paths"`
		}
		require.NoError(t, json.Unmarshal(scanner.Bytes(), &event))
		receipt := first
		dir := firstDir
		if event.Commit == second.CandidateCommit {
			receipt = second
			dir = secondDir
			tc006AssertReducedAssignment(t, event.FreshPaths, event.PatchedPaths)
		}
		require.Equal(t, receipt.CandidateCommit, event.Commit)
		require.Equal(t, receipt.CandidateTree, event.Tree)
		require.Equal(t, receipt.ScopeDigest, event.Scope)
		require.Equal(t, dir, filepath.Dir(event.PreviewPath))
		if paths[event.Commit] == "" {
			paths[event.Commit] = event.PreviewPath
		}
		require.Equal(t, paths[event.Commit], event.PreviewPath)
		require.False(t, pids[event.PID])
		pids[event.PID] = true
		if seen[event.Commit] == nil {
			seen[event.Commit] = map[string]bool{}
		}
		require.False(t, seen[event.Commit][event.Angle])
		seen[event.Commit][event.Angle] = true
	}
	require.NoError(t, scanner.Err())
	require.Len(t, pids, 12)
	for _, receipt := range []*gaterun.CaptureReceipt{first, second} {
		for _, angle := range []string{"a", "b", "c", "d", "e", "f"} {
			require.True(t, seen[receipt.CandidateCommit][angle])
		}
	}
}

// tc006AssertReducedAssignment holds the successor's reviewers to the reopened
// work: carried files must reach them neither as paths nor as patch content.
func tc006AssertReducedAssignment(t *testing.T, fresh, patched []string) {
	t.Helper()
	want := []string{"candidate.go", "companion.go", "docs/plan/bugs/B001.repair-plan.md", "impact.go"}
	require.ElementsMatch(t, want, fresh)
	require.Contains(t, patched, "candidate.go")
	require.Subset(t, want, patched)
}
