package runner

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/jwwelbor/shark-task-manager/internal/config"
	"github.com/jwwelbor/shark-task-manager/internal/gatepersist"
	"github.com/jwwelbor/shark-task-manager/internal/gateresult"
	"github.com/jwwelbor/shark-task-manager/internal/models"
	"github.com/jwwelbor/shark-task-manager/internal/routing"
	"github.com/jwwelbor/shark-task-manager/internal/services"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// routeMockStepRunRepo is an in-memory StepRunRepository fake for runner tests.
type routeMockStepRunRepo struct {
	nextID    int64
	rows      []*models.StepRun
	byID      map[int64]*models.StepRun
	insertErr error
	finishErr error
}

func newRouteMockStepRunRepo() *routeMockStepRunRepo {
	return &routeMockStepRunRepo{byID: make(map[int64]*models.StepRun)}
}

func (m *routeMockStepRunRepo) Insert(_ context.Context, run *models.StepRun) (int64, error) {
	if m.insertErr != nil {
		return 0, m.insertErr
	}
	m.nextID++
	cp := *run
	cp.ID = m.nextID
	m.rows = append(m.rows, &cp)
	m.byID[cp.ID] = &cp
	return cp.ID, nil
}

func (m *routeMockStepRunRepo) Finish(ctx context.Context, id int64, result models.StepRunResult, failureClass string, outputTokens *int, reportedModel string) (bool, error) {
	if err := ctx.Err(); err != nil {
		return false, err
	}
	if m.finishErr != nil {
		return false, m.finishErr
	}
	row, ok := m.byID[id]
	if !ok || row.Result != models.StepRunResultRunning {
		return false, nil
	}
	now := time.Now().UTC()
	row.Result = result
	row.FailureClass = failureClass
	row.OutputTokens = outputTokens
	if reportedModel != "" {
		row.ReportedModel = reportedModel
	}
	row.EndedAt = &now
	return true, nil
}

func (m *routeMockStepRunRepo) FinishBySession(context.Context, models.EntityType, string, string, string) (int64, error) {
	return 0, nil
}

func (m *routeMockStepRunRepo) ListAuthorsForHierarchy(context.Context, models.EntityType, string, []string) ([]routing.Author, error) {
	return nil, nil
}

func newTestRouteService(t *testing.T, rawJSON string, repo services.StepRunRepository) *services.RouteService {
	t.Helper()
	path := filepath.Join(t.TempDir(), ".sharkconfig.json")
	require.NoError(t, os.WriteFile(path, []byte(rawJSON), 0o644))
	cfg, err := config.NewManager(path).Load()
	require.NoError(t, err)
	return services.NewRouteService(cfg, repo, func(routing.Route, string) error { return nil })
}

func classActionSvc(class, effort string, renderCalls *int) *MockActionService {
	return &MockActionService{
		GetStatusActionFunc: func(_ context.Context, _ string) (*config.OrchestratorAction, error) {
			return &config.OrchestratorAction{
				Action:    config.ActionSpawnAgent,
				AgentType: "developer",
				Class:     class,
				Effort:    effort,
			}, nil
		},
		GetStatusActionPopulatedFunc: func(_ context.Context, status string, vars map[string]string) (*config.PopulatedAction, error) {
			if renderCalls != nil {
				*renderCalls++
			}
			return &config.PopulatedAction{
				Action:      config.ActionSpawnAgent,
				AgentType:   "developer",
				Class:       class,
				Effort:      effort,
				Instruction: fmt.Sprintf("step=%s class=%s", status, vars["model_class"]),
			}, nil
		},
	}
}

