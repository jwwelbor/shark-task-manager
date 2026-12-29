package runner

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"testing"

	"github.com/jwwelbor/shark-task-manager/internal/config"
	"github.com/jwwelbor/shark-task-manager/internal/gatepersist"
	"github.com/jwwelbor/shark-task-manager/internal/gateresult"
	"github.com/jwwelbor/shark-task-manager/internal/models"
	"github.com/jwwelbor/shark-task-manager/internal/routing"
	"github.com/jwwelbor/shark-task-manager/internal/workflow"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func runGitInDir(t *testing.T, dir string, args ...string) {
	t.Helper()
	cmd := exec.Command("git", append([]string{"-C", dir}, args...)...)
	out, err := cmd.CombinedOutput()
	require.NoError(t, err, "git %v failed: %s", args, string(out))
}

func initCleanGitRepoForRerun(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	runGitInDir(t, dir, "init")
	runGitInDir(t, dir, "config", "user.email", "test@example.com")
	runGitInDir(t, dir, "config", "user.name", "Test User")
	require.NoError(t, os.WriteFile(filepath.Join(dir, "README.md"), []byte("hello\n"), 0o644))
	runGitInDir(t, dir, "add", "README.md")
	runGitInDir(t, dir, "commit", "-m", "init")
	return dir
}

func reviewActionSvc(status, class string, independentOf []string) *MockActionService {
	return &MockActionService{
		GetStatusActionFunc: func(context.Context, string) (*config.OrchestratorAction, error) {
			return &config.OrchestratorAction{Action: config.ActionSpawnAgent, AgentType: "tech-lead", Class: class, IndependentOf: independentOf}, nil
		},
		GetStatusActionPopulatedFunc: func(context.Context, string, map[string]string) (*config.PopulatedAction, error) {
			return &config.PopulatedAction{Action: config.ActionSpawnAgent, AgentType: "tech-lead", Class: class, IndependentOf: independentOf, Instruction: "review " + status}, nil
		},
	}
}

func qaWorkflowSvc() *workflow.Service {
	wf := &config.WorkflowConfig{
		StatusFlow:      map[string][]string{"code_review": {"qa", "development"}, "qa": {"completed", "development"}, "development": {"code_review"}, "completed": {}},
		StatusMetadata:  map[string]config.StatusMetadata{"code_review": {Phase: "review"}, "qa": {Phase: "qa"}, "development": {Phase: "development"}, "completed": {Phase: "done"}},
		SpecialStatuses: map[string][]string{config.StartStatusKey: {"development"}, config.CompleteStatusKey: {"completed"}},
	}
	return workflow.NewServiceFromMultiLevel(&config.MultiLevelWorkflow{Feature: wf, Task: wf})
}

type authorMockStepRunRepo struct {
	*routeMockStepRunRepo
	authors []routing.Author
}

func (m *authorMockStepRunRepo) ListAuthorsForHierarchy(context.Context, models.EntityType, string, []string) ([]routing.Author, error) {
	return m.authors, nil
}

// TestTC12a_PartwayReviewAndQARerunCleanTree verifies TC-12a (AC-12, REQ-F-020, IS-5):
// both an independent_of review step and a phase:qa step rerun on candidate 2
// when attempt 1 fails partway with a clean tree (or writes only under .shark/runs/),
// inserting a new step_runs row, counting 1 dispatch, and emitting route_fallback.
func TestTC12a_PartwayReviewAndQARerunCleanTree(t *testing.T) {
	cases := []struct {
		name          string
		status        string
		independentOf []string
	}{
		{name: "feature_code_review_with_independent_of", status: "code_review", independentOf: []string{"task.development"}},
		{name: "feature_qa_phase_without_independent_of", status: "qa", independentOf: nil},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			runTC12aCase(t, tc.status, tc.independentOf)
		})
	}
}

