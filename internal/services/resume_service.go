package services

import (
	"context"
	"fmt"
	"log/slog"
	"strings"
	"time"

	"github.com/jwwelbor/shark-task-manager/internal/models"
	"github.com/jwwelbor/shark-task-manager/internal/workflow"
)

// ResumeEpicRepository defines the epic repository interface needed by ResumeService.
type ResumeEpicRepository interface {
	GetByKey(ctx context.Context, key string) (*models.Epic, error)
	GetContextData(ctx context.Context, epicID int64) (*string, error)
}

// ResumeFeatureRepository defines the feature repository interface needed by ResumeService.
type ResumeFeatureRepository interface {
	GetByKey(ctx context.Context, key string) (*models.Feature, error)
	GetContextData(ctx context.Context, featureID int64) (*string, error)
	ListByEpic(ctx context.Context, epicID int64) ([]*models.Feature, error)
}

// ResumeTaskRepository defines the task repository interface needed by ResumeService.
type ResumeTaskRepository interface {
	GetByKey(ctx context.Context, key string) (*models.Task, error)
	ListByFeature(ctx context.Context, featureID int64) ([]*models.Task, error)
	ListByEpic(ctx context.Context, epicKey string) ([]*models.Task, error)
}

// ResumeEntityNoteRepository defines the entity note repository interface needed by ResumeService.
type ResumeEntityNoteRepository interface {
	GetByEntity(ctx context.Context, entityType models.EntityType, entityID int64) ([]*models.EntityNote, error)
}

// ResumeSessionStats contains aggregated work session statistics for task resume context.
type ResumeSessionStats struct {
	TotalSessions   int
	TotalDuration   time.Duration
	AverageDuration time.Duration
	ActiveSession   bool
}

// ResumeWorkSessionRepository defines the work session repository interface needed by ResumeService.
type ResumeWorkSessionRepository interface {
	GetByTaskID(ctx context.Context, taskID int64) ([]*models.WorkSession, error)
	GetSessionStatsByTaskID(ctx context.Context, taskID int64) (*ResumeSessionStats, error)
	GetActiveSessionByTaskID(ctx context.Context, taskID int64) (*models.WorkSession, error)
}

// TaskResumeContext aggregates all context needed to resume work on a task.
type TaskResumeContext struct {
	Task           *models.Task               `json:"task"`
	ContextData    *models.ContextData        `json:"context_data,omitempty"`
	Notes          []*models.EntityNote       `json:"notes,omitempty"`
	WorkSessions   []*models.WorkSession      `json:"work_sessions,omitempty"`
	SessionStats   *ResumeSessionStats        `json:"session_stats,omitempty"`
	ActiveSession  *models.WorkSession        `json:"active_session,omitempty"`
	Dependencies   []string                   `json:"dependencies,omitempty"`
	CompletionMeta *models.CompletionMetadata `json:"completion_metadata,omitempty"`
}

// EpicResumeContext aggregates all context needed to resume work on an epic
type EpicResumeContext struct {
	Epic        *models.Epic         `json:"epic"`
	ContextData *models.ContextData  `json:"context_data,omitempty"`
	Notes       []*models.EntityNote `json:"notes,omitempty"`
	Features    []*FeatureSummary    `json:"features,omitempty"`
	TaskSummary *TaskRollup          `json:"task_summary,omitempty"`
}

// FeatureSummary provides a brief overview of a feature within an epic resume
type FeatureSummary struct {
	Key       string  `json:"key"`
	Title     string  `json:"title"`
	Status    string  `json:"status"`
	TaskCount int     `json:"task_count"`
	Progress  float64 `json:"progress_pct"`
}

// TaskRollup provides aggregate task counts by status
type TaskRollup struct {
	Total    int            `json:"total"`
	ByStatus map[string]int `json:"by_status"`
}

// FeatureResumeContext aggregates all context needed to resume work on a feature
type FeatureResumeContext struct {
	Feature     *models.Feature      `json:"feature"`
	ContextData *models.ContextData  `json:"context_data,omitempty"`
	Notes       []*models.EntityNote `json:"notes,omitempty"`
	Tasks       []*TaskSummary       `json:"tasks,omitempty"`
	TaskSummary *TaskRollup          `json:"task_summary,omitempty"`
}

