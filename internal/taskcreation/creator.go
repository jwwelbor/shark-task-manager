package taskcreation

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"strings"
	"time"

	"github.com/jwwelbor/shark-task-manager/internal/fileops"
	"github.com/jwwelbor/shark-task-manager/internal/keys"
	"github.com/jwwelbor/shark-task-manager/internal/models"
	"github.com/jwwelbor/shark-task-manager/internal/pathresolver"
	"github.com/jwwelbor/shark-task-manager/internal/repository"
	"github.com/jwwelbor/shark-task-manager/internal/repository/dbconn"
	"github.com/jwwelbor/shark-task-manager/internal/templates"
	"github.com/jwwelbor/shark-task-manager/internal/workflow"
)

// Creator orchestrates the complete task creation workflow
type Creator struct {
	db               *repository.DB
	keygen           *KeyGenerator
	validator        *Validator
	renderer         *templates.Renderer
	taskRepo         *repository.TaskRepository
	taskKeyLookup    func(context.Context, string) (*models.Task, error)
	historyRepo      *repository.TaskHistoryRepository //nolint:staticcheck // Deprecated: will migrate to EntityHistoryRepository
	epicRepo         *repository.EpicRepository
	featureRepo      *repository.FeatureRepository
	relationshipRepo *repository.EntityRelationshipRepository
	pathResolver     *pathresolver.PathResolver
	projectRoot      string
	workflowService  *workflow.Service
	verbose          bool
	afterCreateHook  func(context.Context, *sql.Tx, *models.Task) error
}

var ErrInvalidTaskCustomKey = errors.New("invalid task custom key")

// SetAfterCreateHook installs optional work that must complete in the task
// creation transaction after the task and its history row exist. It is used by
// the service layer to maintain parent aggregates before returning success.
func (c *Creator) SetAfterCreateHook(hook func(context.Context, *sql.Tx, *models.Task) error) {
	c.afterCreateHook = hook
}

// NewCreator creates a new task creator.
// The workflowService is optional - if nil, it will be created using projectRoot.
func NewCreator(
	db *repository.DB,
	keygen *KeyGenerator,
	validator *Validator,
	renderer *templates.Renderer,
	taskRepo *repository.TaskRepository,
	historyRepo *repository.TaskHistoryRepository, //nolint:staticcheck // Deprecated: will migrate to EntityHistoryRepository
	epicRepo *repository.EpicRepository,
	featureRepo *repository.FeatureRepository,
	projectRoot string,
	workflowService *workflow.Service,
) *Creator {
	// Create workflow service if not provided
	if workflowService == nil {
		workflowService = workflow.NewService(projectRoot)
	}

	return &Creator{
		db:               db,
		keygen:           keygen,
		validator:        validator,
		renderer:         renderer,
		taskRepo:         taskRepo,
		taskKeyLookup:    taskRepo.GetByKey,
		historyRepo:      historyRepo,
		epicRepo:         epicRepo,
		featureRepo:      featureRepo,
		relationshipRepo: repository.NewEntityRelationshipRepository(db),
		pathResolver:     pathresolver.NewPathResolver(epicRepo, featureRepo, nil, projectRoot),
		projectRoot:      projectRoot,
		workflowService:  workflowService,
		verbose:          false,
	}
}

// SetVerbose enables or disables verbose logging
func (c *Creator) SetVerbose(verbose bool) {
	c.verbose = verbose
}

// CreateTaskInput holds the input for creating a task
type CreateTaskInput struct {
	EpicKey        string
	FeatureKey     string
	Title          string
	Description    string
	AgentType      string
	Priority       int
	DependsOn      string
	ExecutionOrder int
	CustomKey      string // Custom key override (optional)
	Filename       string // Custom filename path (relative to project root)
	Force          bool   // Force reassignment if file already claimed
	Create         bool   // Create file if it doesn't exist (when Filename is specified)
	Size           *int   // Optional size value (nil = unset)
	// Body, when non-empty, replaces the rendered placeholder body of the
	// task's markdown file (frontmatter is preserved). Empty string means
	// "use the rendered template body as-is".
	Body string
}

// CreateTaskResult holds the result of task creation
type CreateTaskResult struct {
	Task          *models.Task
	FilePath      string
	FileWasLinked bool // True if file existed and was linked, false if new file was created
}