func runTC12aCase(t *testing.T, status string, independentOf []string) {
	t.Helper()
	buf := captureSlog(t)
	repoDir := initCleanGitRepoForRerun(t)
	stepRepo := newRouteMockStepRunRepo()
	router := newTestRouteService(t, `{"routing":{"classes":{"balanced":["claude:fixture-sonnet","codex:fixture-terra"]}}}`, stepRepo)

	partwayTokens := 200
	var progress []RunProgress
	dispatchers := map[string]AgentDispatcher{
		"claude": &MockDispatcher{
			DispatchFunc: func(_ context.Context, _ DispatchInput) (*DispatchResult, error) {
				runFile := filepath.Join(repoDir, ".shark", "runs", "run-tc12a", "report.md")
				require.NoError(t, os.MkdirAll(filepath.Dir(runFile), 0o755))
				require.NoError(t, os.WriteFile(runFile, []byte("partial report\n"), 0o644))
				return &DispatchResult{ExitCode: 1, Stderr: "mid-stream error", OutputTokens: &partwayTokens},
					&AgentFailedError{ExitCode: 1, Stderr: "mid-stream error"}
			},
		},
		"codex": &MockDispatcher{
			DispatchFunc: func(_ context.Context, _ DispatchInput) (*DispatchResult, error) {
				return &DispatchResult{ExitCode: 0, Stdout: "RECOMMENDED OUTCOME: pass"}, nil
			},
		},
	}

	ctrl := ctlNewRunController(t, RunControllerDeps{
		Transitioner: onceStatefulTransitioner(status, map[string][]string{status: {"completed"}}),
		ActionSvc:    reviewActionSvc(status, "balanced", independentOf),
		WorkflowSvc:  qaWorkflowSvc(),
		Dispatchers:  dispatchers,
		Router:       router,
	})
	res := ctlRun(t, ctrl, "E07-F46", RunOptions{
		EntityType:    "feature",
		ProjectRoot:   repoDir,
		WorkingDir:    repoDir,
		RunID:         "run-tc12a",
		MaxDispatches: 1,
		Observability: obsEnabled(0),
		Progress:      func(p RunProgress) { progress = append(progress, p) },
	})

	require.Equal(t, "completed", res.Outcome)
	assertTC12aStepRunsAndFallback(t, stepRepo, parseEvents(t, buf), progress)
}

func assertTC12aStepRunsAndFallback(t *testing.T, stepRepo *routeMockStepRunRepo, events []map[string]any, progress []RunProgress) {
	t.Helper()
	require.Len(t, stepRepo.rows, 2)
	assert.Equal(t, 1, stepRepo.rows[0].Attempt)
	assert.Equal(t, models.StepRunResultPartwayFailed, stepRepo.rows[0].Result)
	assert.Equal(t, 2, stepRepo.rows[1].Attempt)
	assert.Equal(t, models.StepRunResultSucceeded, stepRepo.rows[1].Result)

	fallbacks := eventsByMsg(events, "run.stage.route_fallback")
	require.Len(t, fallbacks, 1)
	assert.Equal(t, "claude:fixture-sonnet", fallbacks[0]["route"])
	assert.Equal(t, "codex:fixture-terra", fallbacks[0]["next_route"])

	sawFallback := false
	for _, p := range progress {
		if p.Phase == "route_fallback" && p.NextRoute == "codex:fixture-terra" {
			sawFallback = true
		}
	}
	assert.True(t, sawFallback, "expected route_fallback RunProgress notification")
}

// TestTC12b_PartwayReviewRerunBlockedByDirtyTreeOrNonReview verifies TC-12b (AC-12, REQ-F-020, IS-5):
// dirty tracked file, untracked file outside .shark/runs/, and non-review step
// with clean tree all stop without calling candidate 2.
func TestTC12b_PartwayReviewRerunBlockedByDirtyTreeOrNonReview(t *testing.T) {
	cases := []struct {
		name          string
		entityType    string
		status        string
		independentOf []string
		mutate        func(t *testing.T, repoDir string)
	}{
		{
			name:          "case_A_dirty_tracked_file",
			entityType:    "feature",
			status:        "code_review",
			independentOf: []string{"task.development"},
			mutate: func(t *testing.T, repoDir string) {
				require.NoError(t, os.WriteFile(filepath.Join(repoDir, "README.md"), []byte("modified\n"), 0o644))
			},
		},
		{
			name:          "case_B_untracked_file_outside_runs",
			entityType:    "feature",
			status:        "code_review",
			independentOf: []string{"task.development"},
			mutate: func(t *testing.T, repoDir string) {
				p := filepath.Join(repoDir, "docs", "review", "draft.md")
				require.NoError(t, os.MkdirAll(filepath.Dir(p), 0o755))
				require.NoError(t, os.WriteFile(p, []byte("draft\n"), 0o644))
			},
		},
		{
			name:          "case_C_non_review_step_clean_tree",
			entityType:    "task",
			status:        "development",
			independentOf: nil,
			mutate:        func(*testing.T, string) {},
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			runTC12bCase(t, tc.entityType, tc.status, tc.independentOf, "", nil, tc.mutate, false)
		})
	}
}

