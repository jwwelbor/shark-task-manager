package services

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"testing"

	"github.com/jwwelbor/shark-task-manager/internal/config"
	"github.com/jwwelbor/shark-task-manager/internal/models"
	"github.com/jwwelbor/shark-task-manager/internal/repository"
	"github.com/jwwelbor/shark-task-manager/internal/test"
	"github.com/jwwelbor/shark-task-manager/internal/workflow"
	"github.com/stretchr/testify/require"
)

var errB100Aggregate = errors.New("injected aggregate failure")

type b100FailEpicRefresh struct {
	AggregateMutationRepository
	observedStatus string
	observedLedger int
}

func (b *b100FailEpicRefresh) GetEpicForStatusTx(ctx context.Context, tx *sql.Tx, _ int64) (*models.Epic, error) {
	if err := tx.QueryRowContext(ctx, "SELECT status FROM features WHERE key='E77-F01'").Scan(&b.observedStatus); err != nil {
		return nil, err
	}
	if err := tx.QueryRowContext(ctx, "SELECT COUNT(*) FROM advance_guard_consumptions").Scan(&b.observedLedger); err != nil {
		return nil, err
	}
	return nil, errB100Aggregate
}

func TestB100ExpectedSourceFeatureAggregateRollback(t *testing.T) {
	ctx := context.Background()
	raw := test.NewIsolatedTestDB(t)
	db := repository.NewDB(raw)
	features, epics := repository.NewFeatureRepository(db), repository.NewEpicRepository(db)
	history := repository.NewEntityHistoryRepository(db)
	wf := newTestFeatureWorkflowServiceWithCascade(t)
	entity := NewEntityService(wf)
	entity.SetHistoryRepo(history)
	entity.SetAdvanceGuard(config.AdvanceGuardConfig{Enabled: true}, repository.NewAdvanceGuardRepository(db))
	svc := NewFeatureService(features, entity, NewFeatureRepositoryAdapter(features), nil, epics)
	failing := &b100FailEpicRefresh{AggregateMutationRepository: repository.NewProgressMutationRepository()}
	svc.SetAggregateMutationCoordinator(NewAggregateMutationCoordinator(failing, wf))
	epic := &models.Epic{BaseEntity: models.BaseEntity{Key: "E77", Title: "Epic"}, Status: models.EpicStatusActive, Priority: models.PriorityMedium}
	require.NoError(t, epics.Create(ctx, epic))
	feature := &models.Feature{BaseEntity: models.BaseEntity{Key: "E77-F01", Title: "Feature"}, EpicID: epic.ID, Status: models.FeatureStatusActive}
	require.NoError(t, features.Create(ctx, feature))
	_, err := svc.TransitionStatus(ctx, feature.Key, "completed", TransitionOptions{ExpectedSource: "active", GuardAdvance: true, FromStatus: "active", Outcome: "pass", SessionID: "b100"})
	require.ErrorIs(t, err, errB100Aggregate)
	require.Equal(t, "completed", failing.observedStatus)
	require.Equal(t, 1, failing.observedLedger)
	current, err := features.GetByKey(ctx, feature.Key)
	require.NoError(t, err)
	require.Equal(t, models.FeatureStatusActive, current.Status)
	var count int
	require.NoError(t, raw.QueryRowContext(ctx, "SELECT COUNT(*) FROM entity_history WHERE entity_type='feature' AND entity_id=?", feature.ID).Scan(&count))
	require.Zero(t, count)
	require.NoError(t, raw.QueryRowContext(ctx, "SELECT COUNT(*) FROM advance_guard_consumptions").Scan(&count))
	require.Zero(t, count)
	currentEpic, err := epics.GetByKey(ctx, epic.Key)
	require.NoError(t, err)
	require.Equal(t, models.EpicStatusActive, currentEpic.Status)
}

type b100CompetingFeatureUpdate struct {
	EntityRepository
	db     *sql.DB
	called bool
}

