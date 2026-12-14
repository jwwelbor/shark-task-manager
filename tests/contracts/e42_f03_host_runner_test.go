package contracts

import (
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/jwwelbor/shark-task-manager/internal/gaterun"
	"github.com/stretchr/testify/require"
)

// tc004HostRunner is a host that follows only what Runner 2 in the shipped
// SKILL.md says: it declares cross_file_fresh and passes --carry-plan only when
// those instructions name them.
const tc004HostRunner = `import subprocess,sys
skill=pathlib.Path(os.environ['DEEP_REVIEW_SKILL_DIR'])
runner2=(skill/'SKILL.md').read_text().split('## Runner 2:')[1].split('## Runner 3:')[0]
validator=str(skill/'scripts'/'adaptive_review.py')
roots=['--project-root',str(root),'--source-root',os.environ['TC004_SOURCE']]
verified=json.loads(subprocess.run(['python3',validator,'validate-scope','--scope-file',os.environ['REVIEW_PARENT_CAPTURE_SCOPE'],'--preview-file',os.environ['REVIEW_PARENT_PREVIEW_PATH']]+roots,text=True,capture_output=True,check=True).stdout)
assert 'review_assignments' in verified, verified
for name,assignment in verified['review_assignments']['angles'].items():
    angles[name]={'review_contract_version':3,'candidate_identity':identity,'reviewed_files':list(assignment['fresh_paths'])+list(assignment.get('successor_only_paths',[])),'findings':angles[name]['findings']}
    if '"cross_file_fresh": true' in runner2: angles[name]['cross_file_fresh']=True
outcome=os.environ.get('TC004_OUTCOME','pass'); verdict=outcome.upper()
for name,value in [('host-angles.json',angles),('host-decisions.json',decisions)]: (root/'.shark'/name).write_text(json.dumps(value))
(root/'.shark'/'host-body.md').write_text('Scope: all candidate files and related callers were inspected. Findings: no defects were found in the complete review. VERDICT: '+verdict)
command=['python3',validator,'write-report','--scope-file',os.environ['REVIEW_PARENT_CAPTURE_SCOPE'],'--base-commit',scope['base_commit'],'--diff-path',scope['diff_path'],
  '--angle-results',str(root/'.shark'/'host-angles.json'),'--review-decisions',str(root/'.shark'/'host-decisions.json'),'--body-file',str(root/'.shark'/'host-body.md'),
  '--review-output-path',str(root/'.shark'/'report.md'),'--runner-mode','dispatched-six-angle','--specialists-completed','6','--consolidator-completed','true',
  '--fallback-reason','native Workflow unavailable','--verdict',verdict]+roots
if '--carry-plan' in runner2: command+=['--carry-plan',os.environ['REVIEW_PARENT_PREVIEW_PATH']]
written=subprocess.run(command,text=True,capture_output=True)
assert written.returncode==0, written.stdout+written.stderr
refs=[{'kind':'bug_repair_plan','pointer':'docs/plan/bugs/B001.repair-plan.md','summary':'sha256:'+scope['repair_plan_sha256']}, {'kind':'bug_review_baseline','pointer':scope['base_commit']}]
for kind,name in [('bug_review_scope','report.md.scope.json'),('bug_review_report','report.md'),('bug_review_angles','report.md.angles.json'),('bug_review_decisions','report.md.decisions.json')]:
    refs.append({'kind':kind,'pointer':'.shark/'+name,'summary':'sha256:'+hashlib.sha256((root/'.shark'/name).read_bytes()).hexdigest()})
envelope={'kind':'final','recommended_outcome':outcome,'evidence':refs,'gate_result':{'schema_version':1,'summary':'checked'}}
pathlib.Path(os.environ['TC004_RESULT']).write_text(json.dumps(envelope))
print(json.dumps(envelope))
sys.exit(0)`

type tc004HostReview struct {
	f            *bugPlanApprovalFixture
	tools, skill string
	selection    string
	unaffected   string
}

