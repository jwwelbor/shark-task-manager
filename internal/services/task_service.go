package services

import (
	"context"
	"database/sql"
	"time"

	"github.com/jwwelbor/shark-task-manager/internal/config"
	"github.com/jwwelbor/shark-task-manager/internal/models"
	"github.com/jwwelbor/shark-task-manager/internal/repository"
	"github.com/jwwelbor/shark-task-manager/internal/taskcreation"
	"github.com/jwwelbor/shark-task-manager/internal/workflow"
	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/trace"
)

// WorkSessionStats contains aggregated statistics for a task's work sessions.
type WorkSessionStats struct {
	TotalSessions   int
	TotalDuration   time.Duration
	AverageDuration time.Duration
	MedianDuration  time.Duration
	ActiveSession   bool
}

// TaskWorkSessions contains work sessions and statistics for a task.
type TaskWorkSessions struct {
	TaskKey   string
	TaskTitle string
	Sessions  []*models.WorkSession
	Stats     *WorkSessionStats
}

// WorkSessionRepository defines the interface for work session data access.
// This interface is satisfied by *repository.WorkSessionRepository (via workSessionAdapter).
type WorkSessionRepository interface {
	// GetByTaskID retrieves all work sessions for a task
	GetByTaskID(ctx context.Context, taskID int64) ([]*models.WorkSession, error)
	// GetSessionStatsByTaskID retrieves aggregated statistics for a task's sessions
	GetSessionStatsByTaskID(ctx context.Context, taskID int64) (*WorkSessionStats, error)
	// GetActiveSessionByTaskID retrieves the currently active (not yet ended) work session for a task, if any
	GetActiveSessionByTaskID(ctx context.Context, taskID int64) (*models.WorkSession, error)
	// GetSessionAnalyticsByFeature retrieves session analytics aggregated for all tasks in a feature
	GetSessionAnalyticsByFeature(ctx context.Context, featureID int64, agentType *string) (*SessionAnalytics, error)
	// GetSessionAnalyticsByEpic retrieves session analytics aggregated for all tasks in an epic
	GetSessionAnalyticsByEpic(ctx context.Context, epicID int64, agentType *string) (*SessionAnalytics, error)
}