// TestTC06a_PreWorkFallbackAndObservability verifies TC-06a (AC-06, AC-T2):
// pre-work quota failure falls back to Codex, renders prompt once, records two
// step_runs rows, and emits run.stage.dispatch + run.stage.route_fallback slog
// events and RunProgress fallback notification.
func TestTC06a_PreWorkFallbackAndObservability(t *testing.T) {
	buf := captureSlog(t)
	repo := newRouteMockStepRunRepo()
	router := newTestRouteService(t, `{"routing":{"classes":{"balanced":["claude:fixture-sonnet","codex:fixture-terra"]}}}`, repo)

	renderCalls := 0
	var seenInstructions []string
	claudeFixture := readLauncherFixture(t, "claude", "quota_limit_zero_tokens.json")
	dispatchers := map[string]AgentDispatcher{
		"claude": &MockDispatcher{
			DispatchFunc: func(_ context.Context, in DispatchInput) (*DispatchResult, error) {
				seenInstructions = append(seenInstructions, in.Instruction)
				return &DispatchResult{ExitCode: 1, Stdout: claudeFixture}, &AgentFailedError{ExitCode: 1, Stdout: claudeFixture}
			},
		},
		"codex": &MockDispatcher{
			DispatchFunc: func(_ context.Context, in DispatchInput) (*DispatchResult, error) {
				seenInstructions = append(seenInstructions, in.Instruction)
				return &DispatchResult{ExitCode: 0, Stdout: "RECOMMENDED OUTCOME: pass"}, nil
			},
		},
	}
	ctrl := ctlNewRunController(t, RunControllerDeps{
		Transitioner: onceStatefulTransitioner("development", map[string][]string{"development": {"completed"}}),
		ActionSvc:    classActionSvc("balanced", "high", &renderCalls),
		WorkflowSvc:  defaultWorkflowSvc(),
		Dispatchers:  dispatchers,
		Router:       router,
	})

	var progress []RunProgress
	res := ctlRun(t, ctrl, "T-E07-F46-001", RunOptions{
		EntityType:    "task",
		RunID:         "run-tc06a",
		MaxDispatches: 1,
		Observability: obsEnabled(0),
		Progress:      func(p RunProgress) { progress = append(progress, p) },
	})

	require.Equal(t, "completed", res.Outcome)
	assert.Equal(t, 1, renderCalls, "prompt must be rendered once before fallback loop")
	require.Equal(t, []string{"step=development class=balanced", "step=development class=balanced"}, seenInstructions)
	assertTC06aStepRunsAndLogs(t, repo, parseEvents(t, buf), progress)
}

func assertTC06aStepRunsAndLogs(t *testing.T, repo *routeMockStepRunRepo, events []map[string]any, progress []RunProgress) {
	t.Helper()
	require.Len(t, repo.rows, 2)
	assert.Equal(t, 1, repo.rows[0].Attempt)
	assert.Equal(t, "claude", repo.rows[0].Launcher)
	assert.Equal(t, "fixture-sonnet", repo.rows[0].RequestedModel)
	assert.Equal(t, "balanced", repo.rows[0].ModelClass)
	assert.Equal(t, "workflow_step", repo.rows[0].RouteSource)
	assert.Equal(t, models.StepRunRecordedByRun, repo.rows[0].RecordedBy)
	assert.Equal(t, models.StepRunResultPreworkFailed, repo.rows[0].Result)
	assert.Equal(t, string(routing.FailureQuotaExhausted), repo.rows[0].FailureClass)
	require.NotNil(t, repo.rows[0].OutputTokens)
	assert.Equal(t, 0, *repo.rows[0].OutputTokens)
	assert.NotNil(t, repo.rows[0].EndedAt)

	assert.Equal(t, 2, repo.rows[1].Attempt)
	assert.Equal(t, "codex", repo.rows[1].Launcher)
	assert.Equal(t, "fixture-terra", repo.rows[1].RequestedModel)
	assert.Equal(t, models.StepRunResultSucceeded, repo.rows[1].Result)
	assert.Equal(t, "", repo.rows[1].FailureClass)

	dispatches := eventsByMsg(events, "run.stage.dispatch")
	require.Len(t, dispatches, 2)
	assert.Equal(t, "claude:fixture-sonnet", dispatches[0]["route"])
	assert.Equal(t, "balanced", dispatches[0]["model_class"])
	assert.Equal(t, "workflow_step", dispatches[0]["route_source"])
	assert.Equal(t, float64(1), dispatches[0]["attempt"])
	assert.Equal(t, "codex:fixture-terra", dispatches[1]["route"])
	assert.Equal(t, float64(2), dispatches[1]["attempt"])

	fallbacks := eventsByMsg(events, "run.stage.route_fallback")
	require.Len(t, fallbacks, 1)
	assert.Equal(t, "claude:fixture-sonnet", fallbacks[0]["route"])
	assert.Equal(t, "codex:fixture-terra", fallbacks[0]["next_route"])
	assert.Equal(t, "quota_exhausted", fallbacks[0]["failure_class"])
	assert.Equal(t, float64(1), fallbacks[0]["attempt"])

	foundFallbackProgress := false
	for _, p := range progress {
		if p.Phase == "route_fallback" && p.Route == "claude:fixture-sonnet" && p.NextRoute == "codex:fixture-terra" {
			foundFallbackProgress = true
		}
	}
	assert.True(t, foundFallbackProgress, "expected route_fallback RunProgress callback")
}

