package gatepersist

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/jwwelbor/shark-task-manager/internal/config"
	"github.com/jwwelbor/shark-task-manager/internal/gateresult"
	"github.com/jwwelbor/shark-task-manager/internal/gaterun"
	"github.com/jwwelbor/shark-task-manager/internal/models"
	"github.com/jwwelbor/shark-task-manager/internal/repository"
	claimrepo "github.com/jwwelbor/shark-task-manager/internal/repository/claim"
	"github.com/jwwelbor/shark-task-manager/internal/repository/search"
	"github.com/jwwelbor/shark-task-manager/internal/services"
	testutil "github.com/jwwelbor/shark-task-manager/internal/test"
	"github.com/jwwelbor/shark-task-manager/internal/workflow"
	"github.com/stretchr/testify/require"
)

const sqliteTxFeatureWorkflow = `version: "1.0"
start: in_review
steps:
  in_review:
    phase: review
    action: advance_status
    outcomes: {fail: ready_for_qa, pass: completed}
  ready_for_qa:
    phase: qa
    action: advance_status
    outcomes: {pass: completed}
  completed:
    phase: done
    action: archive
    terminal: true
`

const sqliteTxTaskWorkflow = `version: "1.0"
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
`

type sqliteTxRig struct {
	root        string
	coord       *Coordinator
	claimSvc    *services.ClaimService
	noteSvc     *services.NoteService
	featureRepo *repository.FeatureRepository
	taskRepo    *repository.TaskRepository
	searchRepo  *search.SearchRepository
	featureKey  string
	childKey    string
	sessionID   string
}

func newSQLiteTxRig(t *testing.T) *sqliteTxRig {
	t.Helper()
	root := t.TempDir()
	require.NoError(t, os.Mkdir(filepath.Join(root, "workflow"), 0o700))
	for name, body := range map[string]string{
		"epic.yaml": typedParentWorkflow, "feature.yaml": sqliteTxFeatureWorkflow, "task.yaml": sqliteTxTaskWorkflow,
	} {
		require.NoError(t, os.WriteFile(filepath.Join(root, "workflow", name), []byte(body), 0o600))
	}
	require.NoError(t, os.WriteFile(filepath.Join(root, ".sharkconfig.json"), []byte(`{"workflow_config": "workflow"}`), 0o600))
	config.ClearWorkflowCache()
	t.Cleanup(config.ClearWorkflowCache)
	wf := workflow.NewService(root)

	rawDB := testutil.NewIsolatedTestDB(t)
	rawDB.SetMaxOpenConns(1)
	db := repository.NewDB(rawDB)
	return buildSQLiteTxServices(t, root, db, wf)
}

func buildSQLiteTxServices(t *testing.T, root string, db *repository.DB, wf *workflow.Service) *sqliteTxRig {
	t.Helper()
	ctx := context.Background()
	epicRepo, featureRepo, taskRepo := repository.NewEpicRepository(db), repository.NewFeatureRepository(db), repository.NewTaskRepository(db)
	noteRepo, historyRepo := repository.NewEntityNoteRepository(db), repository.NewEntityHistoryRepository(db)
	relRepo, claimRepo, questionRepo := repository.NewEntityRelationshipRepository(db), claimrepo.NewRepository(db), repository.NewQuestionRepository(db)
	searchRepo, aggMut := repository.NewSearchRepository(db), services.NewAggregateMutationCoordinator(repository.NewProgressMutationRepository(), wf)

	registry := services.NewEntityRegistry()
	registry.Register(models.EntityTypeEpic, services.NewEpicRepositoryAdapter(epicRepo))
	registry.Register(models.EntityTypeFeature, services.NewFeatureRepositoryAdapter(featureRepo))
	registry.Register(models.EntityTypeTask, services.NewTaskRepositoryAdapter(taskRepo))

	entitySvc := services.NewEntityService(wf)
	entitySvc.SetHistoryRepo(historyRepo)
	entitySvc.SetNoteRepo(noteRepo)

	noteSvc, err := services.NewNoteService(noteRepo, registry)
	require.NoError(t, err)
	noteSvc.SetSearchIndexer(searchRepo)

	ttl := 5 * time.Minute
	claimSvc := services.NewClaimService(claimRepo, &ttl)
	qBlocker, err := services.NewQuestionBlocker(relRepo, registry, func() *services.QuestionService { q, _ := services.NewQuestionService(questionRepo); return q }())
	require.NoError(t, err)
	qBlocker.SetTransactionReaders(relRepo, questionRepo)

	taskSvc, featureSvc, epicSvc := wireTypedTxServices(entitySvc, aggMut, searchRepo, taskRepo, featureRepo, epicRepo)
	epic, feature, child := seedSQLiteTxEntities(t, ctx, epicRepo, featureRepo, taskRepo)
	claim, err := claimSvc.Claim(ctx, services.ClaimInput{
		EntityType: string(models.EntityTypeFeature), EntityKey: feature.Key, ClaimedBy: "reviewer", SessionID: "sess-sqlite-tx",
	})
	require.NoError(t, err)

	coord := wireSQLiteTxCoordinator(db, wf, registry, entitySvc, noteSvc, historyRepo, claimSvc, qBlocker, taskSvc, featureSvc, epicSvc)
	_ = epic
	return &sqliteTxRig{
		root: root, coord: coord, claimSvc: claimSvc, noteSvc: noteSvc,
		featureRepo: featureRepo, taskRepo: taskRepo, searchRepo: searchRepo,
		featureKey: feature.Key, childKey: child.Key, sessionID: claim.SessionID,
	}
}