// TaskSummary provides a brief overview of a task within a feature resume
type TaskSummary struct {
	Key      string `json:"key"`
	Title    string `json:"title"`
	Status   string `json:"status"`
	Priority int    `json:"priority"`
}

// BugResumeContext aggregates all context needed to resume work on a bug.
type BugResumeContext struct {
	Bug         *models.Bug          `json:"bug"`
	ContextData *models.ContextData  `json:"context_data,omitempty"`
	Notes       []*models.EntityNote `json:"notes,omitempty"`
}

// ChangeResumeContext aggregates all context needed to resume work on a change-card.
type ChangeResumeContext struct {
	ChangeCard  *models.ChangeCard   `json:"change_card"`
	ContextData *models.ContextData  `json:"context_data,omitempty"`
	Notes       []*models.EntityNote `json:"notes,omitempty"`
}

// ResumeService provides context aggregation for resuming work on entities.
type ResumeService struct {
	epicRepo    ResumeEpicRepository
	featureRepo ResumeFeatureRepository
	taskRepo    ResumeTaskRepository
	noteRepo    ResumeEntityNoteRepository
	sessionRepo ResumeWorkSessionRepository
	registry    *EntityRegistry
	workflowSvc *workflow.Service
}

// NewResumeService creates a new ResumeService with injected dependencies.
func NewResumeService(epicRepo ResumeEpicRepository, featureRepo ResumeFeatureRepository, taskRepo ResumeTaskRepository, noteRepo ResumeEntityNoteRepository, registry *EntityRegistry) (*ResumeService, error) {
	if registry == nil {
		return nil, fmt.Errorf("ResumeService: EntityRegistry must not be nil")
	}
	return &ResumeService{
		epicRepo:    epicRepo,
		featureRepo: featureRepo,
		taskRepo:    taskRepo,
		noteRepo:    noteRepo,
		registry:    registry,
	}, nil
}

// SetSessionRepo sets the optional work session repository for task resume support.
func (s *ResumeService) SetSessionRepo(repo ResumeWorkSessionRepository) {
	s.sessionRepo = repo
}

// SetWorkflowService configures the workflow service used for status checks.
func (s *ResumeService) SetWorkflowService(wf *workflow.Service) {
	s.workflowSvc = wf
}

func (s *ResumeService) taskWorkflow() *workflow.Service {
	if s.workflowSvc != nil {
		return s.workflowSvc.ForLevel(workflow.LevelTask)
	}
	return workflow.NewServiceFromMultiLevel(nil).ForLevel(workflow.LevelTask)
}

// GetBugResume aggregates all context needed to resume work on a bug.
func (s *ResumeService) GetBugResume(ctx context.Context, bugKey string) (*BugResumeContext, error) {
	repo, err := s.registry.GetRepository(models.EntityTypeBug)
	if err != nil {
		return nil, fmt.Errorf("bug support not configured: %w", err)
	}
	entity, err := repo.GetByKey(ctx, bugKey)
	if err != nil {
		return nil, fmt.Errorf("bug not found: %s: %w", bugKey, err)
	}
	bug, ok := entity.(*models.Bug)
	if !ok {
		return nil, fmt.Errorf("unexpected entity type for bug: %T", entity)
	}

	resumeCtx := &BugResumeContext{
		Bug: bug,
	}

	// Get notes
	notes, err := s.noteRepo.GetByEntity(ctx, models.EntityTypeBug, bug.ID)
	if err == nil {
		resumeCtx.Notes = notes
	}

	return resumeCtx, nil
}

