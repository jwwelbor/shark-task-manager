package runner

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"testing"

	"github.com/jwwelbor/shark-task-manager/internal/gatepersist"
	"github.com/jwwelbor/shark-task-manager/internal/workercontrol"
	"github.com/stretchr/testify/require"
)

func TestBugComparisonHandoffHelpersAndNonCaptureDispatch(t *testing.T) {
	require.Nil(t, ComparisonHandoffEnv(nil))
	require.Equal(t, "base", AppendBugComparisonHandoff("base", nil))

	commits := []string{"aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa", "bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb"}
	require.Equal(t, []string{
		"REVIEW_PREDECESSOR_COMMIT=aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa",
		"REVIEW_ADDITIONAL_PREDECESSOR_COMMITS=bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb",
	}, ComparisonHandoffEnv(commits))
	prompt := AppendBugComparisonHandoff("base", commits)
	require.Contains(t, prompt, "REVIEW_PREDECESSOR_COMMIT=aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa")
	require.Contains(t, prompt, "REVIEW_ADDITIONAL_PREDECESSOR_COMMITS=bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb")

	f := tc002Fixture(t)
	tc004BindSummary(t, f)
	t.Setenv("DEEP_REVIEW_SKILL_DIR", "")
	wfSvc := defaultWorkflowSvc()
	plan := ApprovedPlan{
		Pointer:  filepath.Join(f.root, "docs/plan/plan.md"),
		Bytes:    []byte("# Plan\n"),
		Evidence: []workercontrol.EvidenceRef{{Kind: "bug_review_baseline", Pointer: f.scope.BaseCommit}},
	}
	resolved, err := ResolveBugComparisonAnchors(context.Background(), f.root, f.root, "B001", plan, f.notes, f.history, wfSvc.ForLevel("bug"))
	require.NoError(t, err)
	require.Equal(t, []string{f.delta.PredecessorCommit}, resolved)
	_, statErr := os.Stat(filepath.Join(f.root, ".shark", "runs", "comparison-handoff"))
	require.True(t, os.IsNotExist(statErr))

	ctrl := &RunController{
		workflowSvc: wfSvc,
		approvedBugPlan: func(context.Context, string, string) (ApprovedPlan, error) {
			return plan, nil
		},
		gateIngest: &GateIngestDeps{Coordinator: &gatepersist.Coordinator{
			NoteReader: f.notes,
			History:    f.history,
		}},
	}
	stage := spawnStage{
		stageRun: stageRun{key: "B001", status: "code_review", opts: RunOptions{EntityType: "bug", ProjectRoot: f.root, WorkingDir: f.root, RunID: "non-cap"}},
		stageN:   1,
	}
	require.False(t, ctrl.captureDispatchEnabled(stage))
	_, outInput, err := ctrl.prepareCaptureDispatch(context.Background(), stage, DispatchInput{Instruction: "review bug"})
	require.NoError(t, err)
	require.Contains(t, outInput.Env, "REVIEW_PREDECESSOR_COMMIT="+f.delta.PredecessorCommit)
	require.Contains(t, outInput.Instruction, "REVIEW_PREDECESSOR_COMMIT="+f.delta.PredecessorCommit)
}

func TestValidateOrdinaryPredecessorAncestrySnapshotFallback(t *testing.T) {
	f := tc002Fixture(t)
	snapCommit := precheckGit(t, f.root, "commit-tree", f.scope.CandidateTree, "-p", f.scope.BaseCommit, "-m", "Shark isolated review snapshot v1")
	nonSnapSibling := precheckGit(t, f.root, "commit-tree", f.scope.CandidateTree, "-p", f.scope.BaseCommit, "-m", "sibling")
	offBranchSnap := precheckGit(t, f.root, "commit-tree", f.scope.CandidateTree, "-p", nonSnapSibling, "-m", "Shark isolated review snapshot v1")
	runGit := func(args ...string) ([]byte, error) {
		return exec.Command("git", append([]string{"-C", f.root}, args...)...).Output()
	}
	scope := bugCandidateScope{CandidateCommit: f.scope.CandidateCommit}
	require.NoError(t, validateOrdinaryPredecessorAncestry(scope, snapCommit, runGit))
	require.ErrorContains(t, validateOrdinaryPredecessorAncestry(scope, nonSnapSibling, runGit), "predecessor is not a candidate ancestor")
	require.ErrorContains(t, validateOrdinaryPredecessorAncestry(scope, offBranchSnap, runGit), "predecessor is not a candidate ancestor")
}
