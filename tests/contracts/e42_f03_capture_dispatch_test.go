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

const tc004Provider = `#!/usr/bin/env python3
import hashlib,json,os,pathlib
scope_bytes=pathlib.Path(os.environ['REVIEW_PARENT_CAPTURE_SCOPE']).read_bytes()
scope=json.loads(scope_bytes)
preview=json.loads(pathlib.Path(os.environ['REVIEW_PARENT_PREVIEW_PATH']).read_bytes())
assert os.environ['REVIEW_PARENT_PREVIEW_REQUIRED']=='1'
if os.environ.get('TC004_PREVIEW'): pathlib.Path(os.environ['TC004_PREVIEW']).write_text(json.dumps(preview))
assert preview['candidate_commit']==scope['candidate_commit'] and preview['reviewers']==list('abcdef')
root=pathlib.Path.cwd(); (root/'.shark').mkdir(exist_ok=True)
if os.environ.get('TC004_DRIFT','yes') == 'yes': pathlib.Path(os.environ['TC004_SOURCE'],'candidate.go').write_text('package p\n// source drift\n')
identity={'commit':scope['candidate_commit'],'tree':scope['candidate_tree'],'diff_sha256':scope['diff_sha256'],'repair_plan_sha256':scope['repair_plan_sha256']}
angles={name:{'review_contract_version':3,'candidate_identity':identity,'reviewed_files':list(scope['changed_files'])+list(preview.get('successor_only_paths',[])),'findings':[]} for name in 'abcdef'}
for name,units in preview['carry_units'].items():
    carried={unit['path'] for unit in units}
    angles[name]['reviewed_files']=[path for path in scope['changed_files'] if path not in carried]+list(preview.get('successor_only_paths',[]))
    angles[name]['carried_units']=units; angles[name]['cross_file_fresh']=True
decisions={'review_contract_version':3,'candidate_identity':identity,'reviewed_files':scope['changed_files'],'findings':[]}
if os.environ.get('TC004_FINDING') == 'yes':
    finding={'file':'candidate.go','line':1,'severity':'blocker','rule':'BUG','summary':'incorrect','diagnosis':'wrong result','impact':'caller fails','evidence':'observed','related_files':['impact.go']}
    angles['a']['findings']=[finding]
    decisions['findings']=[dict(finding, origin='a', finding_id='F-1', disposition='open', reason='confirmed')]
encode=lambda value:json.dumps(value,separators=(',',':')).encode()
angle,decision=encode(angles),encode(decisions)
hash=lambda data:hashlib.sha256(data).hexdigest()
outcome=os.environ.get('TC004_OUTCOME','pass'); verdict=outcome.upper()
report=('# Review\n**Runner metadata:** \x60runner_mode=canonical-six-angle\x60 \x60specialists_completed=6\x60 \x60consolidator_completed=True\x60\n'
  +'**Base commit:** \x60'+scope['base_commit']+'\x60\n**Candidate:** \x60'+scope['candidate_commit']+'\x60 · **Tree:** \x60'+scope['candidate_tree']+'\x60 · **Diff SHA-256:** \x60'+scope['diff_sha256']+'\x60\n'
  +'**Repair plan SHA-256:** \x60'+scope['repair_plan_sha256']+'\x60\n**Retained scope SHA-256:** \x60'+hash(scope_bytes)+'\x60\n'
  +'**Review decisions SHA-256:** \x60'+hash(decision)+'\x60 · **Angle results SHA-256:** \x60'+hash(angle)+'\x60\n**Verdict:** '+verdict+'\n---\n'
  +'Scope: all candidate files and related callers were inspected. Findings: no defects were found in the complete review. VERDICT: '+verdict+'\n').encode()
refs=[{'kind':'bug_repair_plan','pointer':'docs/plan/bugs/B001.repair-plan.md','summary':'sha256:'+scope['repair_plan_sha256']}, {'kind':'bug_review_baseline','pointer':scope['base_commit']}]
for kind,name,data in [('bug_review_scope','scope.json',scope_bytes),('bug_review_report','report.md',report),('bug_review_angles','angles.json',angle),('bug_review_decisions','decisions.json',decision)]:
    (root/'.shark'/name).write_bytes(data)
    refs.append({'kind':kind,'pointer':'.shark/'+name,'summary':'sha256:'+hash(data)})
envelope={'kind':'final','recommended_outcome':outcome,'evidence':refs,'gate_result':{'schema_version':1,'summary':'checked'}}
if os.environ.get('TC004_GATE_FINDING') == 'yes':
    envelope['gate_result']['findings']=[{'severity':'minor','class_key':'own','class_statement':'own issue','fingerprint':'own','disposition':'fixed'}]
pathlib.Path(os.environ['TC004_RESULT']).write_text(json.dumps(envelope))
print(json.dumps(envelope))
`