func runTC12bCase(t *testing.T, entityType, status string, independentOf []string, workDirRel string, setup, mutate func(*testing.T, string), wantRerun bool) {
	t.Helper()
	repoDir := initCleanGitRepoForRerun(t)
	if setup != nil {
		setup(t, repoDir)
	}
	workDir := repoDir
	if workDirRel != "" {
		workDir = filepath.Join(repoDir, workDirRel)
	}
	stepRepo := newRouteMockStepRunRepo()
	router := newTestRouteService(t, `{"routing":{"classes":{"balanced":["claude:fixture-sonnet","codex:fixture-terra"]}}}`, stepRepo)

	partwayTokens, codexCalls := 150, 0
	ctrl := ctlNewRunController(t, RunControllerDeps{
		Transitioner: onceStatefulTransitioner(status, map[string][]string{status: {"completed"}}),
		ActionSvc:    reviewActionSvc(status, "balanced", independentOf),
		WorkflowSvc:  qaWorkflowSvc(),
		Dispatchers: map[string]AgentDispatcher{
			"claude": &MockDispatcher{DispatchFunc: func(context.Context, DispatchInput) (*DispatchResult, error) {
				mutate(t, repoDir)
				return &DispatchResult{ExitCode: 1, Stderr: "mid-turn fail", OutputTokens: &partwayTokens},
					&AgentFailedError{ExitCode: 1, Stderr: "mid-turn fail"}
			}},
			"codex": &MockDispatcher{DispatchFunc: func(context.Context, DispatchInput) (*DispatchResult, error) {
				codexCalls++
				return &DispatchResult{ExitCode: 0, Stdout: "RECOMMENDED OUTCOME: pass"}, nil
			}},
		},
		Router: router,
	})
	res := ctlRun(t, ctrl, "E07-F46", RunOptions{EntityType: entityType, ProjectRoot: repoDir, WorkingDir: workDir, RunID: "run-tc12b"})
	if wantRerun {
		assert.Equal(t, "completed", res.Outcome)
		assert.Equal(t, 1, codexCalls)
		require.Len(t, stepRepo.rows, 2)
		return
	}
	assert.Equal(t, "failed", res.Outcome)
	assert.Zero(t, codexCalls, "candidate 2 must not be invoked")
	require.Len(t, stepRepo.rows, 1)
	assert.Equal(t, models.StepRunResultPartwayFailed, stepRepo.rows[0].Result)
}

type tc12bMutationCase struct {
	name       string
	workDirRel string
	setup      func(t *testing.T, repoDir string)
	mutate     func(t *testing.T, repoDir string)
	wantRerun  bool
}

// TestTC12b_PartwayReviewRerunBlockedByIndexAndMetadataMutations covers TC-12b
// staged-index blindness (modified and re-staged M  file) and sibling snapshot
// blind spots (assume-unchanged flag, same-commit branch switch, untracked exec
// bit change, untracked symlink retarget), plus unchanged pre-staged control.
func TestTC12b_PartwayReviewRerunBlockedByIndexAndMetadataMutations(t *testing.T) {
	for _, tc := range tc12bIndexAndMetadataCases() {
		t.Run(tc.name, func(t *testing.T) {
			runTC12bCase(t, "feature", "code_review", []string{"task.development"}, tc.workDirRel, tc.setup, tc.mutate, tc.wantRerun)
		})
	}
}

func tc12bIndexAndMetadataCases() []tc12bMutationCase {
	stageV1 := func(t *testing.T, repoDir string) {
		require.NoError(t, os.WriteFile(filepath.Join(repoDir, "README.md"), []byte("staged-v1\n"), 0o644))
		runGitInDir(t, repoDir, "add", "README.md")
	}
	return append([]tc12bMutationCase{
		{
			name:  "pre_staged_file_modified_and_restaged_blocks_rerun",
			setup: stageV1,
			mutate: func(t *testing.T, repoDir string) {
				require.NoError(t, os.WriteFile(filepath.Join(repoDir, "README.md"), []byte("staged-v2\n"), 0o644))
				runGitInDir(t, repoDir, "add", "README.md")
			},
		},
		{name: "pre_staged_file_unchanged_allows_rerun", setup: stageV1, mutate: func(*testing.T, string) {}, wantRerun: true},
		{
			name: "hidden_index_flag_assume_unchanged_blocks_rerun",
			mutate: func(t *testing.T, repoDir string) {
				runGitInDir(t, repoDir, "update-index", "--assume-unchanged", "README.md")
				require.NoError(t, os.WriteFile(filepath.Join(repoDir, "README.md"), []byte("hidden-edit\n"), 0o644))
			},
		},
	}, tc12bHeadAndUntrackedCases()...)
}