// TestTC06a_AllFourPreWorkClassesFallBack covers missing_cli, rejected_model,
// auth_required, and quota_exhausted across Claude, Codex, and agy fixtures.
func TestTC06a_AllFourPreWorkClassesFallBack(t *testing.T) {
	cases := []struct {
		name      string
		launcher  string
		wantClass routing.FailureClass
		failFn    func() (*DispatchResult, error)
	}{
		{"missing_cli", "claude", routing.FailureMissingCLI, func() (*DispatchResult, error) {
			return nil, &ToolNotFoundError{Tool: "claude"}
		}},
		{"rejected_model agy", "agy", routing.FailureRejectedModel, func() (*DispatchResult, error) {
			out := readLauncherFixture(t, "agy", "unknown_model_exit1.json")
			return &DispatchResult{ExitCode: 1, Stdout: out}, &AgentFailedError{ExitCode: 1, Stdout: out}
		}},
		{"auth_required codex", "codex", routing.FailureAuthRequired, func() (*DispatchResult, error) {
			stderr := readLauncherFixture(t, "codex", "auth_required_exit1.txt")
			return &DispatchResult{ExitCode: 1, Stderr: stderr}, &AgentFailedError{ExitCode: 1, Stderr: stderr}
		}},
		{"quota_exhausted agy exit3", "agy", routing.FailureQuotaExhausted, func() (*DispatchResult, error) {
			out := readLauncherFixture(t, "agy", "quota_exit3.json")
			return &DispatchResult{ExitCode: 3, Stdout: out}, &AgentFailedError{ExitCode: 3, Stdout: out}
		}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) { runPreWorkFallbackCase(t, tc.launcher, tc.wantClass, tc.failFn) })
	}
}

func runPreWorkFallbackCase(t *testing.T, launcher string, wantClass routing.FailureClass, failFn func() (*DispatchResult, error)) {
	t.Helper()
	repo := newRouteMockStepRunRepo()
	raw := fmt.Sprintf(`{"routing":{"classes":{"balanced":[%q,"claude:fallback-ok"]}}}`, launcher+":m1")
	router := newTestRouteService(t, raw, repo)
	passFn := func(_ context.Context, in DispatchInput) (*DispatchResult, error) {
		if in.Model == "m1" {
			return failFn()
		}
		return &DispatchResult{ExitCode: 0, Stdout: "RECOMMENDED OUTCOME: pass"}, nil
	}
	dispatchers := map[string]AgentDispatcher{
		launcher: &MockDispatcher{DispatchFunc: passFn},
		"claude": &MockDispatcher{DispatchFunc: passFn},
	}
	ctrl := ctlNewRunController(t, RunControllerDeps{
		Transitioner: onceStatefulTransitioner("development", map[string][]string{"development": {"completed"}}),
		ActionSvc:    classActionSvc("balanced", "", nil),
		WorkflowSvc:  defaultWorkflowSvc(),
		Dispatchers:  dispatchers,
		Router:       router,
	})
	res := ctlRun(t, ctrl, "T-E07-F46-001", RunOptions{EntityType: "task", MaxDispatches: 1})
	require.Equal(t, "completed", res.Outcome)
	require.Len(t, repo.rows, 2)
	assert.Equal(t, models.StepRunResultPreworkFailed, repo.rows[0].Result)
	assert.Equal(t, string(wantClass), repo.rows[0].FailureClass)
	assert.Equal(t, models.StepRunResultSucceeded, repo.rows[1].Result)
}

