package contracts

import (
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/jwwelbor/shark-task-manager/internal/gaterun"
	"github.com/stretchr/testify/require"
)

func tc003PathResolutionProvider(t *testing.T, primary, related string) string {
	t.Helper()
	provider := tc003GateFindingProvider(t, false, tc003LinkedLink)
	require.Contains(t, provider, "'file':'candidate.go'")
	require.Contains(t, provider, "'related_files':['impact.go']")
	changed := strings.Replace(provider, "'file':'candidate.go'", "'file':'"+primary+"'", 1)
	changed = strings.Replace(changed, "'related_files':['impact.go']", "'related_files':"+related, 1)
	return changed
}

func tc003RunFirstFailure(t *testing.T, x *tc004Lifecycle, wantReceipt bool) (string, *gaterun.CaptureReceipt) {
	t.Helper()
	result := filepath.Join(t.TempDir(), "first.json")
	tc004RunProvider(t, x.f, x.tools, x.skill, x.paths, "", result, "fail", "")
	dir, receipt := tc004FindCapture(t, x.f.project, x.runs...)
	x.runs = append(x.runs, receipt.RunID)
	t.Cleanup(func() { tc004RemoveSnapshot(x.f.project, receipt.CandidateRoot) })
	_, exists, err := gaterun.ReadReviewCoverage(dir)
	require.NoError(t, err)
	require.Equal(t, wantReceipt, exists)
	require.Contains(t, string(x.f.shark("get", "B001")), `"development"`)
	return dir, receipt
}

func TestE42F03_FindingScopeRequiresResolvableGitPaths(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name, primary, related string
		wantReceipt            bool
		wantCarried            int
	}{
		{name: "known primary control", primary: "candidate.go", related: "[]", wantReceipt: true, wantCarried: 1},
		{name: "unknown primary", primary: "unresolved-review-path.go", related: "[]"},
		{name: "unknown related", primary: "candidate.go", related: "['unresolved-review-path.go']"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			x := tc004NewLifecycle(t)
			provider := tc003PathResolutionProvider(t, tc.primary, tc.related)
			require.NoError(t, os.WriteFile(filepath.Join(x.tools, "codex"), []byte(provider), 0700))
			_, first := tc003RunFirstFailure(t, x, tc.wantReceipt)
			var units []byte
			if coverage, exists, err := gaterun.ReadReviewCoverage(filepath.Join(x.f.project, ".shark", "runs", first.RunID)); err == nil && exists {
				units = x.unitManifest(t, first, coverage, "other.go")
			}
			x.develop(t, "path-res-dev")
			require.NoError(t, os.WriteFile(filepath.Join(x.f.project, "candidate.go"), []byte("package p\n// successor\n"), 0600))
			_, _ = x.run(t, "successor", "pass", units)
			require.Equal(t, tc.wantCarried, x.preview(t, "successor").CarriedCount)
			if tc.wantCarried == 1 {
				tc002AssertPreviewUnit(t, x.rounds["successor"].preview, "other.go", "carried", "")
			} else {
				tc002AssertPreviewUnit(t, x.rounds["successor"].preview, "other.go", "fresh", "no declared closed inputs")
			}
			tc002ApplyQA(t, x, "successor", "pass", "path-res-qa")
		})
	}
}

