package runner

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"testing"

	"github.com/jwwelbor/shark-task-manager/internal/config"
	"github.com/jwwelbor/shark-task-manager/internal/db"
	"github.com/jwwelbor/shark-task-manager/internal/gatepersist"
	"github.com/jwwelbor/shark-task-manager/internal/gateresult"
	"github.com/jwwelbor/shark-task-manager/internal/models"
	"github.com/jwwelbor/shark-task-manager/internal/repository/dbconn"
	"github.com/jwwelbor/shark-task-manager/internal/repository/steprun"
	"github.com/jwwelbor/shark-task-manager/internal/routing"
	"github.com/jwwelbor/shark-task-manager/internal/services"
	"github.com/jwwelbor/shark-task-manager/internal/templates"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// TestTC06b_ClaudeReportedModelAndTokensToStepRuns verifies TC-06b (TD-07):
// ClaudeDispatcher.Dispatch wired into RunController records reported_model
// and output_tokens from saved Claude envelopes (multi-model, tie, absent, error).
func TestTC06b_ClaudeReportedModelAndTokensToStepRuns(t *testing.T) {
	cases := []struct {
		name           string
		fixture        string
		exitCode       string
		wantResult     models.StepRunResult
		wantReported   string
		wantTokens     *int
		wantRunOutcome string
	}{
		{
			name: "multi-model picks highest outputTokens", fixture: "success_multi_model.json", exitCode: "0",
			wantResult: models.StepRunResultSucceeded, wantReported: "claude-sonnet-4-6", wantTokens: intPtr(1290), wantRunOutcome: "completed",
		},
		{
			name: "tied modelUsage falls back to requested_model", fixture: "success_tied_model_usage.json", exitCode: "0",
			wantResult: models.StepRunResultSucceeded, wantReported: "sonnet", wantTokens: intPtr(1000), wantRunOutcome: "completed",
		},
		{
			name: "absent modelUsage falls back to requested_model", fixture: "success_absent_model_usage.json", exitCode: "0",
			wantResult: models.StepRunResultSucceeded, wantReported: "sonnet", wantTokens: intPtr(300), wantRunOutcome: "completed",
		},
		{
			name: "error envelope rejected and classified prework", fixture: "quota_limit_zero_tokens.json", exitCode: "1",
			wantResult: models.StepRunResultPreworkFailed, wantReported: "", wantTokens: intPtr(0), wantRunOutcome: "failed",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			repo := newRouteMockStepRunRepo()
			router := newTestRouteService(t, `{}`, repo)
			d := &ClaudeDispatcher{
				lookPathFunc: func(string) (string, error) { return "/usr/bin/claude", nil },
				cmdFactory:   agyHelperCmd(t, nil, "fixture", launcherFixturePath(t, "claude", tc.fixture), "", tc.exitCode),
			}
			ctrl := ctlNewRunController(t, RunControllerDeps{
				Transitioner: onceStatefulTransitioner("development", map[string][]string{"development": {"completed"}}),
				ActionSvc:    classActionSvc("balanced", "", nil),
				WorkflowSvc:  defaultWorkflowSvc(),
				Dispatchers:  map[string]AgentDispatcher{"claude": d},
				Router:       router,
			})
			res := ctlRun(t, ctrl, "T-E07-F46-001", RunOptions{EntityType: "task", MaxDispatches: 1})
			assert.Equal(t, tc.wantRunOutcome, res.Outcome)
			require.Len(t, repo.rows, 1)
			assert.Equal(t, tc.wantResult, repo.rows[0].Result)
			assert.Equal(t, tc.wantReported, repo.rows[0].ReportedModel)
			assert.Equal(t, tc.wantTokens, repo.rows[0].OutputTokens)
		})
	}
}

