package services

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/jwwelbor/shark-task-manager/internal/config"
	"github.com/jwwelbor/shark-task-manager/internal/models"
	"github.com/jwwelbor/shark-task-manager/internal/repository"
	"github.com/jwwelbor/shark-task-manager/internal/workflow"
)

// TaskQueryRepository defines the repository interface needed by TaskQueryService.
// This is a subset of TaskRepository focused on query operations.
type TaskQueryRepository interface {
	List(ctx context.Context) ([]*models.Task, error)
	ListByFeatureKey(ctx context.Context, featureKey string) ([]*models.Task, error)
	ListByEpic(ctx context.Context, epicKey string) ([]*models.Task, error)
	FindByFileChanged(ctx context.Context, filePath string) ([]*models.Task, error)
	GetByKey(ctx context.Context, key string) (*models.Task, error)
	GetByID(ctx context.Context, id int64) (*models.Task, error)
	GetTaskDisplayDataRaw(ctx context.Context, taskID int64) (*repository.TaskDisplayDataRaw, error)
}

// TaskQueryService handles list, filter, search, and display-data queries for tasks.
// It is a focused sub-service extracted from TaskService to reduce its size.
type TaskQueryService struct {
	repo        TaskQueryRepository
	workflowSvc *workflow.Service
}

// NewTaskQueryService creates a new TaskQueryService.
//
// Parameters:
//   - repo: task repository for query operations (required, panics if nil)
func NewTaskQueryService(repo TaskQueryRepository) *TaskQueryService {
	requireNonNil(repo, "TaskQueryService requires a non-nil TaskQueryRepository")
	return &TaskQueryService{repo: repo}
}

// SetWorkflowService configures the workflow service used for status filtering.
func (s *TaskQueryService) SetWorkflowService(wf *workflow.Service) {
	s.workflowSvc = wf
}

func (s *TaskQueryService) taskWorkflow() *workflow.Service {
	if s.workflowSvc != nil {
		return s.workflowSvc.ForLevel(workflow.LevelTask)
	}
	return workflow.NewServiceFromMultiLevel(nil).ForLevel(workflow.LevelTask)
}

func resolveQueryCompletionStatus(taskWf *workflow.Service) (string, error) {
	canonical, err := taskWf.CompletionTerminalStatus()
	if err != nil {
		var noCandidate *config.NoCandidateError
		if errors.As(err, &noCandidate) {
			return "", nil
		}
		return "", err
	}
	return canonical, nil
}

// ListTasks retrieves tasks matching the given filters.
func (s *TaskQueryService) ListTasks(ctx context.Context, filters TaskFilters) ([]*models.Task, error) {
	tasks, err := s.fetchTasksForFilters(ctx, filters)
	if err != nil {
		return nil, err
	}
	taskWf := s.taskWorkflow()
	completedStatus := ""
	if !filters.ShowAll {
		completedStatus, err = resolveQueryCompletionStatus(taskWf)
		if err != nil {
			return nil, err
		}
	}
	filtered := make([]*models.Task, 0, len(tasks))
	for _, task := range tasks {
		if taskMatchesFilters(task, filters, taskWf, completedStatus) {
			filtered = append(filtered, task)
		}
	}
	sortTasks(filtered)
	return filtered, nil
}

func (s *TaskQueryService) fetchTasksForFilters(ctx context.Context, filters TaskFilters) ([]*models.Task, error) {
	switch {
	case filters.FeatureKey != "":
		tasks, err := s.repo.ListByFeatureKey(ctx, filters.FeatureKey)
		if err != nil {
			return nil, fmt.Errorf("failed to list tasks for feature %s: %w", filters.FeatureKey, err)
		}
		return tasks, nil
	case filters.EpicKey != "":
		tasks, err := s.repo.ListByEpic(ctx, filters.EpicKey)
		if err != nil {
			return nil, fmt.Errorf("failed to list tasks for epic %s: %w", filters.EpicKey, err)
		}
		return tasks, nil
	default:
		tasks, err := s.repo.List(ctx)
		if err != nil {
			return nil, fmt.Errorf("failed to list tasks: %w", err)
		}
		return tasks, nil
	}
}

func taskMatchesFilters(task *models.Task, filters TaskFilters, taskWf *workflow.Service, completedStatus string) bool {
	if filters.Status != "" && string(task.Status) != filters.Status {
		return false
	}
	if filters.AgentType != "" && (task.AgentType == nil || *task.AgentType != filters.AgentType) {
		return false
	}
	if !taskMatchesWorkflowFilters(task.Status, filters, taskWf, completedStatus) {
		return false
	}
	return taskMatchesTextAndPriority(task, filters)
}