func TestE42F03_CurrentPassRejectsUnresolvableV3Finding(t *testing.T) {
	t.Parallel()
	x := tc004NewLifecycle(t)
	provider := tc003PathResolutionProvider(t, "candidate.go", "['unresolved-review-path.go']")
	provider = strings.Replace(provider, "disposition='open', reason='confirmed'", "disposition='refuted', reason='disproved by evidence'", 1)
	provider = strings.Replace(provider, "if os.environ.get('TC004_FINDING') == 'yes':\n    finding", "if True:\n    finding", 1)
	require.Contains(t, provider, "disposition='refuted'")
	require.NoError(t, os.WriteFile(filepath.Join(x.tools, "codex"), []byte(provider), 0700))
	result := filepath.Join(t.TempDir(), "result.json")
	cmd := exec.Command(x.f.binary, "run", "B001", "--harness", "codex", "--candidate-paths-file", x.paths, "--db", x.f.dbPath, "--json")
	cmd.Dir = x.f.project
	cmd.Env = append(os.Environ(), "PATH="+x.tools+string(os.PathListSeparator)+os.Getenv("PATH"), "DEEP_REVIEW_SKILL_DIR="+x.skill, "TC004_SOURCE="+x.f.project, "TC004_RESULT="+result, "TC004_OUTCOME=pass", "TC004_DRIFT=no", "TC004_FINDING=no")
	out, err := cmd.CombinedOutput()
	require.NoError(t, err, string(out))
	require.Contains(t, string(out), `"outcome": "failed"`)
	dir, receipt := tc004FindCapture(t, x.f.project, x.runs...)
	t.Cleanup(func() { tc004RemoveSnapshot(x.f.project, receipt.CandidateRoot) })
	_, exists, err := gaterun.ReadReviewCoverage(dir)
	require.NoError(t, err)
	require.False(t, exists)
	x.f.shark("claim", "B001", "--session", receipt.SessionID, "--by", "test")
	apply := exec.Command(x.f.binary, "run", "B001", "--apply-result", result, "--run-id", receipt.RunID, "--session", receipt.SessionID, "--workdir", receipt.CandidateRoot, "--db", x.f.dbPath, "--json")
	apply.Dir = x.f.project
	detail, applyErr := apply.CombinedOutput()
	require.Error(t, applyErr, string(detail))
	require.Contains(t, strings.ToLower(string(detail)), "unresolvable in bound scope")
}

func TestE42F03_HistoricalUnresolvablePredecessorRejectsCarryWithDelta(t *testing.T) {
	t.Parallel()
	f := prepareTC001CompleteReview(t)
	tc003ConfigureSuccessfulQAReturn(t, f)
	require.NoError(t, os.WriteFile(filepath.Join(f.project, "other.go"), []byte("package p\n"), 0600))
	commitCC044Files(t, f.project, "other.go")
	prior, tree := tc009Git(t, f.project, nil, "rev-parse", "HEAD"), tc009Git(t, f.project, nil, "rev-parse", "HEAD^{tree}")
	writeTC001ReviewResult(t, f, "fail", true)
	tc003SetResultUnresolvedPath(t, f)
	f.shark("run", "B001", "--apply-result", f.resultPath, "--run-id", "pre-fix-fail", "--session", "fixture-session")
	firstDir, err := gaterun.RunDir(f.project, "pre-fix-fail")
	require.NoError(t, err)
	_, exists, err := gaterun.ReadReviewCoverage(firstDir)
	require.NoError(t, err)
	require.False(t, exists, "F1 must prevent failed receipt issuance for unresolved path")
	tc003SeedHistoricalPreFixCoverage(t, f, firstDir, "pre-fix-fail")
	f.write("pass")
	f.shark("run", "B001", "--apply-result", f.resultPath, "--run-id", "hist-dev", "--session", "fixture-session")
	require.NoError(t, os.WriteFile(filepath.Join(f.project, "candidate.go"), []byte("package p\n// successor\n"), 0600))
	commitCC044Files(t, f.project, "candidate.go")
	id, exists, err := gaterun.ReadIdentity(firstDir)
	require.NoError(t, err)
	require.True(t, exists)
	tc003WriteSuccessor(t, f, prior, tree, "pre-fix-fail", id.OperationDigest, 2)
	tc003SeedSuccessorCapture(t, f, "hist-successor", prior, tree, "pre-fix-fail", id.OperationDigest)
	cmd := exec.Command(f.binary, "run", "B001", "--apply-result", f.resultPath, "--run-id", "hist-successor", "--session", "fixture-session", "--db", f.dbPath, "--json")
	cmd.Dir = f.project
	out, applyErr := cmd.CombinedOutput()
	require.Error(t, applyErr, string(out))
	require.Contains(t, strings.ToLower(string(out)), "unknown finding scope in review history")
}