// TestTC16b_RouteOverrideConsumedOnStage1Only verifies TC-16b (AC-16):
// --route applies only to Stage 1 and does not carry over to Stage 2.
func TestTC16b_RouteOverrideConsumedOnStage1Only(t *testing.T) {
	repo := newRouteMockStepRunRepo()
	var calls []string
	disp := func(name string) AgentDispatcher {
		return &MockDispatcher{DispatchFunc: func(_ context.Context, in DispatchInput) (*DispatchResult, error) {
			calls = append(calls, name+":"+in.Model+"@"+in.Status)
			return &DispatchResult{ExitCode: 0, Stdout: "RECOMMENDED OUTCOME: pass"}, nil
		}}
	}
	classFor := func(status string) string {
		if status == "specification" {
			return "deep"
		}
		return "balanced"
	}
	actionSvc := &MockActionService{
		GetStatusActionFunc: func(_ context.Context, s string) (*config.OrchestratorAction, error) {
			return &config.OrchestratorAction{Action: config.ActionSpawnAgent, AgentType: "architect", Class: classFor(s)}, nil
		},
		GetStatusActionPopulatedFunc: func(_ context.Context, s string, vars map[string]string) (*config.PopulatedAction, error) {
			return &config.PopulatedAction{Action: config.ActionSpawnAgent, AgentType: "architect", Class: classFor(s), Instruction: vars["model_class"]}, nil
		},
	}
	ctrl := ctlNewRunController(t, RunControllerDeps{
		Transitioner: onceStatefulTransitioner("research", map[string][]string{"research": {"specification"}, "specification": {"completed"}}),
		ActionSvc:    actionSvc,
		WorkflowSvc:  defaultWorkflowSvc(),
		Dispatchers:  map[string]AgentDispatcher{"agy": disp("agy"), "claude": disp("claude")},
		Router:       newTestRouteService(t, `{}`, repo),
	})
	res := ctlRun(t, ctrl, "E07-F46", RunOptions{EntityType: "feature", MaxDispatches: 3, RouteOverride: "agy:fixture-neon"})
	require.Equal(t, "completed", res.Outcome)
	assert.Equal(t, []string{"agy:fixture-neon@research", "claude:opus@specification"}, calls)
	require.Len(t, repo.rows, 2)
	assert.Equal(t, "flag", repo.rows[0].RouteSource)
	assert.Equal(t, "workflow_step", repo.rows[1].RouteSource)
}

// TestTC16b_RouteOverrideClearedForCascadeChild verifies TC-16b (AC-16):
// cascade children receive an empty RouteOverride.
func TestTC16b_RouteOverrideClearedForCascadeChild(t *testing.T) {
	var childSeenOverride string
	cascadeSvc := &MockCascadeChildrenService{
		DescribeDispatchableChildrenFunc: func(context.Context, string, string) (services.CascadeChildrenState, error) {
			return services.CascadeChildrenState{
				Children:            []services.CascadeChild{{Key: "E07-F46-001", EntityType: "task"}},
				TotalChildren:       1,
				NonTerminalChildren: 1,
			}, nil
		},
	}
	ctrl := ctlNewRunController(t, RunControllerDeps{
		Transitioner: &MockTransitioner{GetNextStatusFunc: func(context.Context, string) (*services.NextStatusInfo, error) {
			return &services.NextStatusInfo{CurrentStatus: "active"}, nil
		}},
		ActionSvc:   ctlActionSvc(config.PopulatedAction{Action: config.ActionCascade}),
		WorkflowSvc: defaultWorkflowSvc(),
		Dispatchers: map[string]AgentDispatcher{"claude": &MockDispatcher{}},
		ChildrenSvc: cascadeSvc,
		RunChild: func(_ context.Context, _, _ string, childOpts RunOptions) (*RunResult, error) {
			childSeenOverride = childOpts.RouteOverride
			return &RunResult{Outcome: "completed", FinalStatus: "completed"}, nil
		},
	})
	_ = ctlRun(t, ctrl, "E07-F46", RunOptions{EntityType: "feature", RouteOverride: "agy:fixture-neon"})
	assert.Equal(t, "", childSeenOverride, "cascade children must not inherit parent --route override")
}