func TestTC004HostRunnerSuccessorCarriesThroughWriteReport(t *testing.T) {
	t.Parallel()
	h := tc004PrepareHostReview(t)
	firstDir, first := tc004HostFailedReview(t, h)
	coverage, exists, err := gaterun.ReadReviewCoverage(firstDir)
	require.NoError(t, err)
	require.True(t, exists)
	tc004HostRepair(t, h)
	units := tc006UnitManifest(t, []string{h.unaffected}, first, coverage)
	result := filepath.Join(t.TempDir(), "result.json")
	tc004RunProvider(t, h.f, h.tools, h.skill, h.selection, units, result, "pass", "")
	_, second := tc004FindCapture(t, h.f.project, first.RunID)
	t.Cleanup(func() { tc004RemoveSnapshot(h.f.project, second.CandidateRoot) })
	tc004AssertHostCarry(t, h, second.CandidateRoot)
	h.f.shark("claim", "B001", "--session", "host-qa", "--by", "test")
	qa := exec.Command(h.f.binary, "run", "B001", "--apply-result", result, "--run-id", "host-qa", "--session", "host-qa", "--workdir", second.CandidateRoot, "--db", h.f.dbPath, "--json")
	qa.Dir = h.f.project
	output, err := qa.CombinedOutput()
	require.NoError(t, err, string(output))
}

func tc004PrepareHostReview(t *testing.T) *tc004HostReview {
	t.Helper()
	h := &tc004HostReview{f: prepareTC001CompleteReview(t), unaffected: "unaffected.go"}
	require.NoError(t, os.WriteFile(filepath.Join(h.f.project, h.unaffected), []byte("package p\n"), 0600))
	require.NoError(t, os.WriteFile(filepath.Join(h.f.project, "impact.go"), []byte("package p\n"), 0600))
	commitCC044Files(t, h.f.project, h.unaffected, "impact.go")
	tc004PauseWorkflow(t, h.f)
	h.f.shark("release", "B001", "--session", "fixture-session")
	require.NoError(t, os.WriteFile(filepath.Join(h.f.project, "candidate.go"), []byte("package p\n// first\n"), 0600))
	h.tools = t.TempDir()
	provider := strings.Replace(tc004Provider, "encode=lambda value", tc004HostRunner+"\nencode=lambda value", 1)
	require.NoError(t, os.WriteFile(filepath.Join(h.tools, "codex"), []byte(provider), 0700))
	h.selection = filepath.Join(t.TempDir(), "paths.json")
	data, err := json.Marshal([]string{"candidate.go", h.unaffected})
	require.NoError(t, err)
	require.NoError(t, os.WriteFile(h.selection, data, 0600))
	h.skill, err = filepath.Abs("../../skills/shark-rider/skills/deep-review")
	require.NoError(t, err)
	return h
}

func tc004HostFailedReview(t *testing.T, h *tc004HostReview) (string, *gaterun.CaptureReceipt) {
	t.Helper()
	tc004RunProvider(t, h.f, h.tools, h.skill, h.selection, "", filepath.Join(t.TempDir(), "first.json"), "fail", "")
	dir, receipt := tc004FindCapture(t, h.f.project)
	t.Cleanup(func() { tc004RemoveSnapshot(h.f.project, receipt.CandidateRoot) })
	return dir, receipt
}

func tc004HostRepair(t *testing.T, h *tc004HostReview) {
	t.Helper()
	h.f.shark("claim", "B001", "--session", "host-dev", "--by", "test")
	h.f.write("pass")
	h.f.shark("run", "B001", "--apply-result", h.f.resultPath, "--run-id", "host-dev", "--session", "host-dev")
	h.f.shark("release", "B001", "--session", "host-dev")
	require.NoError(t, os.WriteFile(filepath.Join(h.f.project, "candidate.go"), []byte("package p\n// repaired\n"), 0600))
}

func tc004AssertHostCarry(t *testing.T, h *tc004HostReview, root string) {
	t.Helper()
	data, err := os.ReadFile(filepath.Join(root, ".shark", "report.md.angles.json"))
	require.NoError(t, err)
	var angles map[string]struct {
		Fresh   []string `json:"reviewed_files"`
		Carried []struct {
			Path string `json:"path"`
		} `json:"carried_units"`
	}
	require.NoError(t, json.Unmarshal(data, &angles))
	require.Len(t, angles, 6)
	for name, angle := range angles {
		require.NotContains(t, angle.Fresh, h.unaffected, name)
		require.Len(t, angle.Carried, 1, name)
		require.Equal(t, h.unaffected, angle.Carried[0].Path, name)
	}
}