// GetChangeResume aggregates all context needed to resume work on a change-card.
func (s *ResumeService) GetChangeResume(ctx context.Context, changeKey string) (*ChangeResumeContext, error) {
	repo, err := s.registry.GetRepository(models.EntityTypeChange)
	if err != nil {
		return nil, fmt.Errorf("change support not configured: %w", err)
	}
	entity, err := repo.GetByKey(ctx, changeKey)
	if err != nil {
		return nil, fmt.Errorf("change not found: %s: %w", changeKey, err)
	}
	card, ok := entity.(*models.ChangeCard)
	if !ok {
		return nil, fmt.Errorf("unexpected entity type for change: %T", entity)
	}

	resumeCtx := &ChangeResumeContext{
		ChangeCard: card,
	}

	// Get notes
	notes, err := s.noteRepo.GetByEntity(ctx, models.EntityTypeChange, card.ID)
	if err == nil {
		resumeCtx.Notes = notes
	}

	return resumeCtx, nil
}

// GetEpicResume aggregates all context needed to resume work on an epic.
func (s *ResumeService) GetEpicResume(ctx context.Context, epicKey string) (*EpicResumeContext, error) {
	epic, err := s.epicRepo.GetByKey(ctx, epicKey)
	if err != nil {
		return nil, fmt.Errorf("epic not found: %s: %w", epicKey, err)
	}

	resumeCtx := &EpicResumeContext{Epic: epic}
	if contextJSON, ctxErr := s.epicRepo.GetContextData(ctx, epic.ID); ctxErr == nil {
		resumeCtx.ContextData = parseOptionalResumeContext(contextJSON)
	}
	if notes, noteErr := s.noteRepo.GetByEntity(ctx, models.EntityTypeEpic, epic.ID); noteErr == nil {
		resumeCtx.Notes = notes
	}
	resumeCtx.Features = s.buildEpicFeatureSummaries(ctx, epic.ID)
	if allTasks, taskErr := s.taskRepo.ListByEpic(ctx, epicKey); taskErr == nil {
		resumeCtx.TaskSummary = buildTaskRollup(allTasks)
	}
	return resumeCtx, nil
}

func parseOptionalResumeContext(contextJSON *string) *models.ContextData {
	if contextJSON == nil || *contextJSON == "" || *contextJSON == "{}" {
		return nil
	}
	contextData, err := models.FromJSON(*contextJSON)
	if err != nil {
		return nil
	}
	return contextData
}

func (s *ResumeService) buildEpicFeatureSummaries(ctx context.Context, epicID int64) []*FeatureSummary {
	features, err := s.featureRepo.ListByEpic(ctx, epicID)
	if err != nil {
		return nil
	}
	summaries := make([]*FeatureSummary, 0, len(features))
	for _, f := range features {
		taskCount := 0
		if tasks, taskErr := s.taskRepo.ListByFeature(ctx, f.ID); taskErr == nil {
			taskCount = len(tasks)
		}
		summaries = append(summaries, &FeatureSummary{
			Key:       f.Key,
			Title:     f.Title,
			Status:    string(f.Status),
			TaskCount: taskCount,
			Progress:  f.ProgressPct,
		})
	}
	return summaries
}

func buildTaskRollup(tasks []*models.Task) *TaskRollup {
	rollup := &TaskRollup{
		Total:    len(tasks),
		ByStatus: make(map[string]int),
	}
	for _, t := range tasks {
		rollup.ByStatus[string(t.Status)]++
	}
	return rollup
}

// GetFeatureResume aggregates all context needed to resume work on a feature.
func (s *ResumeService) GetFeatureResume(ctx context.Context, featureKey string) (*FeatureResumeContext, error) {
	feature, err := s.featureRepo.GetByKey(ctx, featureKey)
	if err != nil {
		return nil, fmt.Errorf("feature not found: %s: %w", featureKey, err)
	}

	resumeCtx := &FeatureResumeContext{
		Feature: feature,
	}

	// Get context data
	contextJSON, err := s.featureRepo.GetContextData(ctx, feature.ID)
	if err == nil && contextJSON != nil && *contextJSON != "" && *contextJSON != "{}" {
		contextData, parseErr := models.FromJSON(*contextJSON)
		if parseErr == nil {
			resumeCtx.ContextData = contextData
		}
	}

	// Get notes
	notes, err := s.noteRepo.GetByEntity(ctx, models.EntityTypeFeature, feature.ID)
	if err == nil {
		resumeCtx.Notes = notes
	}

	// Get tasks with summaries
	tasks, err := s.taskRepo.ListByFeature(ctx, feature.ID)
	if err == nil {
		summaries := make([]*TaskSummary, 0, len(tasks))
		rollup := &TaskRollup{
			Total:    len(tasks),
			ByStatus: make(map[string]int),
		}
		for _, t := range tasks {
			summaries = append(summaries, &TaskSummary{
				Key:      t.Key,
				Title:    t.Title,
				Status:   string(t.Status),
				Priority: t.Priority,
			})
			rollup.ByStatus[string(t.Status)]++
		}
		resumeCtx.Tasks = summaries
		resumeCtx.TaskSummary = rollup
	}

	return resumeCtx, nil
}