// TestTCSR04_StepRunPersistenceFailureAndRecovery verifies TC-SR-04 (REQ-F-017):
// Insert failure aborts BEFORE dispatch; Finish failure warns on stderr without
// changing RunResult.Outcome and writes 0 bytes to stdout.
func TestTCSR04_StepRunPersistenceFailureAndRecovery(t *testing.T) {
	t.Run("insert error aborts before dispatch", func(t *testing.T) {
		repo := newRouteMockStepRunRepo()
		repo.insertErr = errors.New("sqlite disk full")
		router := newTestRouteService(t, `{}`, repo)
		dispatched := 0
		ctrl := ctlNewRunController(t, RunControllerDeps{
			Transitioner: onceStatefulTransitioner("development", map[string][]string{"development": {"completed"}}),
			ActionSvc:    classActionSvc("balanced", "", nil),
			WorkflowSvc:  defaultWorkflowSvc(),
			Dispatchers: map[string]AgentDispatcher{"claude": &MockDispatcher{DispatchFunc: func(context.Context, DispatchInput) (*DispatchResult, error) {
				dispatched++
				return &DispatchResult{ExitCode: 0}, nil
			}}},
			Router: router,
		})
		res := ctlRun(t, ctrl, "T-E07-F46-001", RunOptions{EntityType: "task"})
		assert.Equal(t, "failed", res.Outcome)
		assert.Zero(t, dispatched, "dispatcher must not be called when step_runs Insert fails")
	})

	t.Run("finish error warns on stderr and keeps completed outcome", func(t *testing.T) {
		repo := newRouteMockStepRunRepo()
		repo.finishErr = errors.New("sqlite write locked")
		router := newTestRouteService(t, `{}`, repo)
		var stderrBuf bytes.Buffer
		ctrl := ctlNewRunController(t, RunControllerDeps{
			Transitioner: onceStatefulTransitioner("development", map[string][]string{"development": {"completed"}}),
			ActionSvc:    classActionSvc("balanced", "", nil),
			WorkflowSvc:  defaultWorkflowSvc(),
			Dispatchers: map[string]AgentDispatcher{"claude": &MockDispatcher{DispatchFunc: func(context.Context, DispatchInput) (*DispatchResult, error) {
				return &DispatchResult{ExitCode: 0, Stdout: "RECOMMENDED OUTCOME: pass"}, nil
			}}},
			Router: router,
		})
		ctrl.stderr = &stderrBuf

		res := ctlRun(t, ctrl, "T-E07-F46-001", RunOptions{EntityType: "task", MaxDispatches: 1})
		assert.Equal(t, "completed", res.Outcome)
		assert.Contains(t, stderrBuf.String(), "T-E07-F46-001")
		assert.Contains(t, stderrBuf.String(), "development")
		assert.Contains(t, stderrBuf.String(), "sqlite write locked")
	})
}