func tc12bHeadAndUntrackedCases() []tc12bMutationCase {
	return []tc12bMutationCase{
		{name: "branch_switch_same_commit_blocks_rerun", mutate: func(t *testing.T, repoDir string) { runGitInDir(t, repoDir, "checkout", "-b", "other-branch") }},
		{
			name: "new_commit_same_branch_clean_tree_blocks_rerun",
			mutate: func(t *testing.T, repoDir string) {
				require.NoError(t, os.WriteFile(filepath.Join(repoDir, "README.md"), []byte("committed\n"), 0o644))
				runGitInDir(t, repoDir, "add", "README.md")
				runGitInDir(t, repoDir, "commit", "-m", "review edit")
				out, err := exec.Command("git", "-C", repoDir, "status", "--porcelain").CombinedOutput()
				require.NoError(t, err)
				require.Empty(t, string(out), "working tree must stay clean after commit")
			},
		},
		{name: "empty_commit_same_branch_clean_tree_blocks_rerun", mutate: func(t *testing.T, repoDir string) { runGitInDir(t, repoDir, "commit", "--allow-empty", "-m", "empty") }},
		{
			name: "untracked_file_exec_mode_change_blocks_rerun",
			setup: func(t *testing.T, repoDir string) {
				require.NoError(t, os.WriteFile(filepath.Join(repoDir, "script.sh"), []byte("#!/bin/sh\n"), 0o644))
			},
			mutate: func(t *testing.T, repoDir string) {
				require.NoError(t, os.Chmod(filepath.Join(repoDir, "script.sh"), 0o755))
			},
		},
		{
			name: "untracked_symlink_retargeted_same_content_blocks_rerun",
			setup: func(t *testing.T, repoDir string) {
				require.NoError(t, os.WriteFile(filepath.Join(repoDir, "a.txt"), []byte("same\n"), 0o644))
				require.NoError(t, os.WriteFile(filepath.Join(repoDir, "b.txt"), []byte("same\n"), 0o644))
				require.NoError(t, os.Symlink("a.txt", filepath.Join(repoDir, "link.txt")))
			},
			mutate: func(t *testing.T, repoDir string) {
				link := filepath.Join(repoDir, "link.txt")
				require.NoError(t, os.Remove(link))
				require.NoError(t, os.Symlink("b.txt", link))
			},
		},
	}
}

// TestTC12c_PartwayReviewRerunBlockedByPersistedGateResult verifies TC-12c (AC-12, REQ-F-021, B120, IS-5):
// a persisted un-ingested gate result (file in .shark/runs/<run-id>/ or
// gatepersist summary note) blocks rerun of candidate 2 and stays untouched.
func TestTC12c_PartwayReviewRerunBlockedByPersistedGateResult(t *testing.T) {
	t.Run("persisted_gate_result_file_in_run_dir", func(t *testing.T) {
		repoDir := initCleanGitRepoForRerun(t)
		stageRunDir := filepath.Join(repoDir, ".shark", "runs", gateStageRunID("run-tc12c", "E07-F46", 1))
		require.NoError(t, os.MkdirAll(stageRunDir, 0o755))
		gateFile := filepath.Join(stageRunDir, "result.json")
		wantBytes := []byte(`{"kind":"final","recommended_outcome":"pass"}`)
		require.NoError(t, os.WriteFile(gateFile, wantBytes, 0o644))

		assertTC12cStopsWithoutRerun(t, repoDir, nil)
		gotBytes, err := os.ReadFile(gateFile)
		require.NoError(t, err)
		assert.Equal(t, wantBytes, gotBytes, "persisted gate file must stay untouched")
	})

	t.Run("persisted_gatepersist_summary_note", func(t *testing.T) {
		repoDir := initCleanGitRepoForRerun(t)
		meta := `{"run_id":"run-tc12c-E07-F46-g1","record_kind":"gate_summary","operation_digest":"abc123"}`
		notes := &fakeNoteWriter{
			notes: []fakeNote{{entityType: models.EntityTypeFeature, entityKey: "E07-F46", noteType: "review", metadata: meta}},
		}
		assertTC12cStopsWithoutRerun(t, repoDir, notes)
	})
}

