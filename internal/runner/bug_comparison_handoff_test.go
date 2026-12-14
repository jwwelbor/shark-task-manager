package runner

import (
	"context"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/jwwelbor/shark-task-manager/internal/config"
	"github.com/jwwelbor/shark-task-manager/internal/gatepersist"
	"github.com/jwwelbor/shark-task-manager/internal/gaterun"
	"github.com/jwwelbor/shark-task-manager/internal/services"
	"github.com/jwwelbor/shark-task-manager/internal/workercontrol"
	"github.com/jwwelbor/shark-task-manager/internal/workflow"
	"github.com/stretchr/testify/require"
)

func TestBugComparisonHandoffHelpersAndNonCaptureDispatch(t *testing.T) {
	require.Equal(t, []string{"REVIEW_PREDECESSOR_COMMIT=", "REVIEW_ADDITIONAL_PREDECESSOR_COMMITS="}, replaceComparisonHandoffEnv(nil, nil))
	require.Equal(t, "base", AppendBugComparisonHandoff("base", nil))

	commits := []string{"aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa", "bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb"}
	require.Equal(t, []string{
		"REVIEW_PREDECESSOR_COMMIT=aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa",
		"REVIEW_ADDITIONAL_PREDECESSOR_COMMITS=bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb",
	}, replaceComparisonHandoffEnv(nil, commits))
	require.Equal(t, []string{
		"REVIEW_PREDECESSOR_COMMIT=aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa",
		"REVIEW_ADDITIONAL_PREDECESSOR_COMMITS=",
	}, replaceComparisonHandoffEnv([]string{"REVIEW_ADDITIONAL_PREDECESSOR_COMMITS=stale"}, commits[:1]))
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

func TestReplaceComparisonHandoffEnvAndRunIDCollision(t *testing.T) {
	cleared := replaceComparisonHandoffEnv([]string{
		"KEEP=1", "REVIEW_PREDECESSOR_COMMIT=stale1", "REVIEW_ADDITIONAL_PREDECESSOR_COMMITS=stale2,stale3",
	}, []string{"aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"})
	require.Equal(t, []string{
		"KEEP=1", "REVIEW_PREDECESSOR_COMMIT=aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa", "REVIEW_ADDITIONAL_PREDECESSOR_COMMITS=",
	}, cleared)
	emptyCleared := replaceComparisonHandoffEnv(cleared, nil)
	require.Equal(t, []string{"KEEP=1", "REVIEW_PREDECESSOR_COMMIT=", "REVIEW_ADDITIONAL_PREDECESSOR_COMMITS="}, emptyCleared)

	f := tc002Fixture(t)
	tc004BindSummary(t, f)
	oldDir, newDir := filepath.Join(f.root, ".shark", "runs", f.run), filepath.Join(f.root, ".shark", "runs", "comparison-handoff")
	require.NoError(t, os.Rename(oldDir, newDir))
	for _, name := range []string{"operation-state.json", "identity.json", "review-coverage.json", "capture-receipt.json"} {
		rewriteJSONField(t, filepath.Join(newDir, name), "run_id", "comparison-handoff")
	}
	var fields map[string]any
	require.NoError(t, json.Unmarshal([]byte(*f.notes.items[len(f.notes.items)-1].Metadata), &fields))
	fields["run_id"] = "comparison-handoff"
	metaBytes, err := json.Marshal(fields)
	require.NoError(t, err)
	metaStr := string(metaBytes)
	reason := gatepersist.BoundTransitionReason("code_review", "fail", "comparison-handoff", f.digest)
	f.notes.items[len(f.notes.items)-1].Metadata = &metaStr
	f.history.items[0].Notes = &reason
	plan := ApprovedPlan{Evidence: []workercontrol.EvidenceRef{{Kind: "bug_review_baseline", Pointer: f.scope.BaseCommit}}}
	resolved, err := ResolveBugComparisonAnchors(context.Background(), f.root, f.root, "B001", plan, f.notes, f.history, defaultWorkflowSvc().ForLevel("bug"))
	require.NoError(t, err)
	require.Equal(t, []string{f.delta.PredecessorCommit}, resolved)
}

func rewriteJSONField(t *testing.T, path, key, val string) {
	t.Helper()
	raw, err := os.ReadFile(path)
	if os.IsNotExist(err) {
		return
	}
	require.NoError(t, err)
	var doc map[string]any
	require.NoError(t, json.Unmarshal(raw, &doc))
	doc[key] = val
	updated, err := json.Marshal(doc)
	require.NoError(t, err)
	require.NoError(t, os.WriteFile(path, updated, 0600))
}

func TestResolveBugComparisonAnchorsNestedProject(t *testing.T) {
	f := tc002Fixture(t)
	tc004BindSummary(t, f)
	nested := filepath.Join(f.root, "nested", "project")
	require.NoError(t, os.MkdirAll(nested, 0750))
	require.NoError(t, os.Rename(filepath.Join(f.root, ".shark"), filepath.Join(nested, ".shark")))
	plan := ApprovedPlan{Evidence: []workercontrol.EvidenceRef{{Kind: "bug_review_baseline", Pointer: f.scope.BaseCommit}}}
	resolved, err := ResolveBugComparisonAnchors(context.Background(), nested, f.root, "B001", plan, f.notes, f.history, defaultWorkflowSvc().ForLevel("bug"))
	require.NoError(t, err)
	require.Equal(t, []string{f.delta.PredecessorCommit}, resolved)
	_ = gaterun.ReviewCoverage{}
}

func TestPrepareCaptureDispatchLegacyWorkflow(t *testing.T) {
	f := tc002Fixture(t)
	tc004BindSummary(t, f)
	legacyBug := config.DefaultBugWorkflow()
	legacyBug.Steps["plan_review"].ResultContract = ""
	legacyBug.Steps["code_review"].ResultContract = ""
	calls := 0
	legacyCtrl := &RunController{
		workflowSvc: workflow.NewServiceFromMultiLevel(&config.MultiLevelWorkflow{Bug: legacyBug}),
		gateIngest:  &GateIngestDeps{Coordinator: &gatepersist.Coordinator{NoteReader: f.notes, History: f.history}},
		approvedBugPlan: func(context.Context, string, string) (ApprovedPlan, error) {
			calls++
			return ApprovedPlan{}, os.ErrNotExist
		},
	}
	stage := spawnStage{stageRun: stageRun{key: "B001", status: "code_review", opts: RunOptions{EntityType: "bug"}}}
	for _, skillDir := range []string{"", t.TempDir()} {
		t.Setenv("DEEP_REVIEW_SKILL_DIR", skillDir)
		_, _, err := legacyCtrl.prepareCaptureDispatch(context.Background(), stage, DispatchInput{Instruction: "legacy"})
		require.NoError(t, err)
	}
	explicitOpts := RunOptions{EntityType: "bug", CandidatePathsFile: "paths.json"}
	require.ErrorContains(t, legacyCtrl.validateExplicitCaptureRun(context.Background(), explicitOpts, "code_review"), "explicit review capture requires bug workflow")
	_, _, err := legacyCtrl.prepareCaptureDispatch(context.Background(), spawnStage{stageRun: stageRun{key: "B001", status: "code_review", opts: explicitOpts}}, DispatchInput{Instruction: "legacy"})
	require.ErrorContains(t, err, "explicit review capture requires bug workflow")
	require.Zero(t, calls)
}

func TestPrepareCaptureDispatchPlanReuse(t *testing.T) {
	f := tc002Fixture(t)
	tc004BindSummary(t, f)
	t.Setenv("DEEP_REVIEW_SKILL_DIR", "")
	structuredCalls := 0
	ctrl := &RunController{
		workflowSvc: defaultWorkflowSvc(),
		assembler: PromptAssemblerFunc(func(context.Context, PromptAssemblyInput) (string, error) {
			return "review", nil
		}),
		dispatchers: map[string]AgentDispatcher{"anthropic": &MockDispatcher{}},
		approvedBugPlan: func(context.Context, string, string) (ApprovedPlan, error) {
			structuredCalls++
			return ApprovedPlan{Bytes: []byte("plan"), Evidence: []workercontrol.EvidenceRef{{Kind: "bug_review_baseline", Pointer: f.scope.BaseCommit}}}, nil
		},
		gateIngest: &GateIngestDeps{Coordinator: &gatepersist.Coordinator{NoteReader: f.notes, History: f.history}},
	}
	qaStage := spawnStage{stageRun: stageRun{key: "B001", status: "qa", opts: RunOptions{EntityType: "bug", ProjectRoot: f.root, WorkingDir: f.root, RunID: "non-cap-qa"}}}
	_, qaOut, err := ctrl.prepareCaptureDispatch(context.Background(), qaStage, DispatchInput{Instruction: "qa"})
	require.NoError(t, err)
	require.Zero(t, structuredCalls)
	require.NotContains(t, qaOut.Instruction, "REVIEW_PREDECESSOR_COMMIT=")

	s := spawnStage{stageRun: stageRun{key: "B001", status: "code_review", opts: RunOptions{EntityType: "bug", ProjectRoot: f.root, WorkingDir: f.root, RunID: "non-cap"}}, action: &config.PopulatedAction{Provider: "anthropic", Instruction: "review"}}
	_, in, ok := ctrl.prepareDispatch(context.Background(), s, &services.NextStatusInfo{}, nil)
	require.True(t, ok)
	_, out, err := ctrl.prepareCaptureDispatch(context.Background(), s, in)
	require.NoError(t, err)
	require.Equal(t, 1, structuredCalls)
	require.Contains(t, out.Env, "REVIEW_ADDITIONAL_PREDECESSOR_COMMITS=")
}

func TestMain(m *testing.M) {
	unsetAmbientReviewEnv()
	os.Exit(m.Run())
}

func unsetAmbientReviewEnv() {
	for _, entry := range os.Environ() {
		name, _, _ := strings.Cut(entry, "=")
		if strings.HasPrefix(name, "REVIEW_") || strings.HasPrefix(name, "DEEP_REVIEW_") {
			_ = os.Unsetenv(name)
		}
	}
}

func cleanReviewSubprocessEnv(extra ...string) []string {
	var env []string
	for _, entry := range os.Environ() {
		name, _, _ := strings.Cut(entry, "=")
		if strings.HasPrefix(name, "REVIEW_") || strings.HasPrefix(name, "DEEP_REVIEW_") {
			continue
		}
		env = append(env, entry)
	}
	return append(env, extra...)
}