// TestTC27_BugGateResultV1ClaudeTextModeSuccess verifies TC-27 (TD-08, AC-27):
// bug gate_result_v1 Claude steps stay on --output-format text and record
// requested_model with empty reported_model and nil output_tokens.
func TestTC27_BugGateResultV1ClaudeTextModeSuccess(t *testing.T) {
	const key = "B042"
	repo := newRouteMockStepRunRepo()
	var captured capturedCmd
	envelope := `{"kind":"final","recommended_outcome":"pass","evidence":[],"gate_result":{"schema_version":1,"summary":"bug gate passed"}}`
	d := &ClaudeDispatcher{
		lookPathFunc: func(string) (string, error) { return "/usr/bin/claude", nil },
		cmdFactory:   agyHelperCmd(t, &captured, "raw", envelope),
	}
	base := &e2eGateTransitioner{
		status:         map[string]string{key: "todo"},
		resultContract: resultContractGateResultV1,
		outcomeRoles:   map[string]gateresult.OutcomeRole{"pass": gateresult.RoleSuccess},
		outcomes:       map[string]string{"pass": "completed"},
	}
	notes := &fakeNoteWriter{}
	coordinator := gatepersist.NewCoordinator(
		notes, notes, fakeHistoryReader{},
		fakeStatusValidator{valid: map[string]bool{"todo": true, "completed": true}},
		base, base, &fakeLeaseReleaser{}, base,
	)
	ctrl := ctlNewRunController(t, RunControllerDeps{
		Transitioner: base,
		ActionSvc:    classActionSvc("balanced", "", nil),
		WorkflowSvc:  defaultWorkflowSvc(),
		Dispatchers:  map[string]AgentDispatcher{"claude": d},
		GateIngest:   &GateIngestDeps{Coordinator: coordinator},
		Router:       newTestRouteService(t, `{}`, repo),
	})
	res := ctlRun(t, ctrl, key, RunOptions{
		EntityType: "bug", ProjectRoot: t.TempDir(), RunID: "run-tc27", SessionID: "sess-tc27", MaxDispatches: 1,
	})
	require.Equal(t, "completed", res.Outcome)
	assert.Contains(t, captured.args, "text")
	require.Len(t, repo.rows, 1)
	assert.Equal(t, "claude", repo.rows[0].Launcher)
	assert.Equal(t, "sonnet", repo.rows[0].RequestedModel)
	assert.Equal(t, "", repo.rows[0].ReportedModel)
	assert.Nil(t, repo.rows[0].OutputTokens)
	assert.Equal(t, models.StepRunResultSucceeded, repo.rows[0].Result)
}

// TestTC27_BugGateResultV1ClaudeTextModeFailure verifies TC-27 failure safety:
// generic failure on bug text mode classifies as partway_failed with no fallback.
func TestTC27_BugGateResultV1ClaudeTextModeFailure(t *testing.T) {
	repo := newRouteMockStepRunRepo()
	codexCalls := 0
	ctrl := ctlNewRunController(t, RunControllerDeps{
		Transitioner: onceStatefulTransitioner("development", map[string][]string{"development": {"completed"}}),
		ActionSvc:    classActionSvc("balanced", "", nil),
		WorkflowSvc:  defaultWorkflowSvc(),
		Dispatchers: map[string]AgentDispatcher{
			"claude": &MockDispatcher{DispatchFunc: func(context.Context, DispatchInput) (*DispatchResult, error) {
				return &DispatchResult{ExitCode: 1, Stderr: "generic bug text failure"}, &AgentFailedError{ExitCode: 1, Stderr: "generic bug text failure"}
			}},
			"codex": &MockDispatcher{DispatchFunc: func(context.Context, DispatchInput) (*DispatchResult, error) {
				codexCalls++
				return &DispatchResult{ExitCode: 0}, nil
			}},
		},
		Router: newTestRouteService(t, `{"routing":{"classes":{"balanced":["claude:sonnet","codex:backup"]}}}`, repo),
	})
	res := ctlRun(t, ctrl, "B042", RunOptions{EntityType: "bug"})
	assert.Equal(t, "failed", res.Outcome)
	assert.Zero(t, codexCalls)
	require.Len(t, repo.rows, 1)
	assert.Equal(t, models.StepRunResultPartwayFailed, repo.rows[0].Result)
	assert.Nil(t, repo.rows[0].OutputTokens)
}

func newIS1TemplateActionSvc(t *testing.T, renderCount *int) *MockActionService {
	t.Helper()
	tmplDir := t.TempDir()
	tmplFile := filepath.Join(tmplDir, "task", "dev.md")
	require.NoError(t, os.MkdirAll(filepath.Dir(tmplFile), 0o755))
	require.NoError(t, os.WriteFile(tmplFile, []byte(`class={{.model_class}}|balanced={{isBalanced .model_class}}|deep={{isDeep .model_class}}|agy={{isAgy .harness}}`), 0o644))
	renderer, err := templates.NewOrchestratorRenderer(tmplDir)
	require.NoError(t, err)
	return &MockActionService{
		GetStatusActionFunc: func(context.Context, string) (*config.OrchestratorAction, error) {
			return &config.OrchestratorAction{Action: config.ActionSpawnAgent, AgentType: "developer", Class: "balanced"}, nil
		},
		GetStatusActionPopulatedFunc: func(_ context.Context, _ string, vars map[string]string) (*config.PopulatedAction, error) {
			*renderCount++
			rendered, rErr := renderer.Render("task/dev.md", vars)
			if rErr != nil {
				return nil, rErr
			}
			return &config.PopulatedAction{Action: config.ActionSpawnAgent, AgentType: "developer", Class: "balanced", Instruction: rendered}, nil
		},
	}
}

