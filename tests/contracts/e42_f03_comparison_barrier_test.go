package contracts

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"testing"

	"github.com/jwwelbor/shark-task-manager/internal/db"
	"github.com/jwwelbor/shark-task-manager/internal/gaterun"
	"github.com/stretchr/testify/require"
)

func TestComparisonBarriersEnforceRenameAndRestore(t *testing.T) {
	t.Parallel()
	for _, mode := range []string{"eligible-control", "unlinked-control", "forced", "invalid-retained-coverage"} {
		t.Run(mode, func(t *testing.T) {
			t.Parallel()
			x := setupUnlinkedSuccessorLifecycle(t)
			first, coverage := seedComparisonBarrierRound(t, x, mode)
			x.develop(t, "barrier-dev")
			applyComparisonBarrierFault(t, x, first, mode)
			prepareRenameAndRestoreCandidate(t, x, "barrier-successor")
			if mode == "forced" || mode == "invalid-retained-coverage" {
				rejectOmittedPreTempRound(t, x, x.unitManifest(t, first, coverage, "other.go"))
			}
			receipt, _ := x.run(t, "successor", "pass", x.unitManifest(t, first, coverage, "other.go"))
			assertComparisonBarrierOutcome(t, x, first, receipt, mode)
			tc002ApplyQA(t, x, "successor", "pass", "barrier-qa")
		})
	}
}

func TestUnverifiableImmediateComparisonFailsClosedAndQARejectsIncompleteHistorical(t *testing.T) {
	t.Parallel()
	t.Run("unverifiable-immediate-comparison", func(t *testing.T) {
		t.Parallel()
		x := setupUnlinkedSuccessorLifecycle(t)
		first, coverage := x.run(t, "first", "fail", nil)
		x.develop(t, "broken-dev")
		dir := filepath.Join(x.f.project, ".shark", "runs", first.RunID)
		require.NoError(t, os.WriteFile(filepath.Join(dir, "capture-receipt.json"), []byte("{"), 0600))
		prepareRenameAndRestoreCandidate(t, x, "broken-successor")
		units := filepath.Join(t.TempDir(), "units.json")
		require.NoError(t, os.WriteFile(units, x.unitManifest(t, first, coverage, "other.go"), 0600))
		cmd := exec.Command(x.f.binary, "run", "B001", "--harness", "codex", "--candidate-paths-file", x.paths, "--review-units-file", units, "--db", x.f.dbPath, "--json")
		cmd.Dir = x.f.project
		cmd.Env = append(os.Environ(), "PATH="+x.tools+string(os.PathListSeparator)+os.Getenv("PATH"), "DEEP_REVIEW_SKILL_DIR="+x.skill)
		out, err := cmd.CombinedOutput()
		require.NoError(t, err, string(out))
		require.Contains(t, string(out), `"outcome": "failed"`)
		require.Contains(t, string(out), `"stages_completed": 0`)
		require.Contains(t, string(out), "required predecessor comparison could not be verified")
	})
	t.Run("historical-qa-omitted-comparison", func(t *testing.T) {
		t.Parallel()
		x := setupUnlinkedSuccessorLifecycle(t)
		_, _ = x.run(t, "first", "fail", nil)
		x.develop(t, "hist-dev")
		x.f.shark("status", "set", "B001", "development", "--force", "--reason", "force before historical omission")
		x.develop(t, "hist-forced-dev")
		prepareRenameAndRestoreCandidate(t, x, "hist-successor")
		seedHistoricalPostForceAcceptedWithoutDelta(t, x)
		x.f.shark("claim", "B001", "--session", "hist-qa", "--by", "test")
		qa := exec.Command(x.f.binary, "run", "B001", "--apply-result", tc005BuildQAPassEnvelope(t, x.f), "--run-id", "hist-qa", "--session", "hist-qa", "--db", x.f.dbPath, "--json")
		qa.Dir = x.f.project
		qaOut, qaErr := qa.CombinedOutput()
		require.Error(t, qaErr, string(qaOut))
		require.Contains(t, string(qaOut), "missing required predecessor comparison")
	})
}

func seedComparisonBarrierRound(t *testing.T, x *tc004Lifecycle, mode string) (*gaterun.CaptureReceipt, *gaterun.ReviewCoverage) {
	t.Helper()
	if mode == "unlinked-control" {
		return runUnlinkedSeedRound(t, x)
	}
	return x.run(t, "first", "fail", nil)
}

