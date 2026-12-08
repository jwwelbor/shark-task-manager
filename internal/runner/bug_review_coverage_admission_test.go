package runner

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

	"github.com/jwwelbor/shark-task-manager/internal/gatepersist"
	"github.com/jwwelbor/shark-task-manager/internal/gaterun"
	"github.com/stretchr/testify/require"
)

func tc001ParentCoverageFixture(t *testing.T, outcome string) (*bugApprovalScenario, gatepersist.Request) {
	t.Helper()
	scenario := prepareBugApprovalScenario(t, "valid")
	root := scenario.root
	f, err := os.OpenFile(filepath.Join(root, ".git", "info", "exclude"), os.O_APPEND|os.O_WRONLY, 0600)
	require.NoError(t, err)
	_, err = f.WriteString("\n.shark/\n")
	require.NoError(t, err)
	require.NoError(t, f.Close())
	git := func(args ...string) []byte {
		out, runErr := exec.Command("git", append([]string{"-C", root}, args...)...).CombinedOutput()
		require.NoError(t, runErr, string(out))
		return out
	}
	require.NoError(t, os.WriteFile(filepath.Join(root, "a.go"), []byte("package sample\n"), 0600))
	git("add", "a.go")
	git("commit", "-m", "candidate")
	commit := strings.TrimSpace(string(git("rev-parse", "HEAD")))
	tree := strings.TrimSpace(string(git("rev-parse", "HEAD^{tree}")))
	diff := git("diff", "--no-ext-diff", "--binary", scenario.baseline, commit)
	scope := bugCandidateScope{ProjectRoot: root, RuntimeProject: ".", BaseCommit: scenario.baseline, CandidateCommit: commit, CandidateTree: tree, DiffSHA256: fmt.Sprintf("%x", sha256.Sum256(diff)), RepairPlanSHA256: fmt.Sprintf("%x", scenario.hash), ChangedFiles: reviewGitPaths{"a.go"}, ChangedFileCount: 1}
	plan := map[string]string{"kind": "bug_repair_plan", "pointer": "docs/plan/plan.md", "summary": fmt.Sprintf("sha256:%x", scenario.hash)}
	baseline := map[string]string{"kind": "bug_review_baseline", "pointer": scenario.baseline}
	req := tc001CoverageFixtureResult(t, root, scope, false, outcome, plan, baseline)
	tc004SeedCapture(t, req, scope)
	return scenario, req
}

func TestTC001ParentPreparesCompleteFailedReviewCoverage(t *testing.T) {
	scenario, req := tc001ParentCoverageFixture(t, "fail")
	require.NoError(t, PrepareBugReviewCoverage(context.Background(), req, scenario.notes, scenario.history, nil))
	record, exists, err := gaterun.ReadReviewCoverage(req.RunDir)
	require.NoError(t, err)
	require.True(t, exists)
	require.Equal(t, "B001", record.EntityKey)
}

func TestTC001ParentPreparesCompleteSuccessfulReviewCoverage(t *testing.T) {
	scenario, req := tc001ParentCoverageFixture(t, "pass")
	require.NoError(t, PrepareBugReviewCoverage(context.Background(), req, scenario.notes, scenario.history, nil))
	record, exists, err := gaterun.ReadReviewCoverage(req.RunDir)
	require.NoError(t, err)
	require.True(t, exists)
	require.Equal(t, "pass", record.Outcome)
}

func TestTC001SparseFailureDoesNotBlockOrCreateCoverage(t *testing.T) {
	req := tc001CoverageFixture(t)
	req.EnvelopeJSON = []byte(`{"kind":"final","recommended_outcome":"fail","gate_result":{"schema_version":1,"summary":"sparse"}}`)
	require.NoError(t, PrepareBugReviewCoverage(context.Background(), req, bugApprovalNotes{}, bugApprovalHistory{}, nil))
	_, exists, err := gaterun.ReadReviewCoverage(req.RunDir)
	require.NoError(t, err)
	require.False(t, exists)
}

func tc004SeedCapture(t *testing.T, req gatepersist.Request, scope bugCandidateScope) {
	t.Helper()
	_, data, err := readBugEvidence(req, "bug_review_scope")
	require.NoError(t, err)
	paths, err := json.Marshal(scope.ChangedFiles)
	require.NoError(t, err)
	_, err = gaterun.CreateCapturePaths(req.RunDir, paths)
	require.NoError(t, err)
	hash := strings.Repeat("a", 64)
	receipt := gaterun.CaptureReceipt{Version: 1, RunID: req.RunID, EntityKey: req.EntityKey, EntityType: "bug", SessionID: "fixture-session", Gate: req.Gate, SourceStatus: req.SourceStatus, SourceRoot: scope.ProjectRoot, CandidateRoot: scope.ProjectRoot, SourceCommit: scope.CandidateCommit, CandidateCommit: scope.CandidateCommit, CandidateTree: scope.CandidateTree, Baseline: scope.BaseCommit, PlanDigest: scope.RepairPlanSHA256, ScopeDigest: coverageDigest(data), PathsDigest: coverageDigest(paths), IndexDigest: hash, InventoryDigest: hash}
	_, err = gaterun.CreateCaptureReceipt(req.RunDir, receipt)
	require.NoError(t, err)
}

func TestNewUncapturedReviewDoesNotMintCoverage(t *testing.T) {
	scenario, req := tc001ParentCoverageFixture(t, "fail")
	require.NoError(t, os.Remove(filepath.Join(req.RunDir, "capture-receipt.json")))
	require.NoError(t, PrepareBugReviewCoverage(context.Background(), req, scenario.notes, scenario.history, nil))
	_, exists, err := gaterun.ReadReviewCoverage(req.RunDir)
	require.NoError(t, err)
	require.False(t, exists)
}