// TestTC07_PartwayFailureStopsWithoutFallback verifies TC-07 (AC-07):
// failures with output_tokens > 0, unknown (nil) output_tokens, or unrecognized
// class with 0 tokens stop on task.development with 0 fallback attempts.
func TestTC07_PartwayFailureStopsWithoutFallback(t *testing.T) {
	nonzero := readLauncherFixture(t, "claude", "quota_limit_nonzero_tokens.json")
	midturn := readLauncherFixture(t, "codex", "unrecognized_midturn_exit1.txt")
	zero := 0
	cases := []struct {
		name, launcher string
		wantNil        bool
		failFn         func() (*DispatchResult, error)
	}{
		{"output_tokens > 0", "claude", false, func() (*DispatchResult, error) {
			return &DispatchResult{ExitCode: 1, Stdout: nonzero}, &AgentFailedError{ExitCode: 1, Stdout: nonzero}
		}},
		{"unknown output_tokens", "codex", true, func() (*DispatchResult, error) {
			return &DispatchResult{ExitCode: 1, Stderr: midturn}, &AgentFailedError{ExitCode: 1, Stderr: midturn}
		}},
		{"0 tokens unrecognized", "claude", false, func() (*DispatchResult, error) {
			return &DispatchResult{ExitCode: 1, Stderr: "crash", OutputTokens: &zero}, &AgentFailedError{ExitCode: 1, Stderr: "crash"}
		}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			row := runStopWithoutFallbackCase(t, tc.launcher, "agy", tc.failFn)
			assert.Equal(t, models.StepRunResultPartwayFailed, row.Result)
			if tc.wantNil {
				assert.Nil(t, row.OutputTokens)
			}
		})
	}
}

func runStopWithoutFallbackCase(t *testing.T, primary, backup string, failFn func() (*DispatchResult, error)) *models.StepRun {
	t.Helper()
	repo := newRouteMockStepRunRepo()
	raw := fmt.Sprintf(`{"routing":{"classes":{"balanced":[%q,%q]}}}`, primary+":primary", backup+":backup")
	backupCalls := 0
	dispatchFn := func(_ context.Context, in DispatchInput) (*DispatchResult, error) {
		if in.Model == "backup" {
			backupCalls++
			return &DispatchResult{ExitCode: 0}, nil
		}
		return failFn()
	}
	ctrl := ctlNewRunController(t, RunControllerDeps{
		Transitioner: onceStatefulTransitioner("development", map[string][]string{"development": {"completed"}}),
		ActionSvc:    classActionSvc("balanced", "", nil),
		WorkflowSvc:  defaultWorkflowSvc(),
		Dispatchers:  map[string]AgentDispatcher{primary: &MockDispatcher{DispatchFunc: dispatchFn}, backup: &MockDispatcher{DispatchFunc: dispatchFn}},
		Router:       newTestRouteService(t, raw, repo),
	})
	res := ctlRun(t, ctrl, "T-E07-F46-001", RunOptions{EntityType: "task"})
	assert.Equal(t, "failed", res.Outcome)
	assert.Equal(t, "development", res.FinalStatus)
	assert.Zero(t, backupCalls)
	require.Len(t, repo.rows, 1)
	return repo.rows[0]
}