func isBlockedStatusWithLegacyFallback(wfSvc *workflow.Service, status string) bool {
	if wfSvc.IsBlockedStatus(status) {
		return true
	}
	return len(wfSvc.GetStatusesByPhase("blocked")) == 0 &&
		strings.EqualFold(wfSvc.NormalizeStatus(status), "blocked")
}

func taskMatchesWorkflowFilters(status models.TaskStatus, filters TaskFilters, taskWf *workflow.Service, completedStatus string) bool {
	if filters.Blocked && !isBlockedStatusWithLegacyFallback(taskWf, string(status)) {
		return false
	}
	if !filters.ShowAll && filters.Status == "" && completedStatus != "" &&
		strings.EqualFold(taskWf.NormalizeStatus(string(status)), taskWf.NormalizeStatus(completedStatus)) {
		return false
	}
	return true
}

func taskMatchesTextAndPriority(task *models.Task, filters TaskFilters) bool {
	if filters.TitleSearch != "" && !strings.Contains(strings.ToLower(task.Title), strings.ToLower(filters.TitleSearch)) {
		return false
	}
	if filters.MinPriority > 0 && task.Priority < filters.MinPriority {
		return false
	}
	if filters.MaxPriority > 0 && task.Priority > filters.MaxPriority {
		return false
	}
	return true
}

// ListTasksWithPagination retrieves a paginated list of tasks matching the given filters.
func (s *TaskQueryService) ListTasksWithPagination(ctx context.Context, filters TaskFilters) ([]*models.Task, int, error) {
	allTasks, err := s.ListTasks(ctx, filters)
	if err != nil {
		return nil, 0, err
	}

	total := len(allTasks)

	start := filters.Offset
	if start > total {
		return []*models.Task{}, total, nil
	}

	if filters.Limit == 0 {
		return allTasks[start:], total, nil
	}

	end := start + filters.Limit
	if end > total {
		end = total
	}

	return allTasks[start:end], total, nil
}

// GetTasksByStatus groups tasks by status and returns count per status.
func (s *TaskQueryService) GetTasksByStatus(ctx context.Context, filters TaskFilters) (map[string]int, error) {
	filters.ShowAll = true

	tasks, err := s.ListTasks(ctx, filters)
	if err != nil {
		return nil, fmt.Errorf("failed to get tasks by status: %w", err)
	}

	statusMap := make(map[string]int)
	for _, task := range tasks {
		statusMap[string(task.Status)]++
	}

	return statusMap, nil
}

// GetTasksByAgent groups tasks by agent type and returns count per agent.
func (s *TaskQueryService) GetTasksByAgent(ctx context.Context, filters TaskFilters) (map[string]int, error) {
	tasks, err := s.ListTasks(ctx, filters)
	if err != nil {
		return nil, fmt.Errorf("failed to get tasks by agent: %w", err)
	}

	agentMap := make(map[string]int)
	for _, task := range tasks {
		if task.AgentType != nil {
			agentMap[*task.AgentType]++
		}
	}

	return agentMap, nil
}

// GetBlockedTasks returns all blocked tasks matching the given filters.
func (s *TaskQueryService) GetBlockedTasks(ctx context.Context, filters TaskFilters) ([]*models.Task, error) {
	filters.Blocked = true
	filters.ShowAll = true

	tasks, err := s.ListTasks(ctx, filters)
	if err != nil {
		return nil, fmt.Errorf("failed to get blocked tasks: %w", err)
	}

	return tasks, nil
}

// SearchByFile finds tasks that reference or are related to the given file path.
func (s *TaskQueryService) SearchByFile(ctx context.Context, filePath string, filters TaskFilters) ([]*models.Task, error) {
	tasks, err := s.repo.FindByFileChanged(ctx, filePath)
	if err != nil {
		return nil, fmt.Errorf("failed to search tasks by file %s: %w", filePath, err)
	}
	if filters.Status == "" && filters.EpicKey == "" && filters.FeatureKey == "" {
		return tasks, nil
	}
	return filterTasksByFileScope(tasks, filters), nil
}

func filterTasksByFileScope(tasks []*models.Task, filters TaskFilters) []*models.Task {
	filtered := make([]*models.Task, 0, len(tasks))
	epicKeyUpper := strings.ToUpper(filters.EpicKey)
	featureKeyUpper := strings.ToUpper(filters.FeatureKey)
	for _, t := range tasks {
		if taskMatchesFileScope(t, filters.Status, epicKeyUpper, featureKeyUpper) {
			filtered = append(filtered, t)
		}
	}
	return filtered
}