func (r *b100CompetingFeatureUpdate) UpdateStatusIfCurrent(ctx context.Context, id int64, source, target string) (bool, error) {
	r.called = true
	if _, err := r.db.ExecContext(ctx, "UPDATE features SET status='on_hold' WHERE id=?", id); err != nil {
		return false, err
	}
	return r.EntityRepository.UpdateStatusIfCurrent(ctx, id, source, target)
}

func TestB100ExpectedSourceRealConditionalWritePreservesCompetingUpdate(t *testing.T) {
	for _, enabled := range []bool{false, true} {
		t.Run(fmt.Sprintf("guard=%t", enabled), func(t *testing.T) { b100FeatureSourceRace(t, enabled) })
	}
}

func b100FeatureSourceRace(t *testing.T, enabled bool) {
	t.Helper()
	ctx := context.Background()
	raw := test.NewIsolatedTestDB(t)
	db := repository.NewDB(raw)
	features, epics := repository.NewFeatureRepository(db), repository.NewEpicRepository(db)
	epic := &models.Epic{BaseEntity: models.BaseEntity{Key: "E77", Title: "Epic"}, Status: models.EpicStatusActive, Priority: models.PriorityMedium}
	require.NoError(t, epics.Create(ctx, epic))
	feature := &models.Feature{BaseEntity: models.BaseEntity{Key: "E77-F01", Title: "Feature"}, EpicID: epic.ID, Status: models.FeatureStatusActive}
	require.NoError(t, features.Create(ctx, feature))
	wrapped := &b100CompetingFeatureUpdate{EntityRepository: NewFeatureRepositoryAdapter(features), db: raw}
	svc := NewEntityService(newTestFeatureWorkflowServiceWithCascade(t)).ForLevel("feature")
	svc.SetHistoryRepo(repository.NewEntityHistoryRepository(db))
	svc.SetAdvanceGuard(config.AdvanceGuardConfig{Enabled: enabled}, repository.NewAdvanceGuardRepository(db))
	_, err := svc.TransitionStatus(ctx, wrapped, models.EntityTypeFeature, feature.Key, "completed", TransitionOptions{ExpectedSource: "active", GuardAdvance: true, FromStatus: "active", SessionID: "b100", Outcome: "pass"}, DefaultTransitionFeatures(), nil)
	require.ErrorIs(t, err, ErrAdvanceGuardStaleFromStatus)
	require.True(t, wrapped.called)
	current, err := features.GetByKey(ctx, feature.Key)
	require.NoError(t, err)
	require.Equal(t, models.FeatureStatus("on_hold"), current.Status)
	var count int
	require.NoError(t, raw.QueryRowContext(ctx, "SELECT COUNT(*) FROM entity_history WHERE entity_type='feature' AND entity_id=?", feature.ID).Scan(&count))
	require.Zero(t, count)
	require.NoError(t, raw.QueryRowContext(ctx, "SELECT COUNT(*) FROM advance_guard_consumptions").Scan(&count))
	require.Zero(t, count)
}

const b100NonTxActionWorkflow = `version: "1.0"
start: active
steps:
  active:
    phase: execution
    action: advance_status
    outcomes: {pass: completed}
  completed:
    phase: done
    action: archive
    terminal: true
    prompt: "Archive {key}"
`

const b100NonTxTaskWorkflow = `version: "1.0"
start: todo
steps:
  todo:
    phase: development
    action: advance_status
    outcomes: {pass: completed}
    rework_outcomes: {fail: todo}
  completed:
    progress_weight: 1.0
    phase: done
    action: archive
    terminal: true
    rework_outcomes: {fail: todo}
    prompt: "Archive {key}"
`

type b100NoopReworkAuthority struct{}

func (b100NoopReworkAuthority) CheckWithTx(context.Context, *sql.Tx, models.EntityType, string, int64) (*QuestionBlock, error) {
	return nil, nil
}

func (b100NoopReworkAuthority) VerifySessionWithTx(context.Context, *sql.Tx, models.EntityType, string, string) error {
	return nil
}