func wireTypedTxServices(
	entitySvc *services.EntityService, aggMut *services.AggregateMutationCoordinator, searchRepo *search.SearchRepository,
	taskRepo *repository.TaskRepository, featureRepo *repository.FeatureRepository, epicRepo *repository.EpicRepository,
) (*services.TaskService, *services.FeatureService, *services.EpicService) {
	taskSvc := services.NewTaskService(taskRepo, entitySvc, nil)
	taskSvc.SetAggregateMutationCoordinator(aggMut)
	taskSvc.SetSearchIndexer(searchRepo)
	featureSvc := services.NewFeatureService(featureRepo, entitySvc, services.NewFeatureRepositoryAdapter(featureRepo), taskRepo, epicRepo)
	featureSvc.SetAggregateMutationCoordinator(aggMut)
	featureSvc.SetSearchIndexer(searchRepo)
	epicSvc := services.NewEpicService(epicRepo, entitySvc, services.NewEpicRepositoryAdapter(epicRepo), featureRepo, taskRepo)
	epicSvc.SetSearchIndexer(searchRepo)
	return taskSvc, featureSvc, epicSvc
}

func seedSQLiteTxEntities(t *testing.T, ctx context.Context, epicRepo *repository.EpicRepository, featureRepo *repository.FeatureRepository, taskRepo *repository.TaskRepository) (*models.Epic, *models.Feature, *models.Task) {
	t.Helper()
	epic := &models.Epic{BaseEntity: models.BaseEntity{Key: "E01", Title: "Epic 1"}, Status: models.EpicStatusActive, Priority: models.PriorityMedium}
	require.NoError(t, epicRepo.Create(ctx, epic))
	feature := &models.Feature{BaseEntity: models.BaseEntity{Key: "E01-F01", Title: "Feature 1"}, EpicID: epic.ID, Status: "in_review"}
	require.NoError(t, featureRepo.Create(ctx, feature))
	child := &models.Task{BaseEntity: models.BaseEntity{Key: "T-E01-F01-001", Title: "Child task"}, FeatureID: feature.ID, Status: "completed", Priority: 5}
	require.NoError(t, taskRepo.Create(ctx, child))
	return epic, feature, child
}