// TaskRepository defines the repository interface needed by TaskService.
// This interface is satisfied by *repository.TaskRepository.
type TaskRepository interface {
	// CRUD operations
	Create(ctx context.Context, task *models.Task) error
	GetByKey(ctx context.Context, key string) (*models.Task, error)
	GetByID(ctx context.Context, id int64) (*models.Task, error)
	Update(ctx context.Context, task *models.Task) error
	// UpdateNoResequence updates a task without cascading execution_order
	// changes to siblings. Used to preserve intentional duplicate-order
	// groups (parallel work). Wired from `--parallel` on `shark task update`.
	UpdateNoResequence(ctx context.Context, task *models.Task) error
	Delete(ctx context.Context, id int64) error

	// Query operations
	List(ctx context.Context) ([]*models.Task, error)
	ListByFeature(ctx context.Context, featureID int64) ([]*models.Task, error)
	ListByFeatureKey(ctx context.Context, featureKey string) ([]*models.Task, error)
	ListByEpic(ctx context.Context, epicKey string) ([]*models.Task, error)

	// Dependency operations
	GetTaskDependencies(ctx context.Context, taskKey string) ([]*models.Task, error)
	GetTaskDependents(ctx context.Context, taskKey string) ([]*models.Task, error)

	// Status operations (service layer will wrap these with business logic)
	UpdateStatus(ctx context.Context, taskID int64, newStatus models.TaskStatus, agent *string, notes *string) error
	UpdateStatusForced(ctx context.Context, taskID int64, newStatus models.TaskStatus, agent *string, notes *string, rejectionReason *string, documentPath *string, force bool) error
	// UpdateStatusForcedWithUnblock atomically updates status and auto-unblocks dependent tasks.
	// Returns the list of task keys that were automatically unblocked.
	UpdateStatusForcedWithUnblock(ctx context.Context, taskID int64, newStatus models.TaskStatus, agent *string, notes *string, rejectionReason *string, documentPath *string, force bool) ([]string, error)

	// StatusUpdateRaw performs an atomic status update without any business-logic validation.
	// It updates the task status, creates a history record, optionally creates a rejection note,
	// and auto-unblocks dependents on terminal statuses -- all in a single transaction.
	// All validation (transition validity, backward checks, reason requirements) must be
	// performed by the service layer BEFORE calling this method.
	// Returns the list of auto-unblocked task keys.
	StatusUpdateRaw(ctx context.Context, params models.StatusUpdateParams) ([]string, error)
	UpdateStatusIfCurrent(ctx context.Context, taskID int64, expectedStatus models.TaskStatus, newStatus models.TaskStatus) (bool, error)

	// StatusUpdateRawWithTx performs the same operation as StatusUpdateRaw but within a
	// caller-provided transaction. Services use this to own the transaction boundary when
	// multiple repository operations must be atomic (Standard 8: services own transactions).
	// Returns the list of auto-unblocked task keys.
	StatusUpdateRawWithTx(ctx context.Context, tx *sql.Tx, params models.StatusUpdateParams) ([]string, error)

	// BeginTx starts a new database transaction for use by the service layer.
	// Services own transaction boundaries per Standard 8; repositories participate
	// in service-owned transactions by accepting *sql.Tx parameters.
	BeginTx(ctx context.Context) (*sql.Tx, error)

	// Search operations
	FindByFileChanged(ctx context.Context, filePath string) ([]*models.Task, error)

	// Key prefix search - returns all tasks whose key starts with the given prefix.
	// Used for key generation to avoid UNIQUE constraint collisions.
	ListByKeyPrefix(ctx context.Context, prefix string) ([]*models.Task, error)

	// Display data - single-query aggregation via task_display_data view
	GetTaskDisplayDataRaw(ctx context.Context, taskID int64) (*repository.TaskDisplayDataRaw, error)

	// GetRejectionCounts returns rejection counts and last rejection timestamps
	// for a batch of tasks. Counts come from entity_notes rows with
	// note_type='rejection' (written when a backward/forced status transition
	// stores a rejection reason). Used by GetTask/ListTasks to populate the
	// derived RejectionCount/LastRejectionAt fields on models.Task.
	GetRejectionCounts(ctx context.Context, taskIDs []int64) (map[int64]int, map[int64]*time.Time, error)
}

// taskDependencyClearer is an optional repository capability used only for an
// explicit ClearDependsOn request. Keeping it narrow avoids changing ordinary
// update semantics for relationship-backed dependencies.
type taskDependencyClearer interface {
	UpdateClearingDependencies(ctx context.Context, task *models.Task, skipResequence bool) error
}

// taskDeleteWithTx is the optional transaction-aware delete seam used when
// aggregate maintenance is wired. Keeping it separate preserves lightweight
// service mocks that do not need database transaction behavior.
type taskDeleteWithTx interface {
	DeleteWithTx(ctx context.Context, tx *sql.Tx, id int64) error
}

// TaskHistoryRepository defines the repository interface for task history access.
// This interface is satisfied by *repository.TaskHistoryRepository.
type TaskHistoryRepository interface {
	// GetHistoryByTaskKey retrieves all history records for a task by its key
	GetHistoryByTaskKey(ctx context.Context, taskKey string) ([]*models.TaskHistory, error)
	// ListWithFilters retrieves history records with optional filters
	ListWithFilters(ctx context.Context, filters HistoryFilters) ([]*models.TaskHistory, error)
}