func TestTC004DispatchCapturesAndQARejectsSourceDrift(t *testing.T) {
	t.Parallel()
	f := prepareTC001CompleteReview(t)
	f.shark("release", "B001", "--session", "fixture-session")
	tc004PauseWorkflow(t, f)
	require.NoError(t, os.WriteFile(filepath.Join(f.project, "candidate.go"), []byte("package p\n// frozen\n"), 0600))
	tools := t.TempDir()
	require.NoError(t, os.WriteFile(filepath.Join(tools, "codex"), []byte(tc004Provider), 0700))
	selection := filepath.Join(t.TempDir(), "paths.json")
	require.NoError(t, os.WriteFile(selection, []byte(`["candidate.go"]`), 0600))
	skill, err := filepath.Abs("../../skills/shark-rider/skills/deep-review")
	require.NoError(t, err)
	resultPath := filepath.Join(t.TempDir(), "result.json")
	cmd := exec.Command(f.binary, "run", "B001", "--harness", "codex", "--candidate-paths-file", selection, "--db", f.dbPath, "--json")
	cmd.Dir = f.project
	cmd.Env = append(os.Environ(), "PATH="+tools+string(os.PathListSeparator)+os.Getenv("PATH"), "DEEP_REVIEW_SKILL_DIR="+skill, "TC004_SOURCE="+f.project, "TC004_RESULT="+resultPath)
	output, err := cmd.CombinedOutput()
	require.NoError(t, err, string(output))
	runDir, receipt := tc004FindCapture(t, f.project)
	t.Cleanup(func() { tc004RemoveSnapshot(f.project, receipt.CandidateRoot) })
	coverage, exists, err := gaterun.ReadReviewCoverage(runDir)
	require.NoError(t, err)
	require.True(t, exists, string(output))
	require.NotEmpty(t, coverage.CaptureDigest)
	tc004AssertPreviewDrift(t, f, runDir, receipt)
	data, err := os.ReadFile(resultPath)
	require.NoError(t, err)
	var env map[string]any
	require.NoError(t, json.Unmarshal(data, &env))
	require.Equal(t, "pass", env["recommended_outcome"])
	tc004AssertQADrift(t, f, resultPath, receipt)
}

func tc004AssertPreviewDrift(t *testing.T, f *bugPlanApprovalFixture, runDir string, receipt *gaterun.CaptureReceipt) {
	t.Helper()
	entriesBefore, err := os.ReadDir(runDir)
	require.NoError(t, err)
	previewData := f.shark("run", "B001", "--review-preview", receipt.RunID)
	var preview struct {
		FreshCount   int  `json:"fresh_count"`
		CarriedCount int  `json:"carried_count"`
		SourceDrift  bool `json:"source_drift"`
	}
	require.NoError(t, json.Unmarshal(previewData, &preview))
	require.GreaterOrEqual(t, preview.FreshCount, 1)
	require.Zero(t, preview.CarriedCount)
	require.True(t, preview.SourceDrift)
	after, err := os.ReadDir(runDir)
	require.NoError(t, err)
	require.Len(t, after, len(entriesBefore))
}

func tc004AssertQADrift(t *testing.T, f *bugPlanApprovalFixture, resultPath string, receipt *gaterun.CaptureReceipt) {
	t.Helper()
	f.shark("claim", "B001", "--session", "qa-session", "--by", "test")
	qa := func(run string) ([]byte, error) {
		cmd := exec.Command(f.binary, "run", "B001", "--apply-result", resultPath, "--run-id", run, "--session", "qa-session", "--workdir", receipt.CandidateRoot, "--db", f.dbPath, "--json")
		cmd.Dir = f.project
		return cmd.CombinedOutput()
	}
	qaOut, qaErr := qa("qa-drift")
	require.Error(t, qaErr, string(qaOut))
	require.Contains(t, strings.ToLower(string(qaOut)), "source changed")
	require.NoError(t, os.WriteFile(filepath.Join(f.project, "candidate.go"), []byte("package p\n// frozen\n"), 0600))
	qaOut, qaErr = qa("qa-matched")
	require.NoError(t, qaErr, string(qaOut))
}
