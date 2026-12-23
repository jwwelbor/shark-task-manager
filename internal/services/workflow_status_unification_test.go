package services

import (
	"context"
	"testing"
	"time"

	"github.com/jwwelbor/shark-task-manager/internal/config"
	cfgworkflow "github.com/jwwelbor/shark-task-manager/internal/config/workflow"
	"github.com/jwwelbor/shark-task-manager/internal/models"
	"github.com/jwwelbor/shark-task-manager/internal/repository"
	"github.com/jwwelbor/shark-task-manager/internal/test"
	"github.com/jwwelbor/shark-task-manager/internal/workflow"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func parseCustomTestWorkflow(t *testing.T, yamlData string) *cfgworkflow.WorkflowConfig {
	t.Helper()
	wf, err := cfgworkflow.ParseWorkflowYAMLBytes([]byte(yamlData), "test:custom.yaml")
	require.NoError(t, err)
	return wf
}

const customFeatureUnificationYAML = `
version: "1.0"
start: scoping
steps:
  scoping: {phase: planning, outcomes: {pass: in_flight, blocked: paused}}
  in_flight: {phase: development, primary: true, action: cascade, outcomes: {pass: shipped, blocked: paused}}
  paused: {phase: paused, parking: true, action: pause}
  shipped: {phase: done, terminal: true, primary: true, action: archive}
  cancelled: {phase: done, terminal: true, exclude_from_progress: true}
`

const ambiguousFeatureUnificationYAML = `
version: "1.0"
start: scoping
steps:
  scoping: {phase: planning, outcomes: {pass: shipped, fail: retired}}
  shipped: {phase: done, terminal: true, action: archive}
  retired: {phase: done, terminal: true, action: archive}
`

const customTaskUnificationYAML = `
version: "1.0"
start: queued
steps:
  queued: {phase: planning, outcomes: {pass: building, blocked: stalled}}
  building: {phase: development, outcomes: {pass: peer_review, blocked: stalled}}
  peer_review: {phase: review, outcomes: {pass: shipped, fail: building, blocked: stalled}}
  stalled: {phase: blocked, parking: true, action: pause}
  shipped: {phase: done, progress_weight: 1.0, terminal: true, primary: true, action: archive, aliases: [legacy_done]}
  cancelled: {phase: done, terminal: true, exclude_from_progress: true}
`

const customBugTriageYAML = `
version: "1.0"
start: intake
steps:
  intake: {phase: planning, outcomes: {pass: assessing, blocked: stalled}}
  assessing: {phase: triage, outcomes: {pass: resolved, blocked: stalled}}
  stalled: {phase: blocked, parking: true, action: pause}
  resolved: {phase: done, terminal: true, primary: true, action: archive}
`

const customEpicUnificationYAML = `
version: "1.0"
start: intake
steps:
  intake: {phase: planning, outcomes: {pass: running}}
  running: {phase: execution, primary: true, action: cascade, outcomes: {pass: integration_review}}
  integration_review:
    phase: review
    action: spawn_agent
    agent: reviewer
    prompt: "Inspect git diff {base_commit}..HEAD for {id}"
    outcomes: {pass: done_epic}
  done_epic: {phase: done, terminal: true, primary: true, action: archive}
`

const customSprintUnificationYAML = `
version: "1.0"
start: scoping
steps:
  scoping: {phase: planning, outcomes: {pass: planning}}
  planning: {phase: execution, outcomes: {pass: done_sprint}}
  done_sprint: {phase: done, terminal: true, primary: true, action: archive}
`

type unificationTaskRepo struct {
	TaskQueryRepository
	tasks []*models.Task
}

func (r unificationTaskRepo) List(context.Context) ([]*models.Task, error) {
	return r.tasks, nil
}

type unificationResumeTaskRepo struct {
	ResumeTaskRepository
	tasks map[string]*models.Task
}

func (r unificationResumeTaskRepo) GetByKey(_ context.Context, key string) (*models.Task, error) {
	return r.tasks[key], nil
}

func TestWorkflowStatusUnification_CustomWorkflows(t *testing.T) {
	t.Run("TR01_N05_FeatureReopenAndPreservation", testUnificationFeatureReopenAndAmbiguity)
	t.Run("O1_CustomReviewPhaseAndCompletionTerminal", testUnificationCustomReviewCompletion)
	t.Run("O4_ResumeCompletionMetaUsesCompletionTerminalOrReview", testUnificationResumeCompletionMeta)
	t.Run("CustomBugTriageTarget", testUnificationCustomBugTriage)
	t.Run("CustomEpicBaseCommitAggregationStatus", testUnificationCustomEpicBaseCommit)
	t.Run("CustomTaskQueryBlockedAndShowAll", testUnificationCustomTaskQuery)
	t.Run("CustomSprintPlanningPhaseNoFallthrough", testUnificationCustomSprintPlanning)
	t.Run("CustomDisplayHappyPathAndCompletionRoute", testUnificationDisplayAndCompletionRoute)
	t.Run("StoredTerminalAliasProgressAndCompleteFeature", testUnificationTerminalAliasProgressAndComplete)
}

func testUnificationTerminalAliasProgressAndComplete(t *testing.T) {
	ctx := context.Background()
	taskWf := parseCustomTestWorkflow(t, customTaskUnificationYAML)
	featureWf := parseCustomTestWorkflow(t, customFeatureUnificationYAML)
	wfSvc := workflow.NewServiceFromMultiLevel(&config.MultiLevelWorkflow{Task: taskWf, Feature: featureWf})

	info := calculateFeatureProgressInfo("E01-F01", map[models.TaskStatus]int{"legacy_done": 1}, wfSvc)
	assert.Equal(t, 1, info.TotalTasks)
	assert.Equal(t, 1, info.CompletedTasks)
	assert.InDelta(t, 100.0, info.WeightedProgress, 0.001)
	assert.InDelta(t, 100.0, info.CompletionProgress, 0.001)

	db := repository.NewDB(test.NewIsolatedTestDB(t))
	epicRepo := repository.NewEpicRepository(db)
	featureRepo := repository.NewFeatureRepository(db)
	taskRepo := repository.NewTaskRepository(db)
	epic := &models.Epic{BaseEntity: models.BaseEntity{Key: "E30", Title: "Alias Epic"}, Status: models.EpicStatusActive, Priority: models.PriorityMedium}
	require.NoError(t, epicRepo.Create(ctx, epic))
	feat := &models.Feature{BaseEntity: models.BaseEntity{Key: "E30-F01", Title: "Alias Feature"}, EpicID: epic.ID, Status: "in_flight"}
	require.NoError(t, featureRepo.Create(ctx, feat))
	require.NoError(t, taskRepo.Create(ctx, &models.Task{BaseEntity: models.BaseEntity{Key: "T-E30-F01-001", Title: "Old"}, FeatureID: feat.ID, Status: "legacy_done", Priority: 5}))
	require.NoError(t, taskRepo.Create(ctx, &models.Task{BaseEntity: models.BaseEntity{Key: "T-E30-F01-002", Title: "New"}, FeatureID: feat.ID, Status: "building", Priority: 5}))

	featSvc := NewFeatureService(featureRepo, NewEntityService(wfSvc), NewFeatureRepositoryAdapter(featureRepo), taskRepo, epicRepo)
	featSvc.SetAggregateMutationCoordinator(NewAggregateMutationCoordinator(repository.NewProgressMutationRepository(), wfSvc))
	res, err := featSvc.CompleteFeature(ctx, "E30-F01", true)
	require.NoError(t, err)
	assert.Equal(t, []string{"T-E30-F01-002"}, res.AffectedTasks)

	t1, err := taskRepo.GetByKey(ctx, "T-E30-F01-001")
	require.NoError(t, err)
	assert.Equal(t, models.TaskStatus("legacy_done"), t1.Status)
	t2, err := taskRepo.GetByKey(ctx, "T-E30-F01-002")
	require.NoError(t, err)
	assert.Equal(t, models.TaskStatus("shipped"), t2.Status)
	assert.True(t, t2.CompletedAt.Valid)
	updatedFeat, err := featureRepo.GetByKey(ctx, "E30-F01")
	require.NoError(t, err)
	assert.Equal(t, models.FeatureStatus("in_flight"), updatedFeat.Status)
}

func testUnificationFeatureReopenAndAmbiguity(t *testing.T) {
	featureWf := parseCustomTestWorkflow(t, customFeatureUnificationYAML)
	svc := workflow.NewServiceFromMultiLevel(&config.MultiLevelWorkflow{Feature: featureWf})
	partial := &FeatureProgressInfo{TotalTasks: 2, WeightedProgress: 50.0}

	reopened, err := deriveFeatureProgressStatus(&models.Feature{Status: "shipped"}, partial, svc)
	require.NoError(t, err)
	assert.Equal(t, models.FeatureStatus("in_flight"), reopened)

	preserved, err := deriveFeatureProgressStatus(&models.Feature{Status: "cancelled"}, partial, svc)
	require.NoError(t, err)
	assert.Equal(t, models.FeatureStatus("cancelled"), preserved)

	ambiguousWf := parseCustomTestWorkflow(t, ambiguousFeatureUnificationYAML)
	ambSvc := workflow.NewServiceFromMultiLevel(&config.MultiLevelWorkflow{Feature: ambiguousWf})
	_, err = deriveFeatureProgressStatus(&models.Feature{Status: "shipped"}, partial, ambSvc)
	var ambErr *config.AmbiguousSelectionError
	require.ErrorAs(t, err, &ambErr)
}

func testUnificationCustomReviewCompletion(t *testing.T) {
	taskWf := parseCustomTestWorkflow(t, customTaskUnificationYAML)
	svc := workflow.NewServiceFromMultiLevel(&config.MultiLevelWorkflow{Task: taskWf})
	targets, err := resolveTaskCompletionTargets(svc)
	require.NoError(t, err)
	assert.Equal(t, models.TaskStatus("shipped"), targets.taskStatus)
	assert.Equal(t, []string{"peer_review"}, targets.reviewStatuses)

	tasks := []*models.Task{
		{BaseEntity: models.BaseEntity{Key: "T-1"}, Status: "peer_review"},
		{BaseEntity: models.BaseEntity{Key: "T-2"}, Status: "shipped"},
	}
	res := featureCompletionResult("E01-F01", tasks, map[models.TaskStatus]int{"peer_review": 1, "shipped": 1}, false, targets)
	assert.False(t, res.RequiresForce)
	assert.Equal(t, []string{"T-1"}, res.AffectedTasks)

	tasksWithWork := append(tasks, &models.Task{BaseEntity: models.BaseEntity{Key: "T-3"}, Status: "building"})
	resIncomplete := featureCompletionResult("E01-F01", tasksWithWork, map[models.TaskStatus]int{"peer_review": 1, "shipped": 1, "building": 1}, false, targets)
	assert.True(t, resIncomplete.RequiresForce)
	assert.Equal(t, 2, resIncomplete.CompletedCount)
	assert.Equal(t, []string{"T-3"}, resIncomplete.AffectedTasks)
}

func testUnificationResumeCompletionMeta(t *testing.T) {
	taskWf := parseCustomTestWorkflow(t, customTaskUnificationYAML)
	wfSvc := workflow.NewServiceFromMultiLevel(&config.MultiLevelWorkflow{Task: taskWf})
	notes := "done notes"
	taskRepo := unificationResumeTaskRepo{tasks: map[string]*models.Task{
		"T-CANCELLED": {BaseEntity: models.BaseEntity{ID: 1, Key: "T-CANCELLED"}, Status: "cancelled", CompletionNotes: &notes},
		"T-SHIPPED":   {BaseEntity: models.BaseEntity{ID: 2, Key: "T-SHIPPED"}, Status: "shipped", CompletionNotes: &notes},
		"T-REVIEW":    {BaseEntity: models.BaseEntity{ID: 3, Key: "T-REVIEW"}, Status: "peer_review", CompletionNotes: &notes},
	}}
	svc, err := NewResumeService(nil, nil, taskRepo, &mockResumeNoteRepo{}, NewEntityRegistry())
	require.NoError(t, err)
	svc.SetWorkflowService(wfSvc)

	cancelledCtx, err := svc.GetTaskResume(context.Background(), "T-CANCELLED")
	require.NoError(t, err)
	assert.Nil(t, cancelledCtx.CompletionMeta)

	shippedCtx, err := svc.GetTaskResume(context.Background(), "T-SHIPPED")
	require.NoError(t, err)
	require.NotNil(t, shippedCtx.CompletionMeta)
	assert.Equal(t, &notes, shippedCtx.CompletionMeta.CompletionNotes)

	reviewCtx, err := svc.GetTaskResume(context.Background(), "T-REVIEW")
	require.NoError(t, err)
	require.NotNil(t, reviewCtx.CompletionMeta)
	assert.Equal(t, &notes, reviewCtx.CompletionMeta.CompletionNotes)
}

func testUnificationCustomBugTriage(t *testing.T) {
	bugWf := parseCustomTestWorkflow(t, customBugTriageYAML)
	root := workflow.NewServiceFromMultiLevel(&config.MultiLevelWorkflow{Bug: bugWf})
	bug := &models.Bug{BaseEntity: models.BaseEntity{ID: 9, Key: "B009"}, Status: "intake", Severity: models.BugSeverityLow}
	repo := &mockBugRepo{
		getByKeyFn: func(context.Context, string) (*models.Bug, error) { return bug, nil },
		updateFn:   func(context.Context, *models.Bug) error { return nil },
	}
	svc := NewBugService(repo, NewEntityService(root), &mockBugEntityRepo{bugRepo: repo}, nil, nil, nil, "", nil)

	updated, err := svc.TriageBug(context.Background(), "B009", TriageBugInput{Severity: "high"})
	require.NoError(t, err)
	assert.Equal(t, models.BugStatus("assessing"), updated.Status)
	assert.Equal(t, models.BugSeverityHigh, updated.Severity)
}

func testUnificationCustomEpicBaseCommit(t *testing.T) {
	epicWf := parseCustomTestWorkflow(t, customEpicUnificationYAML)
	root := workflow.NewServiceFromMultiLevel(&config.MultiLevelWorkflow{Epic: epicWf})
	status := models.EpicStatus("intake")
	var stored *string
	repo := &mockEpicRepo{
		getByKeyFn: func(context.Context, string) (*models.Epic, error) {
			return &models.Epic{BaseEntity: models.BaseEntity{ID: 1, Key: "E20"}, Status: status}, nil
		},
		updateFn: func(_ context.Context, epic *models.Epic) error { status = epic.Status; return nil },
	}
	entityRepo := epicRepoAsEntityRepo(repo).(*mockEntityRepo)
	entityRepo.getContextFn = func(context.Context, int64) (*string, error) { return stored, nil }
	entityRepo.setContextFn = func(_ context.Context, _ int64, data *string) error { stored = data; return nil }
	git := &fakeGit{mergeBase: "feed1234", revList: "cafe5678"}

	history := fakeEpicHistory{rows: []*models.EntityHistory{
		{ToStatus: "active", ChangedAt: time.Date(2026, 12, 10, 0, 0, 0, 0, time.UTC)},
		{ToStatus: "running", ChangedAt: time.Date(2026, 12, 15, 10, 0, 0, 0, time.UTC)},
	}}
	svc := NewEpicService(repo, NewEntityService(root), entityRepo, nil, nil)
	svc.SetBaseCommitSupport(history, "/project")
	svc.baseCommit.git = git.run

	_, err := svc.TransitionStatus(context.Background(), "E20", "running", TransitionOptions{})
	require.NoError(t, err)
	assert.Equal(t, "feed1234", models.BaseCommitFromContextJSON(stored))

	placeholders := map[string]string{"base_commit": ""}
	svc.ApplyBaseCommitPlaceholder(context.Background(), &models.Epic{BaseEntity: models.BaseEntity{ID: 1}}, placeholders)
	assert.Equal(t, "cafe5678", placeholders["base_commit"])
	require.NotEmpty(t, git.calls)
	assert.Contains(t, git.calls[len(git.calls)-1], "--before=2026-12-15T10:00:00Z")

	gitDir, headSHA := initTestGitRepo(t)
	displayHistory := fakeEpicHistory{rows: []*models.EntityHistory{
		{ToStatus: "running", ChangedAt: time.Now().Add(time.Minute)},
	}}
	displaySvc := NewDisplayService(DisplayServiceDeps{HistoryRepo: displayHistory, ProjectRoot: gitDir}, root)
	action := displaySvc.ResolveEpicAction(context.Background(), &models.Epic{
		BaseEntity: models.BaseEntity{ID: 1, Key: "E20", Title: "Custom Epic"},
		Status:     "integration_review",
	})
	require.NotNil(t, action)
	assert.Contains(t, action.Instruction, headSHA)
}

func testUnificationCustomTaskQuery(t *testing.T) {
	taskWf := parseCustomTestWorkflow(t, customTaskUnificationYAML)
	wfSvc := workflow.NewServiceFromMultiLevel(&config.MultiLevelWorkflow{Task: taskWf})
	repo := unificationTaskRepo{tasks: []*models.Task{
		{BaseEntity: models.BaseEntity{Key: "T-1"}, Status: "stalled"},
		{BaseEntity: models.BaseEntity{Key: "T-2"}, Status: "blocked"},
		{BaseEntity: models.BaseEntity{Key: "T-3"}, Status: "shipped"},
		{BaseEntity: models.BaseEntity{Key: "T-4"}, Status: "cancelled"},
	}}
	qs := NewTaskQueryService(repo)
	qs.SetWorkflowService(wfSvc)

	blocked, err := qs.ListTasks(context.Background(), TaskFilters{Blocked: true, ShowAll: true})
	require.NoError(t, err)
	require.Len(t, blocked, 1)
	assert.Equal(t, "T-1", blocked[0].Key)

	active, err := qs.ListTasks(context.Background(), TaskFilters{ShowAll: false})
	require.NoError(t, err)
	keys := make([]string, len(active))
	for i, task := range active {
		keys[i] = task.Key
	}
	assert.NotContains(t, keys, "T-3")
	assert.Contains(t, keys, "T-4")

	explicitShipped, err := qs.ListTasks(context.Background(), TaskFilters{Status: "shipped", ShowAll: false})
	require.NoError(t, err)
	require.Len(t, explicitShipped, 1)
	assert.Equal(t, "T-3", explicitShipped[0].Key)

	legacyWf := workflow.NewServiceFromMultiLevel(&config.MultiLevelWorkflow{
		Task: &config.WorkflowConfig{
			Version:        "1.0",
			StatusMetadata: map[string]config.StatusMetadata{"blocked": {Phase: "any"}, "todo": {Phase: "planning"}},
		},
	})
	legacyQS := NewTaskQueryService(unificationTaskRepo{tasks: []*models.Task{
		{BaseEntity: models.BaseEntity{Key: "T-BLK"}, Status: "blocked"},
		{BaseEntity: models.BaseEntity{Key: "T-TODO"}, Status: "todo"},
	}})
	legacyQS.SetWorkflowService(legacyWf)
	legacyBlocked, err := legacyQS.ListTasks(context.Background(), TaskFilters{Blocked: true, ShowAll: true})
	require.NoError(t, err)
	require.Len(t, legacyBlocked, 1)
	assert.Equal(t, "T-BLK", legacyBlocked[0].Key)
}

func testUnificationCustomSprintPlanning(t *testing.T) {
	sprintWf := parseCustomTestWorkflow(t, customSprintUnificationYAML)
	wfSvc := workflow.NewServiceFromMultiLevel(&config.MultiLevelWorkflow{Sprint: sprintWf})
	svc := NewSprintAnalyticsService(nil, nil)
	svc.SetWorkflow(wfSvc)

	assert.True(t, svc.isPlanningSprintStatus("scoping"))
	assert.False(t, svc.isPlanningSprintStatus("planning"))
}

func testUnificationDisplayAndCompletionRoute(t *testing.T) {
	featureWf := parseCustomTestWorkflow(t, customFeatureUnificationYAML)
	wfSvc := workflow.NewServiceFromMultiLevel(&config.MultiLevelWorkflow{Feature: featureWf})
	displaySvc := NewDisplayService(DisplayServiceDeps{}, wfSvc)
	pos := displaySvc.BuildWorkflowPosition("scoping", wfSvc.ForLevel(workflow.LevelFeature).GetWorkflow())
	require.NotNil(t, pos)
	assert.Contains(t, pos.Statuses, "in_flight")
	assert.NotContains(t, pos.Statuses, "paused")

	err := requireCompletionRoute(wfSvc.ForLevel(workflow.LevelFeature), models.EntityTypeFeature, "E01-F01", "scoping", false)
	require.Error(t, err)
	require.NoError(t, requireCompletionRoute(wfSvc.ForLevel(workflow.LevelFeature), models.EntityTypeFeature, "E01-F01", "in_flight", false))
	require.NoError(t, requireCompletionRoute(wfSvc.ForLevel(workflow.LevelFeature), models.EntityTypeFeature, "E01-F01", "shipped", false))
}