// TestIS1_ResolveRenderDispatchProvenance verifies IS-1 (Phase 1 integration):
// Config.Routing -> RouteService -> routing.Resolve -> templates.OrchestratorRenderer
// (seeing model_class + isBalanced before dispatch) -> RunController fallback
// reusing rendered prompt -> step_runs provenance + slog events.
func TestIS1_ResolveRenderDispatchProvenance(t *testing.T) {
	buf := captureSlog(t)
	repo := newRouteMockStepRunRepo()
	renderCount := 0
	var prompts []string
	quotaClaude := readLauncherFixture(t, "claude", "quota_limit_zero_tokens.json")
	ctrl := ctlNewRunController(t, RunControllerDeps{
		Transitioner:    onceStatefulTransitioner("development", map[string][]string{"development": {"completed"}}),
		ActionSvc:       newIS1TemplateActionSvc(t, &renderCount),
		WorkflowSvc:     defaultWorkflowSvc(),
		HarnessResolver: services.NewHarnessResolver(nil),
		Dispatchers: map[string]AgentDispatcher{
			"claude": &MockDispatcher{DispatchFunc: func(_ context.Context, in DispatchInput) (*DispatchResult, error) {
				prompts = append(prompts, in.Instruction)
				return &DispatchResult{ExitCode: 1, Stdout: quotaClaude}, &AgentFailedError{ExitCode: 1, Stdout: quotaClaude}
			}},
			"agy": &MockDispatcher{DispatchFunc: func(_ context.Context, in DispatchInput) (*DispatchResult, error) {
				prompts = append(prompts, in.Instruction)
				return &DispatchResult{ExitCode: 0, Stdout: "RECOMMENDED OUTCOME: pass"}, nil
			}},
		},
		Router: newTestRouteService(t, `{"routing":{"classes":{"balanced":["claude:fixture-sonnet","agy:fixture-neon"]}}}`, repo),
	})
	res := ctlRun(t, ctrl, "T-E07-F46-001", RunOptions{
		EntityType: "task", RunID: "run-is1", HarnessOverride: services.HarnessIdentity{Type: "agy"},
		Observability: obsEnabled(0), MaxDispatches: 1,
	})
	require.Equal(t, "completed", res.Outcome)
	assert.Equal(t, 1, renderCount)
	const wantPrompt = "class=balanced|balanced=true|deep=false|agy=true"
	assert.Equal(t, []string{wantPrompt, wantPrompt}, prompts)
	require.Len(t, repo.rows, 2)
	assert.Equal(t, models.StepRunResultPreworkFailed, repo.rows[0].Result)
	assert.Equal(t, models.StepRunResultSucceeded, repo.rows[1].Result)
	events := parseEvents(t, buf)
	assert.Len(t, eventsByMsg(events, "run.stage.dispatch"), 2)
	assert.Len(t, eventsByMsg(events, "run.stage.route_fallback"), 1)
}