// TestTC08_AdmittedFailAndBlockedVerdictNoFallback verifies TC-08 (AC-08):
// admitted fail and blocked verdicts (legacy and gate_result_v1) never trigger
// fallback and record a single succeeded step_runs row.
func TestTC08_AdmittedFailAndBlockedVerdictNoFallback(t *testing.T) {
	t.Run("legacy fail verdict", func(t *testing.T) {
		repo := newRouteMockStepRunRepo()
		router := newTestRouteService(t, `{"routing":{"classes":{"balanced":["claude:m1","codex:m2"]}}}`, repo)
		codexCalls := 0
		tr := &MockTransitioner{
			GetNextStatusFunc: func(_ context.Context, key string) (*services.NextStatusInfo, error) {
				info := ctlNextInfo("code_review", "completed", "development")
				info.EntityKey = key
				info.Outcomes = map[string]string{"pass": "completed", "fail": "development"}
				return info, nil
			},
			TransitionStatusFunc: func(_ context.Context, _, target string, _ services.TransitionOptions) (*services.TransitionResult, error) {
				return &services.TransitionResult{ToStatus: target}, nil
			},
		}
		ctrl := ctlNewRunController(t, RunControllerDeps{
			Transitioner: tr,
			ActionSvc:    classActionSvc("balanced", "", nil),
			WorkflowSvc:  defaultWorkflowSvc(),
			Dispatchers: map[string]AgentDispatcher{
				"claude": &MockDispatcher{DispatchFunc: func(context.Context, DispatchInput) (*DispatchResult, error) {
					return &DispatchResult{ExitCode: 0, Stdout: "RECOMMENDED OUTCOME: fail"}, nil
				}},
				"codex": &MockDispatcher{DispatchFunc: func(context.Context, DispatchInput) (*DispatchResult, error) {
					codexCalls++
					return &DispatchResult{ExitCode: 0}, nil
				}},
			},
			Router: router,
		})
		res := ctlRun(t, ctrl, "T-E07-F46-001", RunOptions{EntityType: "task", MaxDispatches: 1})
		assert.Equal(t, "completed", res.Outcome)
		assert.Zero(t, codexCalls)
		require.Len(t, repo.rows, 1)
		assert.Equal(t, models.StepRunResultSucceeded, repo.rows[0].Result)
		assert.Equal(t, "", repo.rows[0].FailureClass)
	})

	for _, verdict := range []struct {
		name, outcome, fields string
		role                  gateresult.OutcomeRole
		target                string
	}{
		{name: "gate_result_v1 fail", outcome: "fail", fields: `,"no_kickback_reason":"rework needed"`, role: gateresult.RoleRouteRework, target: "development"},
		{name: "gate_result_v1 blocked", outcome: "blocked", fields: `,"no_kickback_reason":"waiting on spec"`, role: gateresult.RoleBlocked, target: "todo"},
	} {
		t.Run(verdict.name, func(t *testing.T) {
			runTC08GateVerdict(t, verdict.outcome, verdict.fields, verdict.role, verdict.target)
		})
	}
}

func runTC08GateVerdict(t *testing.T, outcome, fields string, role gateresult.OutcomeRole, target string) {
	t.Helper()
	const key = "E01-F01-001"
	repo := newRouteMockStepRunRepo()
	router := newTestRouteService(t, `{"routing":{"classes":{"balanced":["claude:m1","codex:m2"]}}}`, repo)
	base := &e2eGateTransitioner{
		status:         map[string]string{key: "todo"},
		resultContract: resultContractGateResultV1,
		outcomeRoles:   map[string]gateresult.OutcomeRole{outcome: role, "pass": gateresult.RoleSuccess},
		outcomes:       map[string]string{outcome: target, "pass": "completed"},
	}
	notes := &fakeNoteWriter{}
	coordinator := gatepersist.NewCoordinator(
		notes, notes, fakeHistoryReader{},
		fakeStatusValidator{valid: map[string]bool{"todo": true, "development": true, "completed": true}},
		base, base, &fakeLeaseReleaser{}, base,
	)
	codexCalls := 0
	ctrl := ctlNewRunController(t, RunControllerDeps{
		Transitioner: base,
		ActionSvc:    classActionSvc("balanced", "", nil),
		WorkflowSvc:  defaultWorkflowSvc(),
		Dispatchers: map[string]AgentDispatcher{
			"claude": &MockDispatcher{DispatchFunc: func(context.Context, DispatchInput) (*DispatchResult, error) {
				env := fmt.Sprintf(`{"kind":"final","recommended_outcome":%q,"evidence":[],"gate_result":{"schema_version":1,"summary":"verdict"%s}}`, outcome, fields)
				return &DispatchResult{ExitCode: 0, Stdout: env}, nil
			}},
			"codex": &MockDispatcher{DispatchFunc: func(context.Context, DispatchInput) (*DispatchResult, error) {
				codexCalls++
				return &DispatchResult{ExitCode: 0}, nil
			}},
		},
		GateIngest: &GateIngestDeps{Coordinator: coordinator},
		Router:     router,
	})
	res := ctlRun(t, ctrl, key, RunOptions{
		EntityType: "task", ProjectRoot: t.TempDir(), RunID: "run-tc08-gate", SessionID: "sess-tc08", MaxDispatches: 1,
	})
	assert.NotEqual(t, "failed", res.Outcome)
	assert.Zero(t, codexCalls)
	require.Len(t, repo.rows, 1)
	assert.Equal(t, models.StepRunResultSucceeded, repo.rows[0].Result)
	assert.Equal(t, "", repo.rows[0].FailureClass)
}