func assertTC12cStopsWithoutRerun(t *testing.T, repoDir string, notes *fakeNoteWriter) {
	t.Helper()
	stepRepo := newRouteMockStepRunRepo()
	router := newTestRouteService(t, `{"routing":{"classes":{"balanced":["claude:fixture-sonnet","codex:fixture-terra"]}}}`, stepRepo)
	base := &e2eGateTransitioner{
		status:         map[string]string{"E07-F46": "code_review"},
		resultContract: resultContractGateResultV1,
		outcomeRoles:   map[string]gateresult.OutcomeRole{"pass": gateresult.RoleSuccess},
		outcomes:       map[string]string{"pass": "completed"},
	}
	if notes == nil {
		notes = &fakeNoteWriter{}
	}
	coord := gatepersist.NewCoordinator(
		notes, notes, fakeHistoryReader{},
		fakeStatusValidator{valid: map[string]bool{"code_review": true, "completed": true}},
		base, base, &fakeLeaseReleaser{}, base,
	)
	codexCalls := 0
	partwayTokens := 120
	ctrl := ctlNewRunController(t, RunControllerDeps{
		Transitioner: base,
		ActionSvc:    reviewActionSvc("code_review", "balanced", []string{"task.development"}),
		WorkflowSvc:  qaWorkflowSvc(),
		Dispatchers: map[string]AgentDispatcher{
			"claude": &MockDispatcher{DispatchFunc: func(context.Context, DispatchInput) (*DispatchResult, error) {
				return &DispatchResult{ExitCode: 1, Stderr: "post-persist crash", OutputTokens: &partwayTokens},
					&AgentFailedError{ExitCode: 1, Stderr: "post-persist crash"}
			}},
			"codex": &MockDispatcher{DispatchFunc: func(context.Context, DispatchInput) (*DispatchResult, error) {
				codexCalls++
				return &DispatchResult{ExitCode: 0, Stdout: `{"kind":"final","recommended_outcome":"pass","evidence":[],"gate_result":{"schema_version":1,"summary":"ok"}}`}, nil
			}},
		},
		GateIngest: &GateIngestDeps{Coordinator: coord},
		Router:     router,
	})
	res := ctlRun(t, ctrl, "E07-F46", RunOptions{
		EntityType: "feature", ProjectRoot: repoDir, WorkingDir: repoDir,
		RunID: "run-tc12c", SessionID: "sess-tc12c",
	})
	assert.Equal(t, "failed", res.Outcome)
	assert.Zero(t, codexCalls, "candidate 2 must not run when persisted gate result exists")
	require.Len(t, stepRepo.rows, 1)
	assert.Equal(t, models.StepRunResultPartwayFailed, stepRepo.rows[0].Result)
}