// CreateTask orchestrates the complete task creation workflow
func (c *Creator) CreateTask(ctx context.Context, input CreateTaskInput) (*CreateTaskResult, error) {
	validated, err := c.validateCreateTaskInput(ctx, input)
	if err != nil {
		return nil, err
	}

	tx, err := c.db.BeginTxContext(ctx)
	if err != nil {
		return nil, fmt.Errorf("failed to begin transaction: %w", err)
	}
	defer func() { _ = tx.Rollback() }()

	key, err := c.resolveTaskKey(ctx, tx, input, validated.NormalizedFeatureKey)
	if err != nil {
		return nil, err
	}
	target, err := c.resolveTaskFilePath(ctx, input, validated.NormalizedFeatureKey, key)
	if err != nil {
		return nil, err
	}
	if err := c.handleFileCollision(ctx, tx, target.filePath, input.Force); err != nil {
		return nil, err
	}

	now := time.Now().UTC()
	task, err := c.createAndPersistTask(ctx, tx, input, validated, target.filePath, key, now)
	if err != nil {
		return nil, err
	}
	writeResult, err := c.renderAndWriteTaskFile(input, validated, key, target, now)
	if err != nil {
		return nil, err
	}
	if err := commitTaskTx(tx, target.fullFilePath, writeResult); err != nil {
		return nil, err
	}

	return &CreateTaskResult{
		Task:          task,
		FilePath:      target.filePath,
		FileWasLinked: isTaskFileLinked(target.fileExists, writeResult),
	}, nil
}

func (c *Creator) validateCreateTaskInput(ctx context.Context, input CreateTaskInput) (*ValidatedTaskData, error) {
	return c.validator.ValidateTaskInput(ctx, TaskInput{
		EpicKey:     input.EpicKey,
		FeatureKey:  input.FeatureKey,
		Title:       input.Title,
		Description: input.Description,
		AgentType:   input.AgentType,
		Priority:    input.Priority,
		DependsOn:   input.DependsOn,
	})
}

func (c *Creator) resolveTaskKey(ctx context.Context, tx *sql.Tx, input CreateTaskInput, featureKey string) (string, error) {
	if input.CustomKey == "" {
		return c.keygen.GenerateTaskKeyWithTx(ctx, tx, input.EpicKey, featureKey)
	}
	normalizedKey, err := resolveTaskCustomKey(input.CustomKey, featureKey)
	if err != nil {
		return "", err
	}
	// Validate custom key doesn't already exist
	if err := validateTaskCustomKeyAvailability(ctx, normalizedKey, c.taskKeyLookup, func() (string, error) {
		return c.keygen.GenerateTaskKeyWithTx(ctx, tx, input.EpicKey, featureKey)
	}); err != nil {
		return "", err
	}
	return normalizedKey, nil
}

func (c *Creator) createAndPersistTask(
	ctx context.Context,
	tx *sql.Tx,
	input CreateTaskInput,
	validated *ValidatedTaskData,
	filePath string,
	key string,
	now time.Time,
) (*models.Task, error) {
	initialStatus := c.workflowService.GetInitialStatus()
	task, err := buildTaskModel(key, input, validated, filePath, initialStatus, now)
	if err != nil {
		return nil, err
	}
	if err := c.taskRepo.CreateWithTx(ctx, tx, task); err != nil {
		return nil, fmt.Errorf("failed to create task in database: %w", err)
	}
	if err := c.persistTaskDependencies(ctx, tx, task.ID, validated.ValidatedDependencies); err != nil {
		return nil, err
	}
	if err := insertTaskHistory(ctx, tx, task.ID, initialStatus, now); err != nil {
		return nil, err
	}
	if c.afterCreateHook != nil {
		if err := c.afterCreateHook(ctx, tx, task); err != nil {
			return nil, fmt.Errorf("failed to maintain task aggregates: %w", err)
		}
	}
	return task, nil
}

func buildTaskModel(
	key string,
	input CreateTaskInput,
	validated *ValidatedTaskData,
	filePath string,
	initialStatus models.TaskStatus,
	now time.Time,
) (*models.Task, error) {
	var dependsOnJSON *string
	if len(validated.ValidatedDependencies) > 0 {
		depsBytes, err := json.Marshal(validated.ValidatedDependencies)
		if err != nil {
			return nil, fmt.Errorf("failed to marshal dependencies: %w", err)
		}
		depsStr := string(depsBytes)
		dependsOnJSON = &depsStr
	}

	var description *string
	if input.Description != "" {
		description = &input.Description
	}

	var executionOrder *int
	if input.ExecutionOrder > 0 {
		executionOrder = &input.ExecutionOrder
	}

	return &models.Task{
		BaseEntity: models.BaseEntity{
			Key:         key,
			Title:       input.Title,
			Description: description,
			FilePath:    &filePath,
			Size:        input.Size,
			CreatedAt:   now,
			UpdatedAt:   now,
		},
		FeatureID:      validated.FeatureID,
		Status:         initialStatus,
		AgentType:      &validated.AgentType,
		Priority:       input.Priority,
		DependsOn:      dependsOnJSON,
		ExecutionOrder: executionOrder,
	}, nil
}