func tc003SetResultUnresolvedPath(t *testing.T, f *bugPlanApprovalFixture) {
	t.Helper()
	data, err := os.ReadFile(f.resultPath)
	require.NoError(t, err)
	var env map[string]any
	require.NoError(t, json.Unmarshal(data, &env))
	refs := env["evidence"].([]any)
	scopeRef, angleRef, decisionRef, reportRef := tc003Ref(t, refs, "bug_review_scope"), tc003Ref(t, refs, "bug_review_angles"), tc003Ref(t, refs, "bug_review_decisions"), tc003Ref(t, refs, "bug_review_report")
	moveRef := func(ref map[string]any, name string) string {
		old := filepath.Join(f.project, ref["pointer"].(string))
		dst := filepath.Join(f.project, ".shark", "pre-fix-"+name)
		b, err := os.ReadFile(old)
		require.NoError(t, err)
		require.NoError(t, os.WriteFile(dst, b, 0600))
		ref["pointer"] = ".shark/pre-fix-" + name
		return dst
	}
	moveRef(scopeRef, "scope.json")
	anglePath, decisionPath, reportPath := moveRef(angleRef, "angles.json"), moveRef(decisionRef, "decisions.json"), moveRef(reportRef, "report.md")
	angles, decisions := tc003ReadJSON(t, anglePath), tc003ReadJSON(t, decisionPath)
	angles["a"].(map[string]any)["findings"].([]any)[0].(map[string]any)["related_files"] = []string{"unresolved-review-path.go"}
	decisions["findings"].([]any)[0].(map[string]any)["related_files"] = []string{"unresolved-review-path.go"}
	ab, _ := json.Marshal(angles)
	db, _ := json.Marshal(decisions)
	ah := tc003WriteArtifact(t, anglePath, ab, angleRef)
	dh := tc003WriteArtifact(t, decisionPath, db, decisionRef)
	report, err := os.ReadFile(reportPath)
	require.NoError(t, err)
	lines := strings.Split(string(report), "\n")
	for i, line := range lines {
		if strings.Contains(line, "Review decisions SHA-256:") {
			lines[i] = fmt.Sprintf("**Review decisions SHA-256:** `%s` · **Angle results SHA-256:** `%s`", dh, ah)
		}
	}
	tc003WriteArtifact(t, reportPath, []byte(strings.Join(lines, "\n")), reportRef)
	env["gate_result"].(map[string]any)["findings"] = []any{map[string]any{"severity": "blocker", "class_key": "bug", "class_statement": "bug", "fingerprint": "b-1", "disposition": "open", "review_finding_ids": []string{"F-1"}}}
	out, err := json.Marshal(env)
	require.NoError(t, err)
	require.NoError(t, os.WriteFile(f.resultPath, out, 0600))
}

func tc003SeedHistoricalPreFixCoverage(t *testing.T, f *bugPlanApprovalFixture, dir, runID string) {
	t.Helper()
	resBytes, err := os.ReadFile(f.resultPath)
	require.NoError(t, err)
	var env map[string]any
	require.NoError(t, json.Unmarshal(resBytes, &env))
	refs := env["evidence"].([]any)
	scopeRef := tc003Ref(t, refs, "bug_review_scope")
	scopeData, err := os.ReadFile(filepath.Join(f.project, scopeRef["pointer"].(string)))
	require.NoError(t, err)
	var scope struct {
		BaseCommit      string `json:"base_commit"`
		CandidateCommit string `json:"candidate_commit"`
		CandidateTree   string `json:"candidate_tree"`
		DiffSHA256      string `json:"diff_sha256"`
		Plan            string `json:"repair_plan_sha256"`
	}
	require.NoError(t, json.Unmarshal(scopeData, &scope))
	id, exists, err := gaterun.ReadIdentity(dir)
	require.NoError(t, err)
	require.True(t, exists)
	digest := func(kind string) string {
		return strings.TrimPrefix(tc003Ref(t, refs, kind)["summary"].(string), "sha256:")
	}
	_, err = gaterun.CreateReviewCoverage(dir, gaterun.ReviewCoverage{
		Version: 1, EntityKey: "B001", EntityType: "bug", Gate: "code_review", Outcome: "fail", SourceStatus: "code_review",
		RunID: runID, OperationDigest: id.OperationDigest, Baseline: scope.BaseCommit, PlanDigest: scope.Plan,
		CandidateCommit: scope.CandidateCommit, CandidateTree: scope.CandidateTree, DiffDigest: scope.DiffSHA256,
		ScopeDigest: fmt.Sprintf("%x", sha256.Sum256(scopeData)), AnglesDigest: digest("bug_review_angles"), DecisionsDigest: digest("bug_review_decisions"),
	})
	require.NoError(t, err)
}