// HistoryFilters defines filters for querying task history.
// This mirrors repository.HistoryFilters to avoid direct repository dependency in services.
type HistoryFilters struct {
	Agent      *string    // Filter by agent ID
	Since      *time.Time // Filter by timestamp (>= since)
	EpicKey    *string    // Filter by epic key
	FeatureKey *string    // Filter by feature key
	OldStatus  *string    // Filter by old status
	NewStatus  *string    // Filter by new status
	Limit      int        // Maximum number of records to return (default 50)
	Offset     int        // Number of records to skip for pagination
}

// TaskService provides business logic for task operations.
// It orchestrates task lifecycle, status transitions, dependency validation,
// and coordinates with workflow and taskcreation services.
// AnalyticsEpicRepository is the minimal epic repo interface needed for analytics scope resolution.
type AnalyticsEpicRepository interface {
	GetByKey(ctx context.Context, key string) (*models.Epic, error)
}

// AnalyticsFeatureRepository is the minimal feature repo interface needed for analytics scope resolution.
type AnalyticsFeatureRepository interface {
	GetByKey(ctx context.Context, key string) (*models.Feature, error)
}

type TaskService struct {
	repo                 TaskRepository
	entitySvc            *EntityService
	creatorSvc           *taskcreation.Creator
	historyRepo          TaskHistoryRepository
	entityHistoryRepo    EntityHistoryRecorder // optional: records to entity_history table
	docRepo              config.DocumentRepository
	relRepo              config.TaskRelationshipRepository // for template placeholder population (ListRelatedTaskKeys)
	sessionRepo          WorkSessionRepository
	epicRepo             AnalyticsEpicRepository
	featureRepo          AnalyticsFeatureRepository
	featureService       *FeatureService               // optional: triggers progress recalc on status change
	aggregateCoordinator *AggregateMutationCoordinator // optional: owns transactional parent aggregate maintenance
	enrichRepo           config.TemplateEnrichmentRepository
	docSvc               *EntityDocumentService // shared document operations; built by SetWritableDocRepo
	searchIndexer        SearchIndexer
	// tagSvc is optional — nil disables tag integration.
	// TagQuerier extends TagAttacher with EntityIDsByTags for list filtering (F05).
	tagSvc TagQuerier

	// sizeCfg is optional — nil disables size enforcement on create.
	// When set, CreateTask requires input.Size when EntityTypeTask is listed
	// in cfg.SizeRequiredFor(). Mirrors tag enforcement.
	sizeCfg SizeEnforcementConfig

	// Cascade reopen dependencies (all optional; cascade fires only when all are non-nil).
	cascadeDB          txBeginner
	cascadeFeatureRepo CascadeFeatureRepo
	cascadeEpicRepo    CascadeEpicRepo
	cascadeHistQuerier ParentReopenHistoryQuerier
	cascadeHistTx      EntityHistoryTxRecorder

	// Sub-services for delegating extracted functionality.
	// When non-nil, method calls are delegated to the sub-service instead of
	// using the inline implementations in this file.
	queryService   *TaskQueryService
	historyService *TaskHistoryService

	tracer trace.Tracer // optional; defaults to otel.Tracer("shark/services/task") if nil
}

// NewTaskService creates a new TaskService with the required dependencies.
// The entitySvc provides shared transition logic; it is automatically scoped to task level.
// creatorSvc, docRepo, and relRepo can be nil for graceful degradation.
// Rejection note creation is handled by EntityService (via SetNoteRepo).
//
// Parameters:
//   - repo: task repository for data access (required, panics if nil)
//   - entitySvc: entity service for shared validation and transition helpers (required, panics if nil)
//   - creatorSvc: task creation service for key generation and file creation (optional)
//
// Returns:
//   - *TaskService: configured task service instance
//
// Panics:
//   - If repo is nil (required dependency)
//   - If entitySvc is nil (required dependency)
func NewTaskService(repo TaskRepository, entitySvc *EntityService, creatorSvc *taskcreation.Creator) *TaskService {
	requireNonNil(repo, "TaskService requires a non-nil TaskRepository")
	requireNonNil(entitySvc, "TaskService requires a non-nil EntityService")
	return &TaskService{
		repo:       repo,
		entitySvc:  entitySvc.ForLevel(workflow.LevelTask),
		creatorSvc: creatorSvc,
		docRepo:    nil,
	}
}