func (c *Creator) persistTaskDependencies(ctx context.Context, tx *sql.Tx, taskID int64, dependencyKeys []string) error {
	// Persist dependencies in the canonical relationship graph as part of the
	// same transaction. The legacy DependsOn JSON remains for compatibility.
	for _, dependencyKey := range dependencyKeys {
		dependency, err := c.taskRepo.GetByKey(ctx, dependencyKey)
		if err != nil {
			return fmt.Errorf("failed to resolve dependency task %s: %w", dependencyKey, err)
		}
		if err := c.relationshipRepo.CreateWithTx(ctx, tx, &models.EntityRelationship{
			FromEntityType:   models.EntityTypeTask,
			FromEntityID:     taskID,
			ToEntityType:     models.EntityTypeTask,
			ToEntityID:       dependency.ID,
			RelationshipType: models.EntityRelDependsOn,
		}); err != nil {
			return fmt.Errorf("failed to persist task dependency %s: %w", dependencyKey, err)
		}
	}
	return nil
}

func insertTaskHistory(ctx context.Context, tx *sql.Tx, taskID int64, initialStatus models.TaskStatus, now time.Time) error {
	agent := getCurrentUser()
	history := &models.TaskHistory{
		TaskID:    taskID,
		OldStatus: nil,
		NewStatus: string(initialStatus),
		Agent:     &agent,
		Notes:     stringPtr("Task created"),
		Timestamp: now,
	}
	historyQuery := `
		INSERT INTO entity_history (entity_type, entity_id, from_status, to_status, changed_by, notes, changed_at)
		VALUES ('task', ?, ?, ?, ?, ?, ?)
	`
	if _, err := tx.ExecContext(ctx, historyQuery, history.TaskID, history.OldStatus, history.NewStatus, history.Agent, history.Notes, dbconn.FormatTime(history.Timestamp)); err != nil {
		return fmt.Errorf("failed to create history record: %w", err)
	}
	return nil
}

func (c *Creator) renderAndWriteTaskFile(
	input CreateTaskInput,
	validated *ValidatedTaskData,
	key string,
	target taskFileTarget,
	now time.Time,
) (*fileops.WriteResult, error) {
	// Render template with selection priority: custom > agent > general
	markdown, err := c.renderTaskMarkdown(input, validated, key, now)
	if err != nil {
		return nil, err
	}
	if target.fileExists {
		return nil, nil
	}
	return c.writeTaskFile(input, target.filePath, markdown)
}

func (c *Creator) renderTaskMarkdown(
	input CreateTaskInput,
	validated *ValidatedTaskData,
	key string,
	now time.Time,
) (string, error) {
	templateData := templates.TemplateData{
		Key:         key,
		Title:       input.Title,
		Description: input.Description,
		Epic:        input.EpicKey,
		Feature:     validated.NormalizedFeatureKey,
		AgentType:   validated.AgentType,
		Priority:    input.Priority,
		DependsOn:   validated.ValidatedDependencies,
		CreatedAt:   now,
	}
	markdown, err := c.renderer.Render(validated.AgentType, templateData)
	if err != nil {
		return "", fmt.Errorf("failed to render template: %w", err)
	}
	// Apply caller-supplied body override (e.g. --content / piped stdin).
	if input.Body != "" {
		markdown = fileops.ReplaceBodyAfterFrontmatter(markdown, input.Body)
	}
	return markdown, nil
}

// resolveTaskCustomKey normalizes a caller-supplied task key and ensures it
// belongs to the feature receiving the new task.
func resolveTaskCustomKey(customKey, featureKey string) (string, error) {
	normalizedKey, err := keys.NormalizeTaskKey(customKey)
	if err != nil {
		return "", fmt.Errorf("%w: %q; expected format T-%s-### or %s-### (e.g. T-%s-001)",
			ErrInvalidTaskCustomKey, customKey, featureKey, featureKey, featureKey)
	}
	if !strings.HasPrefix(normalizedKey, "T-"+featureKey+"-") {
		return "", fmt.Errorf("task key %q does not belong to feature %q", normalizedKey, featureKey)
	}
	return normalizedKey, nil
}

func validateTaskCustomKeyAvailability(
	ctx context.Context,
	key string,
	lookup func(context.Context, string) (*models.Task, error),
	suggest func() (string, error),
) error {
	existing, err := lookup(ctx, key)
	if err == nil && existing != nil {
		// Suggestion failures must not mask a duplicate-key error.
		if next, suggestErr := suggest(); suggestErr == nil && next != "" {
			return keys.DuplicateKeyError("task", key, next)
		}
		return keys.DuplicateKeyError("task", key, "")
	}
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return fmt.Errorf("failed to check existing task key %s: %w", key, err)
	}
	return nil
}

// getCurrentUser returns the current user identifier
func getCurrentUser() string {
	if user := os.Getenv("USER"); user != "" {
		return user
	}
	if user := os.Getenv("USERNAME"); user != "" {
		return user
	}
	return "system"
}

// stringPtr returns a pointer to a string
func stringPtr(s string) *string {
	return &s
}

// NOTE: getInitialTaskStatus has been removed and replaced with WorkflowService.GetInitialStatus()
// See T-E07-F16-012 for details on the refactoring.
