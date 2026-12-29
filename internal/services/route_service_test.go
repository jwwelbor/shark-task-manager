package services

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/jwwelbor/shark-task-manager/internal/config"
	"github.com/jwwelbor/shark-task-manager/internal/models"
	"github.com/jwwelbor/shark-task-manager/internal/repository/steprun"
	"github.com/jwwelbor/shark-task-manager/internal/routing"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// Compile-time check that steprun.Repository satisfies services.StepRunRepository.
var _ StepRunRepository = (*steprun.Repository)(nil)

// inMemoryStepRunRepo is a pure in-memory fake implementing StepRunRepository
// (no real SQLite DB per Testing Golden Rule).
type inMemoryStepRunRepo struct {
	nextID      int64
	rows        map[int64]*models.StepRun
	order       []int64
	insertErr   error
	finishErr   error
	authors     []routing.Author
	authorsErr  error
	authorCalls int
}

func newInMemoryStepRunRepo() *inMemoryStepRunRepo {
	return &inMemoryStepRunRepo{rows: make(map[int64]*models.StepRun)}
}

func (m *inMemoryStepRunRepo) Insert(_ context.Context, run *models.StepRun) (int64, error) {
	if m.insertErr != nil {
		return 0, m.insertErr
	}
	m.nextID++
	cp := *run
	cp.ID = m.nextID
	if cp.Result == "" {
		cp.Result = models.StepRunResultRunning
	}
	m.rows[cp.ID] = &cp
	m.order = append(m.order, cp.ID)
	return cp.ID, nil
}

