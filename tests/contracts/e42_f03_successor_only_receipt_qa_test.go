package contracts

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/jwwelbor/shark-task-manager/internal/db"
	"github.com/jwwelbor/shark-task-manager/internal/gaterun"
	"github.com/stretchr/testify/require"
)

func TestE42F03_SuccessorOnlyFailedReceiptWithheldAndQAReplayRejectsOlderOmission(t *testing.T) {
	t.Parallel()
	for _, shapeIdx := range []int{1, 2} {
		shape := tc005SuccessorOnlyShapes()[shapeIdx]
		t.Run(shape.name+"/withheld-on-omission", func(t *testing.T) {
			t.Parallel()
			assertTC005FailedReceiptOutcome(t, shape, false)
		})
		t.Run(shape.name+"/issued-when-covered", func(t *testing.T) {
			t.Parallel()
			assertTC005FailedReceiptOutcome(t, shape, true)
		})
	}
	t.Run("qa-replay-prefix-deletion", func(t *testing.T) {
		t.Parallel()
		assertTC005QAReplayRejectsPreFixOmission(t, false)
	})
	t.Run("qa-replay-prefix-detected-rename", func(t *testing.T) {
		t.Parallel()
		assertTC005QAReplayRejectsPreFixOmission(t, true)
	})
}

func assertTC005FailedReceiptOutcome(t *testing.T, shape tc005SuccessorOnlyShape, covered bool) {
	t.Helper()
	x := tc004NewLifecycle(t)
	shape.setupPred(t, x)
	seed, credit := x.run(t, "first", "fail", nil)
	x.develop(t, "fail-dev")
	shape.setupSucc(t, x)
	if shape.name == "detected-rename" {
		status := tc009Git(t, x.f.project, nil, "diff", "--name-status", "--find-renames", seed.CandidateCommit, "HEAD")
		require.Contains(t, status, "R100\tpre_temp.go\tmoved_temp.go")
	}
	require.NoError(t, os.WriteFile(filepath.Join(x.f.project, "candidate.go"), []byte("package p\n// successor fail\n"), 0600))
	units := x.unitManifest(t, seed, credit, "other.go")
	if covered {
		installTC005NativeWriterProvider(t, x, "all", shape.targetPath)
		second, coverage := x.run(t, "second", "fail", units)
		require.NotNil(t, coverage, "covered failed review must earn a ReviewCoverage receipt")
		require.Equal(t, second.RunID, coverage.RunID)
		return
	}
	assertTC005FailedReceiptWithheld(t, x, shape.targetPath, units)
}

func assertTC005FailedReceiptWithheld(t *testing.T, x *tc004Lifecycle, targetPath string, units []byte) {
	t.Helper()
	installTC005NativeWriterProvider(t, x, "none", targetPath)
	secondDir, second, obs := tc005RunOmissionAttempt(t, x, units, "fail")
	assertTC005WriterObservation(t, obs, targetPath, "none")
	x.f.shark("claim", "B001", "--session", second.SessionID, "--by", "test")
	forged := tc005ForgeMissingSuccessorOnlyEnvelope(t, x.f, second, "none", targetPath, "fail")
	apply := exec.Command(x.f.binary, "run", "B001", "--apply-result", forged, "--run-id", second.RunID, "--session", second.SessionID, "--workdir", second.CandidateRoot, "--db", x.f.dbPath, "--json")
	apply.Dir = x.f.project
	applyOut, applyErr := apply.CombinedOutput()
	require.NoError(t, applyErr, string(applyOut))
	require.Contains(t, string(x.f.shark("get", "B001")), `"development"`)
	_, hasReceipt, err := gaterun.ReadReviewCoverage(secondDir)
	require.NoError(t, err)
	require.False(t, hasReceipt, "incomplete failed review must not earn a ReviewCoverage receipt")
}