func taskMatchesFileScope(t *models.Task, status, epicKeyUpper, featureKeyUpper string) bool {
	if status != "" && string(t.Status) != status {
		return false
	}
	keyUpper := strings.ToUpper(t.Key)
	if epicKeyUpper != "" && !strings.Contains(keyUpper, epicKeyUpper) {
		return false
	}
	if featureKeyUpper != "" && !strings.Contains(keyUpper, featureKeyUpper) {
		return false
	}
	return true
}

// GetTaskDisplayData fetches all data needed to display a task in a single SQL query
// via the task_display_data view. This reduces round-trips from ~5 to 1, critical for
// Turso cloud databases where each round-trip costs ~150-200ms.
func (s *TaskQueryService) GetTaskDisplayData(ctx context.Context, task *models.Task) (*TaskDisplayData, error) {
	raw, err := s.repo.GetTaskDisplayDataRaw(ctx, task.ID)
	if err != nil {
		return nil, fmt.Errorf("failed to get display data for task %s: %w", task.Key, err)
	}
	result := newEmptyTaskDisplayData()
	if err := populateTaskDisplayRelationships(task.Key, raw, result); err != nil {
		return nil, err
	}
	if err := populateTaskDisplayExtras(task.ID, task.Key, raw, result); err != nil {
		return nil, err
	}
	return result, nil
}

func newEmptyTaskDisplayData() *TaskDisplayData {
	return &TaskDisplayData{
		BlockedBy:     make([]RelationshipWithTask, 0),
		Blocks:        make([]RelationshipWithTask, 0),
		Relationships: make([]RelationshipWithTask, 0),
		Dependencies:  make([]*models.Task, 0),
		RelatedDocs:   make([]*models.Document, 0),
		Notes:         make([]*models.EntityNote, 0),
	}
}

func populateTaskDisplayRelationships(taskKey string, raw *repository.TaskDisplayDataRaw, result *TaskDisplayData) error {
	var err error
	if result.BlockedBy, err = unmarshalJSONArray[RelationshipWithTask](raw.BlockedByJSON); err != nil {
		return fmt.Errorf("failed to unmarshal blocked_by for task %s: %w", taskKey, err)
	}
	if result.Blocks, err = unmarshalJSONArray[RelationshipWithTask](raw.BlocksJSON); err != nil {
		return fmt.Errorf("failed to unmarshal blocks for task %s: %w", taskKey, err)
	}
	if result.Relationships, err = unmarshalJSONArray[RelationshipWithTask](raw.RelationshipsJSON); err != nil {
		return fmt.Errorf("failed to unmarshal relationships for task %s: %w", taskKey, err)
	}
	return nil
}

func populateTaskDisplayExtras(taskID int64, taskKey string, raw *repository.TaskDisplayDataRaw, result *TaskDisplayData) error {
	depsRaw, err := unmarshalJSONArray[taskDependencyJSON](raw.DependenciesJSON)
	if err != nil {
		return fmt.Errorf("failed to unmarshal dependencies for task %s: %w", taskKey, err)
	}
	for _, d := range depsRaw {
		result.Dependencies = append(result.Dependencies, &models.Task{
			BaseEntity: models.BaseEntity{Key: d.Key, Title: d.Title},
			Status:     models.TaskStatus(d.Status),
		})
	}
	docsRaw, err := unmarshalJSONArray[documentJSON](raw.DocumentsJSON)
	if err != nil {
		return fmt.Errorf("failed to unmarshal documents for task %s: %w", taskKey, err)
	}
	for _, d := range docsRaw {
		result.RelatedDocs = append(result.RelatedDocs, &models.Document{ID: d.ID, Title: d.Title, FilePath: d.FilePath})
	}
	notesRaw, err := unmarshalJSONArray[noteJSON](raw.NotesJSON)
	if err != nil {
		return fmt.Errorf("failed to unmarshal notes for task %s: %w", taskKey, err)
	}
	for _, n := range notesRaw {
		result.Notes = append(result.Notes, &models.EntityNote{
			ID: n.ID, EntityType: models.EntityTypeTask, EntityID: taskID,
			NoteType: models.NoteType(n.NoteType), Content: n.Content, CreatedBy: n.CreatedBy, Metadata: n.Metadata,
		})
	}
	return nil
}