// TestTC13_UnrecognizedErrorsStopWithoutFallback verifies TC-13 (AC-13):
// unrecognized errors across all 3 launchers classify as partway_failed and
// never fall back to candidate 2.
func TestTC13_UnrecognizedErrorsStopWithoutFallback(t *testing.T) {
	cases := []struct {
		name, launcher string
		wantClass      routing.FailureClass
		failFn         func() (*DispatchResult, error)
	}{
		{"claude generic stderr", "claude", routing.FailureUnrecognized, func() (*DispatchResult, error) {
			return &DispatchResult{ExitCode: 1, Stderr: "upstream connection reset"}, &AgentFailedError{ExitCode: 1, Stderr: "upstream connection reset"}
		}},
		{"codex diff rate limit", "codex", routing.FailureUnrecognized, func() (*DispatchResult, error) {
			return &DispatchResult{ExitCode: 1, Stderr: "+ // TODO: handle rate limit"}, &AgentFailedError{ExitCode: 1, Stderr: "+ // TODO: handle rate limit"}
		}},
		{"agy truncated json", "agy", routing.FailureInvalidOutput, func() (*DispatchResult, error) {
			return &DispatchResult{ExitCode: 2, Stdout: `{"error":`}, &AgentFailedError{ExitCode: 2, Stdout: `{"error":`}
		}},
		{"context deadline exceeded", "claude", routing.FailureUnrecognized, func() (*DispatchResult, error) {
			return nil, context.DeadlineExceeded
		}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			row := runStopWithoutFallbackCase(t, tc.launcher, "codex", tc.failFn)
			assert.Equal(t, models.StepRunResultPartwayFailed, row.Result)
			assert.Equal(t, string(tc.wantClass), row.FailureClass)
		})
	}
}

// TestTC12a_MixedPartwayAndPreworkExhaustionSummary verifies B2: when attempt 1
// fails partway on a rerunnable review step (clean tree) and the final route
// fails pre-work, the exhaustion summary reports accurate per-attempt phases
// instead of falsely claiming all routes pre-work failed.
func TestTC12a_MixedPartwayAndPreworkExhaustionSummary(t *testing.T) {
	repoDir := initCleanGitRepoForRerun(t)
	repo := newRouteMockStepRunRepo()
	quotaCodex := readLauncherFixture(t, "codex", "quota_startup_exit1.txt")
	partwayTokens := 120
	ctrl := ctlNewRunController(t, RunControllerDeps{
		Transitioner: onceStatefulTransitioner("code_review", map[string][]string{"code_review": {"completed"}}),
		ActionSvc:    reviewActionSvc("code_review", "balanced", []string{"task.development"}),
		WorkflowSvc:  qaWorkflowSvc(),
		Dispatchers: map[string]AgentDispatcher{
			"claude": &MockDispatcher{DispatchFunc: func(context.Context, DispatchInput) (*DispatchResult, error) {
				return &DispatchResult{ExitCode: 1, Stderr: "mid-turn error", OutputTokens: &partwayTokens},
					&AgentFailedError{ExitCode: 1, Stderr: "mid-turn error"}
			}},
			"codex": &MockDispatcher{DispatchFunc: func(context.Context, DispatchInput) (*DispatchResult, error) {
				return &DispatchResult{ExitCode: 1, Stderr: quotaCodex}, &AgentFailedError{ExitCode: 1, Stderr: quotaCodex}
			}},
		},
		Router: newTestRouteService(t, `{"routing":{"classes":{"balanced":["claude:m1","codex:m2"]}}}`, repo),
	})
	res := ctlRun(t, ctrl, "E07-F46", RunOptions{EntityType: "feature", ProjectRoot: repoDir, WorkingDir: repoDir})
	assert.Equal(t, "failed", res.Outcome)
	require.Len(t, repo.rows, 2)
	assert.Equal(t, models.StepRunResultPartwayFailed, repo.rows[0].Result)
	assert.Equal(t, models.StepRunResultPreworkFailed, repo.rows[1].Result)
	assert.NotContains(t, res.Error, "all 2 routes pre-work failed")
	assert.Contains(t, res.Error, "claude:m1 (partway_failed:")
	assert.Contains(t, res.Error, "codex:m2 (prework_failed: quota_exhausted)")
}