func (m *inMemoryStepRunRepo) Finish(_ context.Context, id int64, result models.StepRunResult, failureClass string, outputTokens *int, reportedModel string) (bool, error) {
	if m.finishErr != nil {
		return false, m.finishErr
	}
	row, ok := m.rows[id]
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

func (m *inMemoryStepRunRepo) FinishBySession(_ context.Context, entityType models.EntityType, entityKey, sessionID, outcome string) (int64, error) {
	if m.finishErr != nil {
		return 0, m.finishErr
	}
	target := models.StepRunResultSucceeded
	if outcome == steprun.OutcomeRouteUnavailable {
		target = models.StepRunResultPreworkFailed
	}
	key := strings.ToUpper(strings.TrimSpace(entityKey))
	var count int64
	now := time.Now().UTC()
	for _, id := range m.order {
		row := m.rows[id]
		if row.EntityType == entityType &&
			strings.ToUpper(strings.TrimSpace(row.EntityKey)) == key &&
			row.SessionID == sessionID &&
			row.RecordedBy == models.StepRunRecordedByClaim &&
			row.Result == models.StepRunResultRunning {
			row.Result = target
			row.EndedAt = &now
			count++
		}
	}
	return count, nil
}

func (m *inMemoryStepRunRepo) ListAuthorsForHierarchy(_ context.Context, _ models.EntityType, _ string, _ []string) ([]routing.Author, error) {
	m.authorCalls++
	if m.authorsErr != nil {
		return nil, m.authorsErr
	}
	return m.authors, nil
}

func loadConfigFromJSON(t *testing.T, raw string) *config.Config {
	t.Helper()
	path := filepath.Join(t.TempDir(), ".sharkconfig.json")
	require.NoError(t, os.WriteFile(path, []byte(raw), 0o644))
	cfg, err := config.NewManager(path).Load()
	require.NoError(t, err)
	return cfg
}

// TestTC02_RouteService_ProjectClassReplacesShipped verifies TC-02 (AC-02):
// routing.classes.balanced replaces shipped routes without merging.
func TestTC02_RouteService_ProjectClassReplacesShipped(t *testing.T) {
	cfg := loadConfigFromJSON(t, `{"routing":{"classes":{"balanced":["codex:fixture-terra"]}}}`)
	svc := NewRouteService(cfg, nil, func(routing.Route, string) error { return nil })

	balancedDec, err := svc.Resolve(context.Background(), RouteRequest{
		EntityType: "task",
		EntityKey:  "T-E07-F46-001",
		Step:       "development",
		Action:     &config.OrchestratorAction{Action: config.ActionSpawnAgent, Class: "balanced", Effort: "high"},
	})
	require.NoError(t, err)
	assert.Equal(t, "balanced", balancedDec.Class)
	assert.Equal(t, routing.ListOriginProject, balancedDec.ListOrigin)
	assert.Equal(t, "codex:fixture-terra", balancedDec.Chosen.String())
	assert.Len(t, balancedDec.Candidates, 1)
	assert.Empty(t, balancedDec.Fallbacks)

	deepDec, err := svc.Resolve(context.Background(), RouteRequest{
		EntityType: "feature",
		EntityKey:  "E07-F46",
		Step:       "specification",
		Action:     &config.OrchestratorAction{Action: config.ActionSpawnAgent, Class: "deep", Effort: "high"},
	})
	require.NoError(t, err)
	assert.Equal(t, routing.ListOriginShipped, deepDec.ListOrigin)
	assert.Equal(t, "claude:opus", deepDec.Chosen.String())
}

// TestTC03_RouteService_LegacyPinAndApply verifies TC-03 (AC-03):
// routing.steps overrides legacy provider/model pins, while unoverridden
// legacy workflow_step pins stay untouched under Apply.
func TestTC03_RouteService_LegacyPinAndApply(t *testing.T) {
	legacy := &config.OrchestratorAction{Action: config.ActionSpawnAgent, Provider: "anthropic", Model: "opus", Effort: "high"}
	req := RouteRequest{EntityType: "feature", Step: "specification", Action: legacy}

	t.Run("Case A: config_step direct route overrides legacy pin", func(t *testing.T) {
		svc := NewRouteService(loadConfigFromJSON(t, `{"routing":{"steps":{"feature.specification":"agy:fixture-neon"}}}`), nil, nil)
		dec, err := svc.Resolve(context.Background(), req)
		require.NoError(t, err)
		assert.Equal(t, routing.SourceConfigStep, dec.Source)
		assert.Equal(t, "agy:fixture-neon", dec.Chosen.String())
		assert.Equal(t, "", dec.Class)
		pop := &config.PopulatedAction{Action: config.ActionSpawnAgent, Provider: "anthropic", Model: "opus", Effort: "high"}
		svc.Apply(pop, dec)
		assert.Equal(t, "agy", pop.Provider)
		assert.Equal(t, "fixture-neon", pop.Model)
		assert.Equal(t, "high", pop.Effort)
	})

	t.Run("Case B: config_step class expands through project classes", func(t *testing.T) {
		svc := NewRouteService(loadConfigFromJSON(t, `{"routing":{"classes":{"deep":["codex:fixture-sol"]},"steps":{"feature.specification":"deep"}}}`), nil, nil)
		dec, err := svc.Resolve(context.Background(), req)
		require.NoError(t, err)
		assert.Equal(t, routing.SourceConfigStep, dec.Source)
		assert.Equal(t, "deep", dec.Class)
		pop := &config.PopulatedAction{Action: config.ActionSpawnAgent, Provider: "anthropic", Model: "opus"}
		svc.Apply(pop, dec)
		assert.Equal(t, "openai", pop.Provider)
		assert.Equal(t, "fixture-sol", pop.Model)
	})

	t.Run("Case C: unoverridden legacy pin left untouched by Apply", func(t *testing.T) {
		svc := NewRouteService(loadConfigFromJSON(t, `{}`), nil, nil)
		dec, err := svc.Resolve(context.Background(), req)
		require.NoError(t, err)
		assert.Equal(t, routing.SourceWorkflowStep, dec.Source)
		pop := &config.PopulatedAction{Action: config.ActionSpawnAgent, Provider: "codex", Model: "custom-pin"}
		svc.Apply(pop, dec)
		assert.Equal(t, "codex", pop.Provider)
		assert.Equal(t, "custom-pin", pop.Model)
	})
}

// TestTC16a_RouteService_Precedence verifies TC-16a (AC-16):
// flag (--route) > config_step (routing.steps) > workflow_step.
func TestTC16a_RouteService_Precedence(t *testing.T) {
	cfg := loadConfigFromJSON(t, `{"routing":{"steps":{"feature.specification":"codex:fixture-sol"}}}`)
	svc := NewRouteService(cfg, nil, func(routing.Route, string) error { return nil })
	wfAction := &config.OrchestratorAction{Action: config.ActionSpawnAgent, Class: "deep"}

	decFlag, err := svc.Resolve(context.Background(), RouteRequest{
		EntityType: "feature", Step: "specification", Action: wfAction, Override: "agy:fixture-neon",
	})
	require.NoError(t, err)
	assert.Equal(t, routing.SourceFlag, decFlag.Source)
	assert.Equal(t, "agy:fixture-neon", decFlag.Chosen.String())
	assert.Equal(t, "", decFlag.Class)

	decCfg, err := svc.Resolve(context.Background(), RouteRequest{
		EntityType: "feature", Step: "specification", Action: wfAction,
	})
	require.NoError(t, err)
	assert.Equal(t, routing.SourceConfigStep, decCfg.Source)
	assert.Equal(t, "codex:fixture-sol", decCfg.Chosen.String())

	svcNoStep := NewRouteService(loadConfigFromJSON(t, `{}`), nil, func(routing.Route, string) error { return nil })
	decWf, err := svcNoStep.Resolve(context.Background(), RouteRequest{
		EntityType: "feature", Step: "specification", Action: wfAction,
	})
	require.NoError(t, err)
	assert.Equal(t, routing.SourceWorkflowStep, decWf.Source)
	assert.Equal(t, "claude:opus", decWf.Chosen.String())
	assert.Equal(t, "deep", decWf.Class)
}

func TestRouteService_MalformedRoutingConfigFailsLoudly(t *testing.T) {
	cfg := loadConfigFromJSON(t, `{"routing":{"classes":{"deep":["claude:opus","badlauncher:x"]}}}`)
	svc := NewRouteService(cfg, nil, nil)

	_, err := svc.Resolve(context.Background(), RouteRequest{
		EntityType: "feature", Step: "specification",
		Action: &config.OrchestratorAction{Action: config.ActionSpawnAgent, Class: "deep"},
	})
	require.Error(t, err)
	assert.Contains(t, err.Error(), "routing.classes.deep[1]")
}

func TestRouteService_StartHostRun_MatchesDecisionAndOverride(t *testing.T) {
	cfg := loadConfigFromJSON(t, `{"routing":{"classes":{"balanced":["claude:sonnet","codex:fixture-terra"]}}}`)
	repo := newInMemoryStepRunRepo()
	svc := NewRouteService(cfg, repo, func(routing.Route, string) error { return nil })
	action := &config.OrchestratorAction{Action: config.ActionSpawnAgent, Class: "balanced"}

	idChosen, err := svc.StartHostRun(context.Background(), HostRunInput{
		EntityType: "task", EntityKey: "T-E07-F46-001", Step: "development",
		SessionID: "sess-1", Route: "claude:sonnet", Action: action,
	})
	require.NoError(t, err)
	assert.Equal(t, "balanced", repo.rows[idChosen].ModelClass)
	assert.Equal(t, "workflow_step", repo.rows[idChosen].RouteSource)
	assert.Equal(t, models.StepRunRecordedByClaim, repo.rows[idChosen].RecordedBy)

	idFallback, err := svc.StartHostRun(context.Background(), HostRunInput{
		EntityType: "task", EntityKey: "T-E07-F46-001", Step: "development",
		SessionID: "sess-2", Route: "codex:fixture-terra", Action: action,
	})
	require.NoError(t, err)
	assert.Equal(t, "balanced", repo.rows[idFallback].ModelClass)
	assert.Equal(t, "workflow_step", repo.rows[idFallback].RouteSource)
	assert.Equal(t, "codex", repo.rows[idFallback].Launcher)
	assert.Equal(t, "fixture-terra", repo.rows[idFallback].RequestedModel)

	idOverride, err := svc.StartHostRun(context.Background(), HostRunInput{
		EntityType: "task", EntityKey: "T-E07-F46-001", Step: "development",
		SessionID: "sess-3", Route: "agy:fixture-neon", Action: action,
	})
	require.NoError(t, err)
	assert.Equal(t, "", repo.rows[idOverride].ModelClass)
	assert.Equal(t, "flag", repo.rows[idOverride].RouteSource)
	assert.Equal(t, "agy", repo.rows[idOverride].Launcher)
}

func seedClaimAndRunRows(t *testing.T, repo *inMemoryStepRunRepo) (int64, int64, int64) {
	t.Helper()
	ctx := context.Background()
	id1, err := repo.Insert(ctx, &models.StepRun{
		EntityType: models.EntityTypeTask, EntityKey: "T-E07-F46-001", Step: "development",
		Attempt: 1, Launcher: "claude", RequestedModel: "sonnet", RouteSource: "workflow_step",
		RecordedBy: models.StepRunRecordedByClaim, SessionID: "sess-1", Result: models.StepRunResultRunning,
	})
	require.NoError(t, err)
	id2, err := repo.Insert(ctx, &models.StepRun{
		EntityType: models.EntityTypeTask, EntityKey: "T-E07-F46-001", Step: "development",
		Attempt: 1, Launcher: "claude", RequestedModel: "sonnet", RouteSource: "workflow_step",
		RecordedBy: models.StepRunRecordedByClaim, SessionID: "sess-2", Result: models.StepRunResultRunning,
	})
	require.NoError(t, err)
	id3, err := repo.Insert(ctx, &models.StepRun{
		EntityType: models.EntityTypeTask, EntityKey: "T-E07-F46-001", Step: "development",
		Attempt: 1, Launcher: "claude", RequestedModel: "sonnet", RouteSource: "workflow_step",
		RecordedBy: models.StepRunRecordedByRun, SessionID: "sess-1", Result: models.StepRunResultRunning,
	})
	require.NoError(t, err)
	return id1, id2, id3
}

// TestTC11b_ClaimService_ReleaseClosesStepRunsHook verifies TC-11b (AC-11, REQ-F-018):
// ClaimService.Release closes claim-recorded step_runs for the released session
// as prework_failed on outcome "route_unavailable" and as succeeded otherwise,
// leaving other sessions, run-recorded rows, and already-closed rows untouched.
func TestTC11b_ClaimService_ReleaseClosesStepRunsHook(t *testing.T) {
	cases := []struct {
		name       string
		outcome    string
		wantResult models.StepRunResult
	}{
		{name: "route_unavailable closes as prework_failed", outcome: steprun.OutcomeRouteUnavailable, wantResult: models.StepRunResultPreworkFailed},
		{name: "completed closes as succeeded", outcome: "completed", wantResult: models.StepRunResultSucceeded},
		{name: "failed closes as succeeded", outcome: "failed", wantResult: models.StepRunResultSucceeded},
		{name: "empty defaults to released and closes as succeeded", outcome: "", wantResult: models.StepRunResultSucceeded},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			stepRepo := newInMemoryStepRunRepo()
			id1, id2, idRun := seedClaimAndRunRows(t, stepRepo)
			routeSvc := NewRouteService(nil, stepRepo, nil)

			claimRepo := &mockClaimRepo{
				ReleaseSessionFn: func(context.Context, string, string, string) (bool, error) { return true, nil },
			}
			claimSvc := NewClaimService(claimRepo, durationPtr(time.Minute))
			claimSvc.SetStepRunCloser(routeSvc)

			released, err := claimSvc.Release(context.Background(), "task", "T-E07-F46-001", "sess-1", tc.outcome, false)
			require.NoError(t, err)
			require.True(t, released)

			assert.Equal(t, tc.wantResult, stepRepo.rows[id1].Result)
			assert.NotNil(t, stepRepo.rows[id1].EndedAt)
			assert.Equal(t, models.StepRunResultRunning, stepRepo.rows[id2].Result, "other session must stay running")
			assert.Equal(t, models.StepRunResultRunning, stepRepo.rows[idRun].Result, "run-recorded row must stay running")

			_, err = claimSvc.Release(context.Background(), "task", "T-E07-F46-001", "sess-1", "different", false)
			require.NoError(t, err)
			assert.Equal(t, tc.wantResult, stepRepo.rows[id1].Result)
		})
	}
}