// SetDocRepo sets the read-only document repository on the service.
// This enables GetRelatedDocuments and document listing operations.
func (s *TaskService) SetDocRepo(docRepo config.DocumentRepository) {
	s.docRepo = docRepo
}

// SetReviewReworkQuestionBlocker wires the transaction-bound Question gate
// used by structured review kickbacks.
func (s *TaskService) SetReviewReworkQuestionBlocker(blocker ReviewReworkQuestionBlocker) {
	s.entitySvc.SetReviewReworkQuestionBlocker(blocker)
}

// SetRelRepo sets the task relationship repository for template placeholder population.
func (s *TaskService) SetRelRepo(relRepo config.TaskRelationshipRepository) {
	s.relRepo = relRepo
}

// SetEnrichRepo sets the template enrichment repository on the service.
// This enables enrichment data population for template rendering.
func (s *TaskService) SetEnrichRepo(enrichRepo config.TemplateEnrichmentRepository) {
	s.enrichRepo = enrichRepo
}

// SetQueryService sets the query sub-service for delegating list/query/display operations.
// When set, calls to ListTasks, GetTasksByStatus, GetTasksByAgent, GetBlockedTasks,
// SearchByFile, and GetTaskDisplayData are delegated to the sub-service.
func (s *TaskService) SetQueryService(svc *TaskQueryService) {
	s.queryService = svc
}

// SetHistoryService sets the history sub-service for delegating history/analytics operations.
// When set, calls to GetTaskHistory, ListHistory, GetWorkSessions, and GetSessionAnalytics
// are delegated to the sub-service.
func (s *TaskService) SetHistoryService(svc *TaskHistoryService) {
	s.historyService = svc
}

// SetTracer sets the OpenTelemetry tracer for the service.
// When nil, getTracer falls back to the OTel global tracer (noop until provider is wired).
func (s *TaskService) SetTracer(t trace.Tracer) {
	s.tracer = t
}

// getTracer returns the configured tracer or falls back to the OTel global tracer.
func (s *TaskService) getTracer() trace.Tracer {
	if s.tracer != nil {
		return s.tracer
	}
	return otel.Tracer("shark/services/task")
}

// getOrInitQueryService returns the query sub-service, lazily initializing it from
// the task repo if it has not been set via SetQueryService.
func (s *TaskService) getOrInitQueryService() *TaskQueryService {
	if s.queryService == nil {
		s.queryService = NewTaskQueryService(s.repo)
	}
	return s.queryService
}

// SetWritableDocRepo sets the writable document repository for link/unlink operations.
// This is optional; commands needing document write operations must call this before use.
func (s *TaskService) SetWritableDocRepo(writableRepo EntityDocumentRepository, linkRepo EntityDocumentLinkRepository, projectRoot string) {
	s.docSvc = NewEntityDocumentService(
		writableRepo,
		linkRepo,
		EntityLookupFnFromRepo(&taskSvcKeyLookup{repo: s.repo}),
		projectRoot,
	)
}

// taskSvcKeyLookup adapts TaskRepository to EntityKeyLookup.
type taskSvcKeyLookup struct {
	repo TaskRepository
}

func (a *taskSvcKeyLookup) GetByKey(ctx context.Context, key string) (models.Entity, error) {
	return a.repo.GetByKey(ctx, key)
}

// GetTaskRepository returns the task repository for use by tree traversal functions.
// This is a low-level accessor needed by the dependency tree visualization in CLI commands.
func (s *TaskService) GetTaskRepository() TaskRepository {
	return s.repo
}