func assertTC005QAReplayRejectsPreFixOmission(t *testing.T, rename bool) {
	t.Helper()
	f := prepareTC001CompleteReview(t)
	predPath, deltaPaths, missing := setupPreFixQARepo(t, f, rename)
	priorCommit := tc009Git(t, f.project, nil, "rev-parse", "HEAD")
	priorTree := tc009Git(t, f.project, nil, "rev-parse", "HEAD^{tree}")
	writeTC001ReviewResult(t, f, "pass")
	tc003PreservePredecessor(t, f)
	f.shark("run", "B001", "--apply-result", f.resultPath, "--run-id", "pred-qa-seed", "--session", "fixture-session")
	predDir, err := gaterun.RunDir(f.project, "pred-qa-seed")
	require.NoError(t, err)
	predState, exists, err := gaterun.LoadOperationState(predDir)
	require.NoError(t, err)
	require.True(t, exists)
	tc003ConfigureSuccessfulQAReturn(t, f)
	commitPreFixSuccessor(t, f, rename, predPath, priorCommit)
	tc003WriteSuccessor(t, f, priorCommit, priorTree, "pred-qa-seed", predState.OperationDigest, 2)
	tc005PatchSuccessorDeltaOnly(t, f, priorCommit, priorTree, deltaPaths)
	tc005SeedPreFixAcceptedCodeReview(t, f, "pre-fix-accepted", priorCommit, priorTree, "pred-qa-seed", predState.OperationDigest)

	qaCmd := exec.Command(f.binary, "run", "B001", "--apply-result", tc005BuildQAPassEnvelope(t, f), "--run-id", "qa-reject-old", "--session", "fixture-session", "--db", f.dbPath, "--json")
	qaCmd.Dir = f.project
	qaOut, qaErr := qaCmd.CombinedOutput()
	require.Error(t, qaErr, string(qaOut))
	var qaResp struct {
		Message string `json:"message"`
	}
	require.NoError(t, json.Unmarshal(qaOut, &qaResp), string(qaOut))
	require.Contains(t, qaResp.Message, fmt.Sprintf("coverage incomplete: missing %q", missing))
}

func setupPreFixQARepo(t *testing.T, f *bugPlanApprovalFixture, rename bool) (string, []string, string) {
	t.Helper()
	require.NoError(t, os.WriteFile(filepath.Join(f.project, "other.go"), []byte("package p\n"), 0600))
	if rename {
		content := "package p\n// pred line 1\n// pred line 2\nfunc pred() {}\n"
		require.NoError(t, os.WriteFile(filepath.Join(f.project, "pre_temp.go"), []byte(content), 0600))
		commitCC044Files(t, f.project, "other.go", "pre_temp.go")
		return "pre_temp.go", []string{"candidate.go", "moved_temp.go"}, "pre_temp.go"
	}
	require.NoError(t, os.WriteFile(filepath.Join(f.project, "temp.go"), []byte("package p\n// pred\n"), 0600))
	commitCC044Files(t, f.project, "other.go", "temp.go")
	return "temp.go", []string{"candidate.go", "temp.go"}, "temp.go"
}

func commitPreFixSuccessor(t *testing.T, f *bugPlanApprovalFixture, rename bool, predPath, priorCommit string) {
	t.Helper()
	if rename {
		tc007CommitRemoval(t, f.project, "mv", predPath, "moved_temp.go")
		require.NoError(t, os.WriteFile(filepath.Join(f.project, "candidate.go"), []byte("package p\n// renamed\n"), 0600))
		commitCC044Files(t, f.project, "candidate.go")
		status := tc009Git(t, f.project, nil, "diff", "--name-status", "--find-renames", priorCommit, "HEAD")
		require.Contains(t, status, "R100\tpre_temp.go\tmoved_temp.go")
		return
	}
	tc007CommitRemoval(t, f.project, "rm", predPath)
	require.NoError(t, os.WriteFile(filepath.Join(f.project, "candidate.go"), []byte("package p\n// restored\n"), 0600))
	commitCC044Files(t, f.project, "candidate.go")
}

