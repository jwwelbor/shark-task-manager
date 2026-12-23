package services

import (
	"context"
	"fmt"
	"path/filepath"
	"testing"

	"github.com/jwwelbor/shark-task-manager/internal/db"
	"github.com/jwwelbor/shark-task-manager/internal/models"
	"github.com/jwwelbor/shark-task-manager/internal/repository"
	"github.com/jwwelbor/shark-task-manager/internal/taskcreation"
	"github.com/jwwelbor/shark-task-manager/internal/templates"
	"github.com/jwwelbor/shark-task-manager/internal/workflow"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestTaskService_CreateTask_PropagatesSize(t *testing.T) {
	// TC-SVC-A: CreateTask propagates Size to repository.
	var capturedTask *models.Task
	mockRepo := &MockTaskRepository{
		ListByKeyPrefixFunc: func(ctx context.Context, prefix string) ([]*models.Task, error) {
			return []*models.Task{}, nil
		},
		CreateFunc: func(ctx context.Context, task *models.Task) error {
			capturedTask = task
			task.ID = 1
			return nil
		},
	}

	svc := NewTaskService(mockRepo, NewEntityService(newMockWorkflowService()), nil)

	size := 5
	task, _, err := svc.CreateTask(context.Background(), CreateTaskInput{
		EpicKey:    "E07",
		FeatureKey: "F01",
		Title:      "Sized task",
		AgentType:  "developer",
		Size:       &size,
	})

	assert.NoError(t, err)
	assert.NotNil(t, task)
	require.NotNil(t, capturedTask, "repo Create must be called")
	require.NotNil(t, capturedTask.Size, "captured task.Size must not be nil")
	assert.Equal(t, 5, *capturedTask.Size)
}

func TestTaskService_CreateTask_NilSizePropagated(t *testing.T) {
	// TC-SVC-E: CreateTask passes Size=nil when not provided.
	var capturedTask *models.Task
	mockRepo := &MockTaskRepository{
		ListByKeyPrefixFunc: func(ctx context.Context, prefix string) ([]*models.Task, error) {
			return []*models.Task{}, nil
		},
		CreateFunc: func(ctx context.Context, task *models.Task) error {
			capturedTask = task
			task.ID = 1
			return nil
		},
	}

	svc := NewTaskService(mockRepo, NewEntityService(newMockWorkflowService()), nil)

	task, _, err := svc.CreateTask(context.Background(), CreateTaskInput{
		EpicKey:    "E07",
		FeatureKey: "F01",
		Title:      "No size task",
		AgentType:  "developer",
	})

	assert.NoError(t, err)
	assert.NotNil(t, task)
	require.NotNil(t, capturedTask, "repo Create must be called")
	assert.Nil(t, capturedTask.Size)
}

// TestTaskService_CreateTask_CreatorSvcPath_PropagatesSize verifies that when
// creatorSvc is non-nil (the production path), input.Size is propagated through
// taskcreation.Creator into the persisted models.Task.
// Uses a real SQLite DB + real Creator.
func setupCreatorSvcForTaskTest(t *testing.T, epicKey, featureKey string) (*TaskService, *repository.TaskRepository) {
	t.Helper()
	tempDir := t.TempDir()
	sqlDB, err := db.InitDB(filepath.Join(tempDir, "test.db"))
	require.NoError(t, err)
	t.Cleanup(func() { _ = sqlDB.Close() })

	repoDB := repository.NewDB(sqlDB)
	ctx := context.Background()
	res, err := sqlDB.ExecContext(ctx, `INSERT INTO epics (key, title, status, priority) VALUES (?, 'Test Epic', 'active', 'medium')`, epicKey)
	require.NoError(t, err)
	epicID, _ := res.LastInsertId()
	_, err = sqlDB.ExecContext(ctx, `INSERT INTO features (key, title, status, epic_id, file_path) VALUES (?, 'Test Feature', 'active', ?, ?)`,
		epicKey+"-"+featureKey, epicID, fmt.Sprintf("docs/plan/%s/%s-%s/feature.md", epicKey, epicKey, featureKey))
	require.NoError(t, err)

	taskRepo := repository.NewTaskRepository(repoDB)
	featureRepo := repository.NewFeatureRepository(repoDB)
	epicRepo := repository.NewEpicRepository(repoDB)
	historyRepo := repository.NewEntityHistoryRepository(repoDB)
	wfSvc := workflow.NewService(tempDir)
	creator := taskcreation.NewCreator(repoDB, taskcreation.NewKeyGenerator(taskRepo, featureRepo),
		taskcreation.NewValidator(epicRepo, featureRepo, taskRepo), templates.NewRenderer(templates.NewLoader("")),
		taskRepo, historyRepo, epicRepo, featureRepo, tempDir, wfSvc)

	svc := NewTaskService(taskRepo, NewEntityService(wfSvc), creator)
	svc.SetEntityHistoryRepo(&mockEntityHistoryRecorder{})
	return svc, taskRepo
}

func TestTaskService_CreateTask_CreatorSvcPath_PropagatesSize(t *testing.T) {
	ctx := context.Background()
	svc, taskRepo := setupCreatorSvcForTaskTest(t, "E97", "F01")

	size := 5
	task, _, err := svc.CreateTask(ctx, CreateTaskInput{
		EpicKey: "E97", FeatureKey: "F01", Title: "Sized task via creator path", AgentType: "developer", Size: &size,
	})
	require.NoError(t, err)
	require.NotNil(t, task)
	assert.Equal(t, "T-E97-F01-001", task.Key)
	require.NotNil(t, task.Size)
	assert.Equal(t, 5, *task.Size)

	persisted, err := taskRepo.GetByKey(ctx, "T-E97-F01-001")
	require.NoError(t, err)
	require.NotNil(t, persisted.Size)
	assert.Equal(t, 5, *persisted.Size)
}

func TestTaskService_CreateTask_CreatorSvcPath_CustomKey(t *testing.T) {
	ctx := context.Background()
	svc, taskRepo := setupCreatorSvcForTaskTest(t, "E98", "F01")

	task, _, err := svc.CreateTask(ctx, CreateTaskInput{
		EpicKey: "E98", FeatureKey: "F01", Title: "Custom key task", AgentType: "developer", CustomKey: "T-E98-F01-099",
	})
	require.NoError(t, err)
	require.NotNil(t, task)
	assert.Equal(t, "T-E98-F01-099", task.Key)

	persisted, err := taskRepo.GetByKey(ctx, "T-E98-F01-099")
	require.NoError(t, err)
	assert.Equal(t, "T-E98-F01-099", persisted.Key)
}

func TestTaskService_CreateTask_CreatorSvcPath_DuplicateCustomKey(t *testing.T) {
	ctx := context.Background()
	svc, _ := setupCreatorSvcForTaskTest(t, "E99", "F01")

	first, _, err := svc.CreateTask(ctx, CreateTaskInput{
		EpicKey: "E99", FeatureKey: "F01", Title: "First task", AgentType: "developer",
	})
	require.NoError(t, err)
	require.Equal(t, "T-E99-F01-001", first.Key)

	_, _, err = svc.CreateTask(ctx, CreateTaskInput{
		EpicKey: "E99", FeatureKey: "F01", Title: "Duplicate key task", AgentType: "developer", CustomKey: "T-E99-F01-001",
	})
	require.Error(t, err)
	assert.Contains(t, err.Error(), "already exists")
	assert.Contains(t, err.Error(), "T-E99-F01-002", "expected next-available key suggested in duplicate-key error")
}

// TestTaskService_CreateTask_CustomKey_RejectsForeignParentPrefix covers B063
// BLOCKER-2: a custom task key naming a different epic/feature must be
// rejected, not persisted against the resolved parent feature. Accepting it
// produces a row whose key contradicts its feature_id, which corrupts every
// key-based lookup and hierarchy rollup that assumes the two agree.
func TestTaskService_CreateTask_CustomKey_RejectsForeignParentPrefix(t *testing.T) {
	tempDir := t.TempDir()
	dbPath := filepath.Join(tempDir, "test.db")
	sqlDB, err := db.InitDB(dbPath)
	require.NoError(t, err)
	defer sqlDB.Close()

	repoDB := repository.NewDB(sqlDB)
	ctx := context.Background()

	res, err := sqlDB.ExecContext(ctx, `INSERT INTO epics (key, title, status, priority) VALUES ('E98', 'Foreign Key Epic', 'active', 'medium')`)
	require.NoError(t, err)
	epicID, _ := res.LastInsertId()

	_, err = sqlDB.ExecContext(ctx, `INSERT INTO features (key, title, status, epic_id, file_path) VALUES ('E98-F01', 'Foreign Key Feature', 'active', ?, 'docs/plan/E98/E98-F01/feature.md')`, epicID)
	require.NoError(t, err)

	taskRepo := repository.NewTaskRepository(repoDB)
	featureRepo := repository.NewFeatureRepository(repoDB)
	epicRepo := repository.NewEpicRepository(repoDB)
	historyRepo := repository.NewEntityHistoryRepository(repoDB)

	keygen := taskcreation.NewKeyGenerator(taskRepo, featureRepo)
	validator := taskcreation.NewValidator(epicRepo, featureRepo, taskRepo)
	loader := templates.NewLoader("")
	renderer := templates.NewRenderer(loader)
	wfSvc := workflow.NewService(tempDir)

	creator := taskcreation.NewCreator(repoDB, keygen, validator, renderer, taskRepo, historyRepo, epicRepo, featureRepo, tempDir, wfSvc)

	entitySvc := NewEntityService(wfSvc)
	svc := NewTaskService(taskRepo, entitySvc, creator)
	svc.SetEntityHistoryRepo(&mockEntityHistoryRecorder{})

	_, _, err = svc.CreateTask(ctx, CreateTaskInput{
		EpicKey: "E98", FeatureKey: "F01", Title: "foreign", AgentType: "developer",
		CustomKey: "T-E42-F07-001",
	})
	require.Error(t, err, "custom key naming E42-F07 must not be accepted under E98-F01")
	assert.Contains(t, err.Error(), "E98-F01")

	// Confirm nothing was persisted under the foreign key.
	_, getErr := taskRepo.GetByKey(ctx, "T-E42-F07-001")
	assert.Error(t, getErr, "foreign-parent task key must not have been persisted")
}

// TestTaskService_CreateTask_CustomKey_AcceptsShortFormAndLowercase covers
// B063 NB-1 and NB-2: the documented short-form key (E##-F##-###, no T-
// prefix) and lowercase input must both be accepted and normalized, matching
// the case-insensitive / short-format key contract documented for epics and
// features.
func TestTaskService_CreateTask_CustomKey_AcceptsShortFormAndLowercase(t *testing.T) {
	tempDir := t.TempDir()
	dbPath := filepath.Join(tempDir, "test.db")
	sqlDB, err := db.InitDB(dbPath)
	require.NoError(t, err)
	defer sqlDB.Close()

	repoDB := repository.NewDB(sqlDB)
	ctx := context.Background()

	res, err := sqlDB.ExecContext(ctx, `INSERT INTO epics (key, title, status, priority) VALUES ('E97', 'Short Form Epic', 'active', 'medium')`)
	require.NoError(t, err)
	epicID, _ := res.LastInsertId()

	_, err = sqlDB.ExecContext(ctx, `INSERT INTO features (key, title, status, epic_id, file_path) VALUES ('E97-F01', 'Short Form Feature', 'active', ?, 'docs/plan/E97/E97-F01/feature.md')`, epicID)
	require.NoError(t, err)

	taskRepo := repository.NewTaskRepository(repoDB)
	featureRepo := repository.NewFeatureRepository(repoDB)
	epicRepo := repository.NewEpicRepository(repoDB)
	historyRepo := repository.NewEntityHistoryRepository(repoDB)

	keygen := taskcreation.NewKeyGenerator(taskRepo, featureRepo)
	validator := taskcreation.NewValidator(epicRepo, featureRepo, taskRepo)
	loader := templates.NewLoader("")
	renderer := templates.NewRenderer(loader)
	wfSvc := workflow.NewService(tempDir)

	creator := taskcreation.NewCreator(repoDB, keygen, validator, renderer, taskRepo, historyRepo, epicRepo, featureRepo, tempDir, wfSvc)

	entitySvc := NewEntityService(wfSvc)
	svc := NewTaskService(taskRepo, entitySvc, creator)
	svc.SetEntityHistoryRepo(&mockEntityHistoryRecorder{})

	// Short form, lowercase: e97-f01-050 (B063.md's own repro step 2, lowercased).
	task, _, err := svc.CreateTask(ctx, CreateTaskInput{
		EpicKey: "E97", FeatureKey: "F01", Title: "short form", AgentType: "developer",
		CustomKey: "e97-f01-050",
	})
	require.NoError(t, err, "documented short-form lowercase key must be accepted")
	require.NotNil(t, task)
	assert.Equal(t, "T-E97-F01-050", task.Key, "short-form key must be normalized to canonical T- form, uppercased")
}