func applyComparisonBarrierFault(t *testing.T, x *tc004Lifecycle, first *gaterun.CaptureReceipt, mode string) {
	t.Helper()
	if mode == "forced" {
		x.f.shark("status", "set", "B001", "development", "--force", "--reason", "exercise forced review interval")
		x.develop(t, "barrier-forced-dev")
		return
	}
	if mode == "invalid-retained-coverage" {
		dir := filepath.Join(x.f.project, ".shark", "runs", first.RunID)
		require.NoError(t, os.WriteFile(filepath.Join(dir, "review-coverage.json"), []byte("{"), 0600))
	}
}

func assertComparisonBarrierOutcome(t *testing.T, x *tc004Lifecycle, first, receipt *gaterun.CaptureReceipt, mode string) {
	t.Helper()
	preview := readSuccessorOnlyPreview(t, x.rounds["successor"].preview)
	require.Equal(t, first.RunID, receipt.ComparisonRun)
	if mode == "eligible-control" {
		require.Equal(t, 1, preview.CarriedCount)
		require.Equal(t, first.RunID, receipt.PredecessorRun)
	} else {
		require.Zero(t, preview.CarriedCount)
		require.Empty(t, receipt.PredecessorRun)
	}
	require.Contains(t, preview.SuccessorOnlyPaths, "pre_temp.go")
	require.Contains(t, preview.SuccessorOnlyPaths, "restored.go")

	anglesData, err := os.ReadFile(filepath.Join(receipt.CandidateRoot, ".shark", "angles.json"))
	require.NoError(t, err)
	var angles map[string]struct {
		ReviewedFiles []string `json:"reviewed_files"`
	}
	require.NoError(t, json.Unmarshal(anglesData, &angles))
	require.Len(t, angles, 6)
	for _, angle := range angles {
		require.Contains(t, angle.ReviewedFiles, "pre_temp.go")
		require.Contains(t, angle.ReviewedFiles, "restored.go")
	}
}

func seedHistoricalPostForceAcceptedWithoutDelta(t *testing.T, x *tc004Lifecycle) {
	t.Helper()
	commitCC044Files(t, x.f.project, "candidate.go", "moved_temp.go")
	x.f.shark("status", "set", "B001", "code_review", "--force", "--reason", "historical accepted code review")
	writeTC001ReviewResult(t, x.f, "pass")
	resBytes, err := os.ReadFile(x.f.resultPath)
	require.NoError(t, err)
	runID := "hist-post-force"
	dir, err := gaterun.RunDir(x.f.project, runID)
	require.NoError(t, err)
	_, err = gaterun.CreateResult(dir, resBytes)
	require.NoError(t, err)
	digest, err := gaterun.ComputeBoundOperationDigest("B001", "bug", "code_review", "code_review", resBytes, "", "", "")
	require.NoError(t, err)
	_, err = gaterun.CreateIdentity(dir, gaterun.RunIdentity{RunID: runID, EntityKey: "B001", EntityType: "bug", SourceStatus: "code_review", Gate: "code_review", OperationDigest: digest})
	require.NoError(t, err)
	state := gaterun.NewOperationState(runID, "B001", "bug", "code_review", "code_review", digest)
	state.AdmissionVersion = 1
	require.NoError(t, state.MarkPersistenceComplete())
	require.NoError(t, state.MarkTransitionApplied())
	require.NoError(t, state.Save(dir))
	database, err := db.InitDB(x.f.dbPath)
	require.NoError(t, err)
	defer func() { require.NoError(t, database.Close()) }()
	metaJSON := fmt.Sprintf(`{"gate":"code_review","outcome_key":"pass","role":"success","run_id":%q,"operation_digest":%q,"record_kind":"gate_summary"}`, runID, digest)
	reason := fmt.Sprintf("gate code_review outcome pass run %s operation %s", runID, digest)
	_, err = database.ExecContext(context.Background(), `INSERT INTO entity_notes (entity_type, entity_id, note_type, content, metadata) SELECT 'bug', id, 'review', ?, ? FROM bugs WHERE key = 'B001'`, reason, metaJSON)
	require.NoError(t, err)
	_, err = database.ExecContext(context.Background(), `INSERT INTO entity_history (entity_type, entity_id, from_status, to_status, changed_by, notes, forced) SELECT 'bug', id, 'code_review', 'qa', 'test', ?, 0 FROM bugs WHERE key = 'B001'`, reason)
	require.NoError(t, err)
	_, err = database.ExecContext(context.Background(), `UPDATE bugs SET status = 'qa' WHERE key = 'B001'`)
	require.NoError(t, err)
}