func tc003SeedSuccessorCapture(t *testing.T, f *bugPlanApprovalFixture, runID, prior, tree, predRun, predDigest string) {
	t.Helper()
	succDir, err := gaterun.RunDir(f.project, runID)
	require.NoError(t, err)
	unit := map[string]any{"version": 2, "path": "other.go", "obligation": "file_local", "inputs": []string{}, "dynamic_lookup": false, "predecessor_commit": prior, "predecessor_run_id": predRun, "predecessor_operation_digest": predDigest}
	unitsMap := map[string]any{}
	for _, a := range []string{"a", "b", "c", "d", "e", "f"} {
		unitsMap[a] = []any{unit}
	}
	unitsBytes, err := json.Marshal(unitsMap)
	require.NoError(t, err)
	_, err = gaterun.CreateCaptureUnits(succDir, unitsBytes)
	require.NoError(t, err)
	cur, curTree := tc009Git(t, f.project, nil, "rev-parse", "HEAD"), tc009Git(t, f.project, nil, "rev-parse", "HEAD^{tree}")
	h := strings.Repeat("a", 64)
	_, err = gaterun.CreateCaptureReceipt(succDir, gaterun.CaptureReceipt{
		Version: 1, RunID: runID, EntityKey: "B001", EntityType: "bug", SessionID: "fixture-session",
		Gate: "code_review", SourceStatus: "code_review", SourceRoot: f.project, CandidateRoot: f.project,
		SourceCommit: cur, CandidateCommit: cur, CandidateTree: curTree, Baseline: f.baseline,
		PlanDigest: h, ScopeDigest: h, PathsDigest: h, UnitsDigest: fmt.Sprintf("%x", sha256.Sum256(unitsBytes)),
		IndexDigest: h, InventoryDigest: h, PredecessorRun: predRun, PredecessorOperation: predDigest,
		PredecessorCommit: prior, PredecessorTree: tree, PredecessorSource: prior,
	})
	require.NoError(t, err)
}

func TestE42F03_LinkedFindingComparisonWorkSharesTreeReads(t *testing.T) {
	x := tc004NewLifecycle(t)
	provider := tc003PathResolutionProvider(t, "candidate.go", "['impact.go']")
	require.NoError(t, os.WriteFile(filepath.Join(x.tools, "codex"), []byte(provider), 0700))
	seed, coverage := x.run(t, "first", "fail", nil)
	x.develop(t, "bounded-link-dev")
	require.NoError(t, os.WriteFile(filepath.Join(x.f.project, "candidate.go"), []byte("package p\n// successor\n"), 0600))
	units := x.unitManifest(t, seed, coverage, "other.go")
	log := filepath.Join(t.TempDir(), "linked-work.jsonl")
	t.Setenv("SHARK_OTEL_ENABLED", "true")
	t.Setenv("SHARK_LOG_LEVEL", "debug")
	t.Setenv("SHARK_LOG_FORMAT", "json")
	t.Setenv("SHARK_LOG_FILE", log)
	successor, _ := x.run(t, "successor", "pass", units)
	require.Equal(t, 1, x.preview(t, "successor").CarriedCount)
	tc007AssertWork(t, log, "preview", successor.RunID, coverage.OperationDigest, []string{seed.CandidateTree, successor.CandidateTree}, 1)
	qaLog := filepath.Join(t.TempDir(), "linked-qa.jsonl")
	t.Setenv("SHARK_LOG_FILE", qaLog)
	tc002ApplyQA(t, x, "successor", "pass", "bounded-link-qa")
	tc007AssertWork(t, qaLog, "qa", successor.RunID, coverage.OperationDigest, []string{seed.CandidateTree, successor.CandidateTree}, 2)
}