func newB100MaxOpenConns1Workflow(t *testing.T) *workflow.Service {
	t.Helper()
	root := t.TempDir()
	require.NoError(t, os.Mkdir(filepath.Join(root, "workflow"), 0o700))
	for name, body := range map[string]string{
		"epic.yaml":    b100NonTxActionWorkflow,
		"feature.yaml": b100NonTxActionWorkflow,
		"task.yaml":    b100NonTxTaskWorkflow,
	} {
		require.NoError(t, os.WriteFile(filepath.Join(root, "workflow", name), []byte(body), 0o600))
	}
	require.NoError(t, os.WriteFile(filepath.Join(root, ".sharkconfig.json"), []byte(`{"workflow_config":"workflow"}`), 0o600))
	config.ClearWorkflowCache()
	t.Cleanup(config.ClearWorkflowCache)
	return workflow.NewService(root)
}

func TestNB7_NonTxFeatureAndTaskTransitions_MaxOpenConns1(t *testing.T) {
	ctx := context.Background()
	wf := newB100MaxOpenConns1Workflow(t)
	raw := test.NewIsolatedTestDB(t)
	raw.SetMaxOpenConns(1)
	db := repository.NewDB(raw)

	epics, features, tasks := repository.NewEpicRepository(db), repository.NewFeatureRepository(db), repository.NewTaskRepository(db)
	entity := NewEntityService(wf)
	entity.SetHistoryRepo(repository.NewEntityHistoryRepository(db))
	entity.SetNoteRepo(repository.NewEntityNoteRepository(db))
	agg := NewAggregateMutationCoordinator(repository.NewProgressMutationRepository(), wf)

	epic := &models.Epic{BaseEntity: models.BaseEntity{Key: "E88", Title: "Epic"}, Status: models.EpicStatusActive, Priority: models.PriorityMedium}
	require.NoError(t, epics.Create(ctx, epic))
	feature := &models.Feature{BaseEntity: models.BaseEntity{Key: "E88-F01", Title: "Feature"}, EpicID: epic.ID, Status: models.FeatureStatusActive}
	require.NoError(t, features.Create(ctx, feature))
	task := &models.Task{BaseEntity: models.BaseEntity{Key: "T-E88-F01-001", Title: "Task"}, FeatureID: feature.ID, Status: "todo", Priority: 5}
	require.NoError(t, tasks.Create(ctx, task))

	taskSvc := NewTaskService(tasks, entity, nil)
	taskSvc.SetAggregateMutationCoordinator(agg)
	taskRes, err := taskSvc.TransitionStatus(ctx, task.Key, "completed", TransitionOptions{Agent: "dev"})
	require.NoError(t, err)
	require.True(t, taskRes.Transitioned)
	require.NotNil(t, taskRes.OrchestratorAction)
	require.Contains(t, taskRes.OrchestratorAction.Instruction, task.Key)

	taskSvc.SetReviewReworkQuestionBlocker(b100NoopReworkAuthority{})
	parent := ParentLeaseAuthority{EntityType: models.EntityTypeFeature, EntityKey: feature.Key, SessionID: "sess-nb7"}
	reworkRes, err := taskSvc.TransitionReviewRework(ctx, task.Key, "fail", "todo", "needs fix", "reviewer", parent, b100NoopReworkAuthority{})
	require.NoError(t, err)
	require.True(t, reworkRes.Transitioned)
	require.Equal(t, "todo", reworkRes.ToStatus)

	featureSvc := NewFeatureService(features, entity, NewFeatureRepositoryAdapter(features), tasks, epics)
	featureSvc.SetAggregateMutationCoordinator(agg)
	featureRes, err := featureSvc.TransitionStatus(ctx, feature.Key, "completed", TransitionOptions{Agent: "lead"})
	require.NoError(t, err)
	require.True(t, featureRes.Transitioned)
	require.NotNil(t, featureRes.OrchestratorAction)
	require.Contains(t, featureRes.OrchestratorAction.Instruction, feature.Key)
}