func newTC14PreWorkDispatchers(t *testing.T, counts map[string]int) map[string]AgentDispatcher {
	t.Helper()
	quotaClaude := readLauncherFixture(t, "claude", "quota_limit_zero_tokens.json")
	rejAgy := readLauncherFixture(t, "agy", "unknown_model_exit1.json")
	authCodex := readLauncherFixture(t, "codex", "auth_required_exit1.txt")
	return map[string]AgentDispatcher{
		"claude": &MockDispatcher{DispatchFunc: func(_ context.Context, in DispatchInput) (*DispatchResult, error) {
			counts["claude:"+in.Model]++
			return &DispatchResult{ExitCode: 1, Stdout: quotaClaude}, &AgentFailedError{ExitCode: 1, Stdout: quotaClaude}
		}},
		"codex": &MockDispatcher{DispatchFunc: func(_ context.Context, in DispatchInput) (*DispatchResult, error) {
			counts["codex:"+in.Model]++
			return &DispatchResult{ExitCode: 1, Stderr: authCodex}, &AgentFailedError{ExitCode: 1, Stderr: authCodex}
		}},
		"agy": &MockDispatcher{DispatchFunc: func(_ context.Context, in DispatchInput) (*DispatchResult, error) {
			counts["agy:"+in.Model]++
			return &DispatchResult{ExitCode: 1, Stdout: rejAgy}, &AgentFailedError{ExitCode: 1, Stdout: rejAgy}
		}},
	}
}

// TestTC14_OncePerRouteCeilingAndBudget verifies TC-14 (AC-14):
// 1, 3, and 8 all-prework-failing routes are each tried once, fail naming every
// attempt, and consume exactly 1 dispatch budget slot.
func TestTC14_OncePerRouteCeilingAndBudget(t *testing.T) {
	cases := []struct {
		name   string
		routes []string
	}{
		{"1 candidate", []string{"claude:m1"}},
		{"3 candidates", []string{"claude:m1", "codex:m2", "agy:m3"}},
		{"8 candidates max", []string{"claude:m1", "codex:m2", "agy:m3", "claude:m4", "codex:m5", "agy:m6", "claude:m7", "codex:m8"}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			repo := newRouteMockStepRunRepo()
			counts := make(map[string]int)
			budget := newDispatchBudget(1)
			ctrl := ctlNewRunController(t, RunControllerDeps{
				Transitioner: onceStatefulTransitioner("development", map[string][]string{"development": {"completed"}}),
				ActionSvc:    classActionSvc("balanced", "", nil),
				WorkflowSvc:  defaultWorkflowSvc(),
				Dispatchers:  newTC14PreWorkDispatchers(t, counts),
				Router:       newTestRouteService(t, fmt.Sprintf(`{"routing":{"classes":{"balanced":%s}}}`, jsonStringSlice(tc.routes)), repo),
			})
			res := ctlRun(t, ctrl, "T-E07-F46-001", RunOptions{EntityType: "task", MaxDispatches: 1, dispatchBudget: budget})
			assert.Equal(t, "failed", res.Outcome)
			assert.Equal(t, 1, budget.usedCount(), "all fallback attempts count as 1 dispatch against budget")
			require.Len(t, repo.rows, len(tc.routes))
			for i, r := range tc.routes {
				assert.Equal(t, 1, counts[r], "route %s must be tried exactly once", r)
				assert.Equal(t, i+1, repo.rows[i].Attempt)
				assert.Equal(t, models.StepRunResultPreworkFailed, repo.rows[i].Result)
				assert.Contains(t, res.Error, r)
			}
		})
	}
}

func jsonStringSlice(items []string) string {
	out := "["
	for i, s := range items {
		if i > 0 {
			out += ","
		}
		out += fmt.Sprintf("%q", s)
	}
	return out + "]"
}