// GetTaskResume aggregates all context needed to resume work on a task.
func (s *ResumeService) GetTaskResume(ctx context.Context, taskKey string) (*TaskResumeContext, error) {
	task, err := s.taskRepo.GetByKey(ctx, taskKey)
	if err != nil {
		return nil, fmt.Errorf("task not found: %s: %w", taskKey, err)
	}

	resumeCtx := &TaskResumeContext{
		Task:         task,
		ContextData:  parseOptionalResumeContext(task.ContextData),
		Dependencies: parseTaskDependencies(task.DependsOn),
	}
	if notes, noteErr := s.noteRepo.GetByEntity(ctx, models.EntityTypeTask, task.ID); noteErr == nil {
		resumeCtx.Notes = notes
	}
	s.populateTaskSessions(ctx, task.ID, resumeCtx)
	if s.shouldIncludeCompletionMeta(task.Status) {
		resumeCtx.CompletionMeta = buildTaskCompletionMeta(task)
	}
	return resumeCtx, nil
}

func (s *ResumeService) populateTaskSessions(ctx context.Context, taskID int64, resumeCtx *TaskResumeContext) {
	if s.sessionRepo == nil {
		return
	}
	if sessions, err := s.sessionRepo.GetByTaskID(ctx, taskID); err == nil {
		resumeCtx.WorkSessions = sessions
	}
	if stats, err := s.sessionRepo.GetSessionStatsByTaskID(ctx, taskID); err == nil {
		resumeCtx.SessionStats = stats
	}
	if activeSession, err := s.sessionRepo.GetActiveSessionByTaskID(ctx, taskID); err == nil && activeSession != nil {
		resumeCtx.ActiveSession = activeSession
	}
}

func parseTaskDependencies(dependsOn *string) []string {
	if dependsOn == nil || *dependsOn == "" {
		return nil
	}
	deps := strings.Split(strings.Trim(*dependsOn, "[]"), ",")
	parsed := make([]string, 0, len(deps))
	for _, dep := range deps {
		if cleaned := strings.Trim(strings.Trim(dep, "\""), " "); cleaned != "" {
			parsed = append(parsed, cleaned)
		}
	}
	return parsed
}

func (s *ResumeService) shouldIncludeCompletionMeta(status models.TaskStatus) bool {
	taskWf := s.taskWorkflow()
	isComp, err := taskWf.IsCompletionTerminalStatus(string(status))
	if err == nil && isComp {
		return true
	}
	if err != nil && !isNoCandidateError(err) {
		slog.Warn("resume: failed to resolve task completion terminal", "status", status, "error", err)
	}
	phase := taskWf.GetStatusMetadata(taskWf.NormalizeStatus(string(status))).Phase
	return strings.EqualFold(phase, "review")
}

func buildTaskCompletionMeta(task *models.Task) *models.CompletionMetadata {
	completionMeta := &models.CompletionMetadata{
		CompletedBy:      task.CompletedBy,
		CompletionNotes:  task.CompletionNotes,
		TestsPassed:      task.TestsPassed,
		TimeSpentMinutes: task.TimeSpentMinutes,
	}
	if task.VerificationStatus != nil {
		completionMeta.VerificationStatus = *task.VerificationStatus
	}
	if task.FilesChanged != nil && *task.FilesChanged != "" {
		if err := completionMeta.FromJSON(*task.FilesChanged); err != nil {
			return nil
		}
	}
	return completionMeta
}