func wireSQLiteTxCoordinator(
	db *repository.DB, wf *workflow.Service, registry *services.EntityRegistry, entitySvc *services.EntityService,
	noteSvc *services.NoteService, historyRepo *repository.EntityHistoryRepository, claimSvc *services.ClaimService,
	qBlocker *services.QuestionBlocker, taskSvc *services.TaskService, featureSvc *services.FeatureService, epicSvc *services.EpicService,
) *Coordinator {
	transitioner := NewEntityServiceTransitioner(entitySvc, registry, wf)
	transitioner.SetTypedTransitioners(func(et models.EntityType) StatusTransitioner {
		switch et {
		case models.EntityTypeTask:
			return taskSvc
		case models.EntityTypeFeature:
			return featureSvc
		case models.EntityTypeEpic:
			return epicSvc
		}
		return nil
	})
	transitioner.SetReviewReworkDependencies(taskSvc, featureSvc, claimSvc, qBlocker)
	validator := NewWorkflowStatusValidator(wf)
	coord := NewCoordinator(noteSvc, noteSvc, services.NewEntityHistoryService(historyRepo, registry), validator, transitioner, transitioner, claimSvc, transitioner)
	coord.DB = db.DB
	coord.ReworkRoutes, coord.QuestionBlocker, coord.RoutedRework, coord.ClaimVerifier = validator, qBlocker, transitioner, claimSvc
	return coord
}

func newSQLiteTxRequest(t *testing.T, rig *sqliteTxRig, summary string) Request {
	t.Helper()
	gateRes := &gateresult.GateResult{
		SchemaVersion:    gateresult.SchemaVersion1,
		Summary:          summary,
		NoKickbackReason: "shared error path affects task",
		Findings: []gateresult.Finding{{
			Severity: "high", ClassKey: "unchecked-err", ClassStatement: "sqlite tx finding sentinel",
			Fingerprint: "fp-sqlite-1", Disposition: gateresult.DispositionOpen,
		}},
		Kickbacks: []gateresult.Kickback{{EntityKey: rig.childKey, TargetStatus: "todo", Reason: "fix error handling"}},
	}
	envJSON, err := json.Marshal(map[string]any{"kind": "final", "recommended_outcome": "fail", "gate_result": gateRes})
	require.NoError(t, err)
	return Request{
		RunID: "run-sqlite-tx-1", EntityKey: rig.featureKey, EntityType: models.EntityTypeFeature,
		SourceStatus: "in_review", Gate: "code_review", Session: Session{ID: rig.sessionID, Agent: "reviewer"},
		EnvelopeJSON: envJSON, Result: gateRes, Role: gateresult.RoleKickbackRework, OutcomeKey: "fail",
		TargetStatus: "ready_for_qa", EvidenceRoot: rig.root, RetirementConfirmed: true,
	}
}

func TestPersist_RealSQLiteMaxOpenConns1_FullStackIdempotentAndConflict(t *testing.T) {
	ctx := context.Background()
	rig := newSQLiteTxRig(t)
	req := newSQLiteTxRequest(t, rig, "review failed; kick back task")

	res, err := rig.coord.Persist(ctx, req)
	require.NoError(t, err)
	require.True(t, res.PersistenceComplete && res.TransitionApplied && res.Transitioned && !res.LeaseReleased)

	gotFeature, err := rig.featureRepo.GetByKey(ctx, rig.featureKey)
	require.NoError(t, err)
	require.Equal(t, models.FeatureStatus("ready_for_qa"), gotFeature.Status)
	gotTask, err := rig.taskRepo.GetByKey(ctx, rig.childKey)
	require.NoError(t, err)
	require.Equal(t, models.TaskStatus("todo"), gotTask.Status)

	hits, err := rig.searchRepo.SearchAll(ctx, "sqlite tx finding sentinel", nil)
	require.NoError(t, err)
	require.NotEmpty(t, hits)

	req.RunConcluded = true
	replayRes, err := rig.coord.Persist(ctx, req)
	require.NoError(t, err)
	require.True(t, replayRes.TransitionApplied && !replayRes.Transitioned && replayRes.LeaseReleased)

	notes, err := rig.noteSvc.ListNotes(ctx, models.EntityTypeFeature, rig.featureKey, nil)
	require.NoError(t, err)
	require.Len(t, notes, 3)

	_, err = rig.claimSvc.Claim(ctx, services.ClaimInput{
		EntityType: string(models.EntityTypeFeature), EntityKey: rig.featureKey, ClaimedBy: "reviewer", SessionID: rig.sessionID,
	})
	require.NoError(t, err)

	_, err = rig.coord.Persist(ctx, newSQLiteTxRequest(t, rig, "mutated summary for same run_id"))
	require.Error(t, err)
	require.True(t, gaterun.IsConflict(err))
}