// TestTCSR_CanceledDispatchClosesPersistedStepRun verifies C1: canceling the
// dispatch context still closes the persisted SQLite step_runs row with a
// terminal result and ended_at via a bounded non-canceled cleanup context.
func TestTCSR_CanceledDispatchClosesPersistedStepRun(t *testing.T) {
	sqlDB, err := db.InitDB(filepath.Join(t.TempDir(), "c1.db"))
	require.NoError(t, err)
	t.Cleanup(func() { _ = sqlDB.Close() })
	stepRepo := steprun.NewRepository(dbconn.NewDB(sqlDB))
	router := newTestRouteService(t, `{}`, stepRepo)

	runCtx, cancel := context.WithCancel(context.Background())
	ctrl := ctlNewRunController(t, RunControllerDeps{
		Transitioner: onceStatefulTransitioner("development", map[string][]string{"development": {"completed"}}),
		ActionSvc:    classActionSvc("balanced", "", nil),
		WorkflowSvc:  defaultWorkflowSvc(),
		Dispatchers: map[string]AgentDispatcher{"claude": &MockDispatcher{DispatchFunc: func(ctx context.Context, _ DispatchInput) (*DispatchResult, error) {
			cancel()
			return nil, ctx.Err()
		}}},
		Router: router,
	})

	res, runErr := ctrl.Run(runCtx, "T-E07-F46-001", RunOptions{EntityType: "task"})
	require.NoError(t, runErr)
	assert.Equal(t, "failed", res.Outcome)

	row, err := stepRepo.GetByID(context.Background(), 1)
	require.NoError(t, err)
	assert.Equal(t, models.StepRunResultPartwayFailed, row.Result)
	assert.Equal(t, string(routing.FailureUnrecognized), row.FailureClass)
	assert.NotNil(t, row.EndedAt, "canceled dispatch must still persist ended_at")
}

// TestTCSR_AdmittedStageFailureClassPreservesCause verifies C2: internal
// post_dispatch and transition failures record FailureUnrecognized rather than
// FailureInvalidOutput, while worker outcome validation errors stay invalid_output.
func TestTCSR_AdmittedStageFailureClassPreservesCause(t *testing.T) {
	cases := []struct {
		name      string
		stdout    string
		postErr   error
		transErr  error
		wantClass routing.FailureClass
	}{
		{name: "post_dispatch lookup error", stdout: "RECOMMENDED OUTCOME: pass", postErr: errors.New("db timeout"), wantClass: routing.FailureUnrecognized},
		{name: "transition error", stdout: "RECOMMENDED OUTCOME: pass", transErr: errors.New("db locked"), wantClass: routing.FailureUnrecognized},
		{name: "invalid worker outcome", stdout: "RECOMMENDED OUTCOME: bogus", wantClass: routing.FailureInvalidOutput},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			repo := newRouteMockStepRunRepo()
			calls := 0
			tr := &MockTransitioner{
				GetNextStatusFunc: func(_ context.Context, key string) (*services.NextStatusInfo, error) {
					calls++
					if calls > 1 && tc.postErr != nil {
						return nil, tc.postErr
					}
					info := ctlNextInfo("development", "completed")
					info.EntityKey = key
					info.Outcomes = map[string]string{"pass": "completed"}
					return info, nil
				},
				TransitionStatusFunc: func(_ context.Context, _, target string, _ services.TransitionOptions) (*services.TransitionResult, error) {
					if tc.transErr != nil {
						return nil, tc.transErr
					}
					return &services.TransitionResult{ToStatus: target}, nil
				},
			}
			ctrl := ctlNewRunController(t, RunControllerDeps{
				Transitioner: tr,
				ActionSvc:    classActionSvc("balanced", "", nil),
				WorkflowSvc:  defaultWorkflowSvc(),
				Dispatchers: map[string]AgentDispatcher{"claude": &MockDispatcher{DispatchFunc: func(context.Context, DispatchInput) (*DispatchResult, error) {
					return &DispatchResult{ExitCode: 0, Stdout: tc.stdout}, nil
				}}},
				Router: newTestRouteService(t, `{}`, repo),
			})
			res := ctlRun(t, ctrl, "T-E07-F46-001", RunOptions{EntityType: "task", MaxDispatches: 1})
			assert.Equal(t, "failed", res.Outcome)
			require.Len(t, repo.rows, 1)
			assert.Equal(t, models.StepRunResultPartwayFailed, repo.rows[0].Result)
			assert.Equal(t, string(tc.wantClass), repo.rows[0].FailureClass)
		})
	}
}