func tc005SeedPreFixAcceptedCodeReview(t *testing.T, f *bugPlanApprovalFixture, runID, prior, tree, predRun, predDigest string) {
	t.Helper()
	resBytes, err := os.ReadFile(f.resultPath)
	require.NoError(t, err)
	dir, err := gaterun.RunDir(f.project, runID)
	require.NoError(t, err)
	_, err = gaterun.CreateResult(dir, resBytes)
	require.NoError(t, err)
	digestBytes, err := gaterun.ComputeBoundOperationDigest("B001", "bug", "code_review", "code_review", resBytes, "", "", "")
	require.NoError(t, err)
	_, err = gaterun.CreateIdentity(dir, gaterun.RunIdentity{RunID: runID, EntityKey: "B001", EntityType: "bug", SourceStatus: "code_review", Gate: "code_review", OperationDigest: digestBytes})
	require.NoError(t, err)
	state := gaterun.NewOperationState(runID, "B001", "bug", "code_review", "code_review", digestBytes)
	state.AdmissionVersion = 1
	require.NoError(t, state.MarkPersistenceComplete())
	require.NoError(t, state.MarkTransitionApplied())
	require.NoError(t, state.Save(dir))
	tc003SeedSuccessorCapture(t, f, runID, prior, tree, predRun, predDigest)
	tc005RecordPreFixDBTransition(t, f.dbPath, runID, digestBytes)
	tc005RecordPreFixCoverage(t, f.project, dir, runID, digestBytes, resBytes)
}

func tc005RecordPreFixDBTransition(t *testing.T, dbPath, runID, digestBytes string) {
	t.Helper()
	database, err := db.InitDB(dbPath)
	require.NoError(t, err)
	defer func() { require.NoError(t, database.Close()) }()
	metaJSON := fmt.Sprintf(`{"gate":"code_review","outcome_key":"pass","role":"success","run_id":%q,"operation_digest":%q}`, runID, digestBytes)
	reason := fmt.Sprintf("gate code_review outcome pass run %s operation %s", runID, digestBytes)
	_, err = database.ExecContext(context.Background(), `INSERT INTO entity_notes (entity_type, entity_id, note_type, content, metadata)
		SELECT 'bug', id, 'review', ?, ? FROM bugs WHERE key = 'B001'`, reason, metaJSON)
	require.NoError(t, err)
	_, err = database.ExecContext(context.Background(), `INSERT INTO entity_history (entity_type, entity_id, from_status, to_status, changed_by, notes, forced)
		SELECT 'bug', id, 'code_review', 'qa', 'test', ?, 0 FROM bugs WHERE key = 'B001'`, reason)
	require.NoError(t, err)
	_, err = database.ExecContext(context.Background(), `UPDATE bugs SET status = 'qa' WHERE key = 'B001'`)
	require.NoError(t, err)
}

func tc005RecordPreFixCoverage(t *testing.T, project, dir, runID, digestBytes string, resBytes []byte) {
	t.Helper()
	var env map[string]any
	require.NoError(t, json.Unmarshal(resBytes, &env))
	refs := env["evidence"].([]any)
	digest := func(kind string) string {
		return strings.TrimPrefix(tc003Ref(t, refs, kind)["summary"].(string), "sha256:")
	}
	scopeData, err := os.ReadFile(filepath.Join(project, tc003Ref(t, refs, "bug_review_scope")["pointer"].(string)))
	require.NoError(t, err)
	var scope struct {
		BaseCommit      string `json:"base_commit"`
		CandidateCommit string `json:"candidate_commit"`
		CandidateTree   string `json:"candidate_tree"`
		DiffSHA256      string `json:"diff_sha256"`
		Plan            string `json:"repair_plan_sha256"`
	}
	require.NoError(t, json.Unmarshal(scopeData, &scope))
	_, err = gaterun.CreateReviewCoverage(dir, gaterun.ReviewCoverage{Version: 1, EntityKey: "B001", EntityType: "bug", Gate: "code_review", Outcome: "pass", SourceStatus: "code_review", RunID: runID, OperationDigest: digestBytes, Baseline: scope.BaseCommit, PlanDigest: scope.Plan, CandidateCommit: scope.CandidateCommit, CandidateTree: scope.CandidateTree, DiffDigest: scope.DiffSHA256, ScopeDigest: fmt.Sprintf("%x", sha256.Sum256(scopeData)), CaptureDigest: strings.Repeat("a", 64), AnglesDigest: digest("bug_review_angles"), DecisionsDigest: digest("bug_review_decisions")})
	require.NoError(t, err)
}