func TestTC11b_ClaimService_ReleaseStepRunHookErrorDoesNotFailRelease(t *testing.T) {
	stepRepo := newInMemoryStepRunRepo()
	stepRepo.finishErr = errors.New("db busy")
	routeSvc := NewRouteService(nil, stepRepo, nil)
	claimRepo := &mockClaimRepo{
		ReleaseSessionFn: func(context.Context, string, string, string) (bool, error) { return true, nil },
	}
	claimSvc := NewClaimService(claimRepo, durationPtr(time.Minute))
	claimSvc.SetStepRunCloser(routeSvc)

	released, err := claimSvc.Release(context.Background(), "task", "T-E07-F46-001", "sess-1", "completed", false)
	require.NoError(t, err)
	assert.True(t, released)
}

// TestTC11b_ClaimService_SharedSessionReleaseScopesToEntity verifies that
// releasing one entity (directly or via ReleaseCompensating) does not close
// another entity's running claim row that shares the same session_id.
func TestTC11b_ClaimService_SharedSessionReleaseScopesToEntity(t *testing.T) {
	ctx := context.Background()
	stepRepo := newInMemoryStepRunRepo()
	idA, err := stepRepo.Insert(ctx, &models.StepRun{
		EntityType: models.EntityTypeTask, EntityKey: "T-E07-F46-001", Step: "development",
		Attempt: 1, Launcher: "claude", RequestedModel: "opus", RouteSource: "workflow_step",
		RecordedBy: models.StepRunRecordedByClaim, SessionID: "sess-shared", Result: models.StepRunResultRunning,
	})
	require.NoError(t, err)
	idB, err := stepRepo.Insert(ctx, &models.StepRun{
		EntityType: models.EntityTypeTask, EntityKey: "T-E07-F46-002", Step: "development",
		Attempt: 1, Launcher: "claude", RequestedModel: "opus", RouteSource: "workflow_step",
		RecordedBy: models.StepRunRecordedByClaim, SessionID: "sess-shared", Result: models.StepRunResultRunning,
	})
	require.NoError(t, err)

	routeSvc := NewRouteService(nil, stepRepo, nil)
	claimRepo := &mockClaimRepo{
		ReleaseSessionFn: func(context.Context, string, string, string) (bool, error) { return true, nil },
	}
	claimSvc := NewClaimService(claimRepo, durationPtr(time.Minute))
	claimSvc.SetStepRunCloser(routeSvc)

	released, err := claimSvc.Release(ctx, "task", "T-E07-F46-001", "sess-shared", steprun.OutcomeRouteUnavailable, false)
	require.NoError(t, err)
	require.True(t, released)
	assert.Equal(t, models.StepRunResultPreworkFailed, stepRepo.rows[idA].Result)
	assert.Equal(t, models.StepRunResultRunning, stepRepo.rows[idB].Result, "releasing task A must leave task B running")

	released, err = claimSvc.ReleaseCompensating(ctx, "task", "T-E07-F46-002", "sess-shared", "completed")
	require.NoError(t, err)
	require.True(t, released)
	assert.Equal(t, models.StepRunResultSucceeded, stepRepo.rows[idB].Result)
	assert.Equal(t, models.StepRunResultPreworkFailed, stepRepo.rows[idA].Result)
}