type tc003BoundaryCase struct {
	name, primary, related string
	prepare                func(*testing.T, *tc004Lifecycle)
}

func tc003BoundaryCases() []tc003BoundaryCase {
	return []tc003BoundaryCase{
		{name: "unchanged dependency", primary: "candidate.go", related: "['go.mod']"},
		{name: "baseline deletion", primary: "go.mod", related: "[]", prepare: tc003PrepareBaselineDeletion},
		{name: "baseline rename", primary: "scripts/check_file_length.go", related: "['scripts/moved.go']", prepare: tc003PrepareBaselineRename},
		{name: "predecessor restoration", primary: "temp.go", related: "[]", prepare: tc003PreparePredecessorRestoration},
	}
}

func tc003PrepareBaselineDeletion(t *testing.T, x *tc004Lifecycle) {
	t.Helper()
	tc007CommitRemoval(t, x.f.project, "rm", "go.mod")
	require.NoError(t, os.WriteFile(x.paths, []byte(`["candidate.go","other.go","impact.go","go.mod"]`), 0600))
}

func tc003PrepareBaselineRename(t *testing.T, x *tc004Lifecycle) {
	t.Helper()
	tc007CommitRemoval(t, x.f.project, "mv", "scripts/check_file_length.go", "scripts/moved.go")
	require.NoError(t, os.WriteFile(x.paths, []byte(`["candidate.go","other.go","impact.go","scripts/moved.go"]`), 0600))
}

func tc003PreparePredecessorRestoration(t *testing.T, x *tc004Lifecycle) {
	t.Helper()
	require.NoError(t, os.WriteFile(filepath.Join(x.f.project, "temp.go"), []byte("package p\n// pred only\n"), 0600))
	commitCC044Files(t, x.f.project, "temp.go")
	require.NoError(t, os.WriteFile(x.paths, []byte(`["candidate.go","other.go","impact.go","temp.go"]`), 0600))
	preview := filepath.Join(t.TempDir(), "seed.json")
	result := filepath.Join(t.TempDir(), "seed-result.json")
	tc004RunProvider(t, x.f, x.tools, x.skill, x.paths, "", result, "fail", preview)
	_, seedReceipt := tc004FindCapture(t, x.f.project, x.runs...)
	x.runs = append(x.runs, seedReceipt.RunID)
	t.Cleanup(func() { tc004RemoveSnapshot(x.f.project, seedReceipt.CandidateRoot) })
	x.develop(t, "seed-dev")
	tc007CommitRemoval(t, x.f.project, "rm", "temp.go")
	require.NoError(t, os.WriteFile(x.paths, []byte(`["candidate.go","other.go","impact.go"]`), 0600))
}

func TestE42F03_FindingScopePreservesValidBoundaryPaths(t *testing.T) {
	t.Parallel()
	for _, tc := range tc003BoundaryCases() {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			x := tc004NewLifecycle(t)
			if tc.prepare != nil {
				tc.prepare(t, x)
			}
			provider := tc003PathResolutionProvider(t, tc.primary, tc.related)
			require.NoError(t, os.WriteFile(filepath.Join(x.tools, "codex"), []byte(provider), 0700))
			first, coverage := x.run(t, "first", "fail", nil)
			require.NotEmpty(t, coverage.OperationDigest)
			x.develop(t, "boundary-dev")
			require.NoError(t, os.WriteFile(filepath.Join(x.f.project, "candidate.go"), []byte("package p\n// successor\n"), 0600))
			_, _ = x.run(t, "successor", "pass", x.unitManifest(t, first, coverage, "other.go"))
			var parsed tc004Preview
			data, err := os.ReadFile(x.rounds["successor"].preview)
			require.NoError(t, err)
			require.NoError(t, json.Unmarshal(data, &parsed))
			require.Equal(t, 1, parsed.CarriedCount)
			tc002AssertPreviewUnit(t, x.rounds["successor"].preview, "other.go", "carried", "")
			tc002ApplyQA(t, x, "successor", "pass", "boundary-qa")
		})
	}
}