// TestTC10_ControllerIndependencePauseAndOverride verifies controller-level TC-10
// (AC-10, REQ-F-025, REQ-F-026): strict collision pauses with 0 step_runs rows;
// RouteOverride + AllowSameModel dispatches and persists independence=overridden
// and byte-exact override_reason.
func TestTC10_ControllerIndependencePauseAndOverride(t *testing.T) {
	authors := []routing.Author{{EntityType: "task", EntityKey: "T-E07-F46-001", Step: "development", RequestedModel: "opus", ReportedModel: "claude-opus-4-5-20250929"}}
	cfgJSON := `{"routing":{"classes":{"balanced":["claude:opus","agy:claude-opus-5-5"]}}}`
	newCtrl := func(t *testing.T, disp func(context.Context, DispatchInput) (*DispatchResult, error)) (*RunController, *authorMockStepRunRepo) {
		stepRepo := &authorMockStepRunRepo{routeMockStepRunRepo: newRouteMockStepRunRepo(), authors: authors}
		return ctlNewRunController(t, RunControllerDeps{
			Transitioner: onceStatefulTransitioner("approval", map[string][]string{"approval": {"completed"}}),
			ActionSvc:    reviewActionSvc("approval", "balanced", []string{"task.development"}),
			WorkflowSvc:  defaultWorkflowSvc(),
			Dispatchers:  map[string]AgentDispatcher{"claude": &MockDispatcher{DispatchFunc: disp}},
			Router:       newTestRouteService(t, cfgJSON, stepRepo),
		}), stepRepo
	}

	t.Run("strict_collision_pauses_with_zero_step_runs", func(t *testing.T) {
		calls := 0
		ctrl, stepRepo := newCtrl(t, func(context.Context, DispatchInput) (*DispatchResult, error) {
			calls++
			return &DispatchResult{ExitCode: 0}, nil
		})
		res := ctlRun(t, ctrl, "E07-F46", RunOptions{EntityType: "feature"})
		assert.Equal(t, "paused", res.Outcome)
		assert.Contains(t, res.Error, "no_independent_route")
		assert.Contains(t, res.Error, "claude-opus")
		assert.Contains(t, res.Error, "claude:opus")
		assert.Contains(t, res.Error, "agy:claude-opus-5-5")
		assert.Zero(t, calls)
		assert.Empty(t, stepRepo.rows)
	})

	t.Run("override_with_allow_same_model_dispatches_and_records_reason", func(t *testing.T) {
		ctrl, stepRepo := newCtrl(t, func(context.Context, DispatchInput) (*DispatchResult, error) {
			return &DispatchResult{ExitCode: 0, Stdout: "RECOMMENDED OUTCOME: pass"}, nil
		})
		res := ctlRun(t, ctrl, "E07-F46", RunOptions{EntityType: "feature", RouteOverride: "claude:opus", AllowSameModel: "owner ok", AllowSameModelSet: true})
		assert.Equal(t, "completed", res.Outcome)
		require.Len(t, stepRepo.rows, 1)
		assert.Equal(t, models.StepRunIndependenceOverridden, stepRepo.rows[0].Independence)
		assert.Equal(t, "owner ok", stepRepo.rows[0].OverrideReason)
		assert.Equal(t, "flag", stepRepo.rows[0].RouteSource)
	})
}

// TestTC12b_PartwayReviewRerunNestedWorkdir covers TC-12b with --workdir set
// to a nested subdirectory: unchanged sibling/local untracked files allow rerun,
// while mutating a root sibling or hiding a root edit via assume-unchanged blocks.
func TestTC12b_PartwayReviewRerunNestedWorkdir(t *testing.T) {
	subRel := filepath.Join("services", "api")
	setupRootSibling := func(t *testing.T, repoDir string) {
		require.NoError(t, os.MkdirAll(filepath.Join(repoDir, subRel), 0o755))
		require.NoError(t, os.WriteFile(filepath.Join(repoDir, "sibling.txt"), []byte("v1\n"), 0o644))
	}
	cases := []tc12bMutationCase{
		{
			name: "unchanged_sibling_and_nested_allows_rerun", workDirRel: subRel, wantRerun: true,
			setup: func(t *testing.T, repoDir string) {
				setupRootSibling(t, repoDir)
				require.NoError(t, os.WriteFile(filepath.Join(repoDir, subRel, "local.txt"), []byte("nested\n"), 0o644))
			},
			mutate: func(*testing.T, string) {},
		},
		{
			name: "mutated_root_sibling_blocks_rerun", workDirRel: subRel, setup: setupRootSibling,
			mutate: func(t *testing.T, repoDir string) {
				require.NoError(t, os.WriteFile(filepath.Join(repoDir, "sibling.txt"), []byte("v2\n"), 0o644))
			},
		},
		{
			name: "root_assume_unchanged_blocks_rerun", workDirRel: subRel, setup: setupRootSibling,
			mutate: func(t *testing.T, repoDir string) {
				runGitInDir(t, repoDir, "update-index", "--assume-unchanged", "README.md")
				require.NoError(t, os.WriteFile(filepath.Join(repoDir, "README.md"), []byte("hidden\n"), 0o644))
			},
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			runTC12bCase(t, "feature", "code_review", []string{"task.development"}, tc.workDirRel, tc.setup, tc.mutate, tc.wantRerun)
		})
	}
	t.Run("relative_project_root_resolves_nested_rel", func(t *testing.T) {
		repoDir := initCleanGitRepoForRerun(t)
		require.NoError(t, os.MkdirAll(filepath.Join(repoDir, "apps", "shark"), 0o755))
		root, err := filepath.EvalSymlinks(repoDir)
		require.NoError(t, err)
		t.Chdir(repoDir)
		assert.Equal(t, "apps/shark", rerunProjectRel(root, filepath.Join("apps", "shark")))
	})
}