// SetHistoryRepo sets the task history repository for this service.
// This is used by CLI global accessors to wire optional history repository
// after initial construction via NewTaskService.
func (s *TaskService) SetHistoryRepo(repo TaskHistoryRepository) {
	s.historyRepo = repo
	if s.historyService == nil {
		s.historyService = &TaskHistoryService{historyRepo: repo}
	} else {
		s.historyService.historyRepo = repo
	}
}

// SetEntityHistoryRepo sets the entity history recorder for recording status transitions
// to the polymorphic entity_history table. Optional — degrades gracefully when nil.
func (s *TaskService) SetEntityHistoryRepo(repo EntityHistoryRecorder) {
	s.entityHistoryRepo = repo
}

// SetSessionRepo sets the work session repository for analytics.
// This is used by CLI global accessors to wire optional session repository
// after initial construction via NewTaskService.
func (s *TaskService) SetSessionRepo(repo WorkSessionRepository) {
	s.sessionRepo = repo
	if s.historyService == nil {
		s.historyService = &TaskHistoryService{sessionRepo: repo}
	} else {
		s.historyService.sessionRepo = repo
	}
}

// SetEpicRepo sets the analytics epic repository for scope resolution.
// This is used by CLI global accessors to wire optional epic repository
// after initial construction via NewTaskService.
func (s *TaskService) SetEpicRepo(repo AnalyticsEpicRepository) {
	s.epicRepo = repo
}

// SetFeatureRepo sets the analytics feature repository for scope resolution.
// This is used by CLI global accessors to wire optional feature repository
// after initial construction via NewTaskService.
func (s *TaskService) SetFeatureRepo(repo AnalyticsFeatureRepository) {
	s.featureRepo = repo
}

// SetTagService wires the optional TagQuerier dependency. When nil, tag
// hooks in CreateTask, UpdateTask, and ListTasks are skipped silently.
// TagQuerier extends TagAttacher with EntityIDsByTags for list filtering (F05).
func (s *TaskService) SetTagService(tagSvc TagQuerier) {
	s.tagSvc = tagSvc
}

// SetSearchIndexer wires the optional search indexer used after task writes.
func (s *TaskService) SetSearchIndexer(indexer SearchIndexer) {
	s.searchIndexer = indexer
}

// SetSizeEnforcement wires the optional SizeEnforcementConfig. When nil or
// when the config does not list "task" in SizeRequiredFor, CreateTask accepts
// nil Size silently. Mirrors SetTagService.
func (s *TaskService) SetSizeEnforcement(cfg SizeEnforcementConfig) {
	s.sizeCfg = cfg
}

// SetFeatureService sets the feature service for write-through progress recalculation.
// When set, every status-mutating operation on a task triggers a progress recalculation
// on the parent feature. This is non-fatal: logs a warning on error.
// This is used by CLI global accessors to wire the optional feature service
// after initial construction via NewTaskService.
func (s *TaskService) SetFeatureService(featureService *FeatureService) {
	s.featureService = featureService
}

// SetAggregateMutationCoordinator wires the transactional aggregate-maintenance
// seam for progress-affecting task writes. The creator hook runs inside the
// task creation transaction, so parent cache failures roll back the new task.
func (s *TaskService) SetAggregateMutationCoordinator(coordinator *AggregateMutationCoordinator) {
	s.aggregateCoordinator = coordinator
	if s.creatorSvc != nil {
		s.creatorSvc.SetAfterCreateHook(func(ctx context.Context, tx *sql.Tx, task *models.Task) error {
			if coordinator == nil {
				return nil
			}
			return coordinator.RefreshFeatureAndEpic(ctx, tx, task.FeatureID, cascadeTrigger{
				triggerKey: task.Key, triggerKind: "creation", triggerType: models.EntityTypeTask, startLeg: cascadeLegFeature, featureID: task.FeatureID,
			})
		})
	}
}
