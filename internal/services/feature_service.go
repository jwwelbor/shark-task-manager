package services

import (
	"context"
	"database/sql"
	"errors"
	"fmt"

	"github.com/jwwelbor/shark-task-manager/internal/config"
	"github.com/jwwelbor/shark-task-manager/internal/integration"
	"github.com/jwwelbor/shark-task-manager/internal/models"
	"github.com/jwwelbor/shark-task-manager/internal/repository"
	"github.com/jwwelbor/shark-task-manager/internal/workflow"
	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/trace"
)

var ErrInvalidFeatureCustomKey = errors.New("invalid feature custom key")

// FeatureRepository defines the repository interface needed by FeatureService.
// This interface is satisfied by *repository.FeatureRepository.
type FeatureRepository interface {
	GetByKey(ctx context.Context, key string) (*models.Feature, error)
	GetByID(ctx context.Context, id int64) (*models.Feature, error)
	Create(ctx context.Context, feature *models.Feature) error
	Update(ctx context.Context, feature *models.Feature) error
	// UpdateNoResequence updates a feature without cascading execution_order
	// changes to siblings. Used to preserve intentional duplicate-order
	// groups (parallel work). Wired from `--parallel` on `shark feature update`.
	UpdateNoResequence(ctx context.Context, feature *models.Feature) error
	Delete(ctx context.Context, id int64) error
	List(ctx context.Context) ([]*models.Feature, error)
	ListByEpic(ctx context.Context, epicID int64) ([]*models.Feature, error)
	ListByEpicAndStatus(ctx context.Context, epicID int64, status models.FeatureStatus) ([]*models.Feature, error)
	GetByFilePath(ctx context.Context, filePath string) (*models.Feature, error)
	UpdateFilePath(ctx context.Context, featureKey string, newFilePath *string) error
	UpdateKey(ctx context.Context, oldKey string, newKey string) error
	GetTaskStatusBreakdown(ctx context.Context, featureID int64) (map[models.TaskStatus]int, error)
	GetTaskCount(ctx context.Context, featureID int64) (int, error)
	SetStatusOverride(ctx context.Context, featureID int64, override bool) error
	UpdateStatus(ctx context.Context, featureID int64, status models.FeatureStatus) error
	UpdateStatusIfNotOverridden(ctx context.Context, featureID int64, newStatus models.FeatureStatus) (bool, error)
	CascadeStatusToTasks(ctx context.Context, featureID int64, targetTaskStatus models.TaskStatus) error
	GetFeatureDisplayDataRaw(ctx context.Context, featureID int64) (*repository.FeatureDisplayDataRaw, error)
}

// FeatureEpicLookup defines the minimal epic repository interface needed by FeatureService
// when creating features (to look up the parent epic by key) and auto-reopening epics.
type FeatureEpicLookup interface {
	GetByKey(ctx context.Context, key string) (*models.Epic, error)
	GetByFilePath(ctx context.Context, filePath string) (*models.Epic, error)
	UpdateFilePath(ctx context.Context, epicKey string, newFilePath *string) error
	List(ctx context.Context, status *models.EpicStatus) ([]*models.Epic, error)
	Update(ctx context.Context, epic *models.Epic) error
}

// FeatureTaskCounter defines the task counting interface needed by FeatureService
// to count child tasks for backward transition warnings and feature completion.
type FeatureTaskCounter interface {
	ListByFeature(ctx context.Context, featureID int64) ([]*models.Task, error)
	UpdateStatusForced(ctx context.Context, taskID int64, newStatus models.TaskStatus, agent *string, notes *string, rejectionReason *string, documentPath *string, force bool) error
	GetStatusBreakdownMapBatch(ctx context.Context, featureIDs []int64) (map[int64]map[models.TaskStatus]int, error)
	GetTaskCountsForFeatures(ctx context.Context, featureIDs []int64) (map[int64]int, error)
}

type featureAggregateTxRepository interface {
	BeginTx(ctx context.Context) (*sql.Tx, error)
	CreateWithTx(ctx context.Context, tx *sql.Tx, feature *models.Feature) error
	UpdateWithTx(ctx context.Context, tx *sql.Tx, feature *models.Feature, skipResequence bool) error
	DeleteWithTx(ctx context.Context, tx *sql.Tx, id int64) error
	UpdateStatusTx(ctx context.Context, tx *sql.Tx, id int64, status string, agent *string, notes *string) error
	UpdateStatusIfCurrentTx(ctx context.Context, tx *sql.Tx, featureID int64, expectedStatus models.FeatureStatus, newStatus models.FeatureStatus) (bool, error)
	UpdateStatusIfNotOverriddenWithTx(ctx context.Context, tx *sql.Tx, featureID int64, newStatus models.FeatureStatus) (bool, error)
	CascadeStatusToTasksWithTx(ctx context.Context, tx *sql.Tx, featureID int64, targetTaskStatus models.TaskStatus) error
}

// DocumentRepository defines the interface for accessing documents linked to entities.
// This is satisfied by implementations from the config or repository packages.
type DocumentRepository = config.DocumentRepository

// FeatureRelationshipRepository defines the interface for accessing feature relationships.
// This is satisfied by implementations from the config or repository packages.
type FeatureRelationshipRepository = config.FeatureRelationshipRepository

// FeatureWritableDocumentRepository defines the writable interface for document linking on features.
// This interface is satisfied by *repository.DocumentRepository.
// (FeatureWritableDocumentRepository removed -- replaced by EntityDocumentRepository + EntityDocumentLinkRepository)

// FeatureService provides business logic for feature operations.
type FeatureService struct {
	repo                 FeatureRepository
	entitySvc            *EntityService
	entityRepo           EntityRepository
	taskRepo             FeatureTaskCounter
	docRepo              DocumentRepository
	relRepo              FeatureRelationshipRepository
	epicLookupRepo       FeatureEpicLookup
	docSvc               *EntityDocumentService // shared document operations; built by SetWritableDocRepo
	progressService      *FeatureProgressService
	enrichRepo           config.TemplateEnrichmentRepository
	entityHistoryRepo    EntityHistoryRecorder // optional: records to entity_history table
	tracer               trace.Tracer          // optional; defaults to otel.Tracer("shark/services/feature") if nil
	searchIndexer        SearchIndexer
	aggregateCoordinator *AggregateMutationCoordinator

	// tagSvc is optional — nil disables tag integration.
	// TagQuerier extends TagAttacher with EntityIDsByTags for list filtering (F05).
	tagSvc TagQuerier

	// sizeCfg is optional — nil disables size enforcement on create.
	sizeCfg SizeEnforcementConfig

	// Cascade reopen dependencies (all optional; cascade fires only when all are non-nil).
	cascadeDB          txBeginner
	cascadeEpicRepo    CascadeEpicRepo
	cascadeHistQuerier ParentReopenHistoryQuerier
	cascadeHistTx      EntityHistoryTxRecorder

	// integrationNoteRecorder is optional — nil disables both RegisterRun's
	// first-head registration note and the durable failure-visibility note
	// recordIntegrationEventForTerminalTransition writes on a genuine
	// integration-capture persistence failure (T-E34-F08-008 UAT rework).
	integrationNoteRecorder integration.NoteRecorder
}

// NewFeatureService creates a new FeatureService.
// The workflow service is automatically scoped to the feature level.
// taskRepo, epicLookupRepo can be nil for graceful degradation.
// Rejection note creation is handled by EntityService (via SetNoteRepo).
//
// Panics:
//   - If repo is nil (required dependency)
//   - If entitySvc is nil (required dependency)
func NewFeatureService(repo FeatureRepository, entitySvc *EntityService, entityRepo EntityRepository, taskRepo FeatureTaskCounter, epicLookupRepo FeatureEpicLookup) *FeatureService {
	requireNonNil(repo, "FeatureService requires a non-nil FeatureRepository")
	requireNonNil(entitySvc, "FeatureService requires a non-nil EntityService")
	requireNonNil(entityRepo, "FeatureService requires a non-nil EntityRepository")
	return &FeatureService{
		repo:           repo,
		entitySvc:      entitySvc.ForLevel(workflow.LevelFeature),
		entityRepo:     entityRepo,
		taskRepo:       taskRepo,
		docRepo:        nil,
		relRepo:        nil,
		epicLookupRepo: epicLookupRepo,
	}
}

// SetReviewReworkQuestionBlocker wires the transaction-bound Question gate
// used by structured review kickbacks.
func (s *FeatureService) SetReviewReworkQuestionBlocker(blocker ReviewReworkQuestionBlocker) {
	s.entitySvc.SetReviewReworkQuestionBlocker(blocker)
}

// SetTracer sets the OpenTelemetry tracer for the service.
// When nil, getTracer falls back to the OTel global tracer (noop until provider is wired).
func (s *FeatureService) SetTracer(t trace.Tracer) {
	s.tracer = t
}

// getTracer returns the configured tracer or falls back to the OTel global tracer.
func (s *FeatureService) getTracer() trace.Tracer {
	if s.tracer != nil {
		return s.tracer
	}
	return otel.Tracer("shark/services/feature")
}

// SetDocRepo sets the read-only document repository on the service.
// This enables GetRelatedDocuments and document listing operations on features.
func (s *FeatureService) SetDocRepo(docRepo DocumentRepository) {
	s.docRepo = docRepo
}

// SetRelRepo sets the feature relationship repository on the service.
// This enables related feature lookups.
func (s *FeatureService) SetRelRepo(relRepo FeatureRelationshipRepository) {
	s.relRepo = relRepo
}

// SetEnrichRepo sets the template enrichment repository on the service.
// This enables enrichment data population for template rendering.
func (s *FeatureService) SetEnrichRepo(enrichRepo config.TemplateEnrichmentRepository) {
	s.enrichRepo = enrichRepo
}

// SetEntityHistoryRepo sets the entity history recorder for audit trail recording.
// When set, auto-reopen operations will create entity_history records.
// The *repository.EntityHistoryRepository satisfies EntityHistoryRecorder directly.
func (s *FeatureService) SetEntityHistoryRepo(repo EntityHistoryRecorder) {
	s.entityHistoryRepo = repo
}

// SetTagService wires the optional TagQuerier dependency. When nil, tag
// hooks in CreateFeature, UpdateFeature, and ListFeatures are skipped silently.
// TagQuerier extends TagAttacher with EntityIDsByTags for list filtering (F05).
func (s *FeatureService) SetTagService(tagSvc TagQuerier) {
	s.tagSvc = tagSvc
}

// SetSearchIndexer wires the optional search indexer used after feature writes.
func (s *FeatureService) SetSearchIndexer(indexer SearchIndexer) {
	s.searchIndexer = indexer
}

// SetAggregateMutationCoordinator wires the transactional parent epic rollup
// used for feature membership mutations.
func (s *FeatureService) SetAggregateMutationCoordinator(coordinator *AggregateMutationCoordinator) {
	s.aggregateCoordinator = coordinator
}

// SetSizeEnforcement wires the optional SizeEnforcementConfig. When nil or
// when the config does not list "feature" in SizeRequiredFor, CreateFeature
// accepts nil Size silently.
func (s *FeatureService) SetSizeEnforcement(cfg SizeEnforcementConfig) {
	s.sizeCfg = cfg
}

// SetCascadeDeps wires the optional cascade reopen dependencies for FeatureService.
// All four parameters must be non-nil for the cascade to fire; any nil value
// disables the cascade silently (graceful degradation per AC-T5).
// Note: FeatureService does not need a CascadeFeatureRepo because the cascade from
// a feature transition starts directly at the epic leg.
func (s *FeatureService) SetCascadeDeps(db txBeginner, er CascadeEpicRepo, hq ParentReopenHistoryQuerier, ht EntityHistoryTxRecorder) {
	s.cascadeDB = db
	s.cascadeEpicRepo = er
	s.cascadeHistQuerier = hq
	s.cascadeHistTx = ht
}

// cascadeEnabled returns true iff all four cascade dependencies are non-nil.
func (s *FeatureService) cascadeEnabled() bool {
	return s.cascadeDB != nil && s.cascadeEpicRepo != nil && s.cascadeHistQuerier != nil && s.cascadeHistTx != nil
}

// SetIntegrationNoteRecorder wires the note recorder
// recordIntegrationEventForTerminalTransition uses for RegisterRun's
// first-head registration note and, on a genuine integration-capture
// persistence failure, a durable `review-finding` note on the epic
// (T-E34-F08-008 UAT rework, Finding 2: a swallowed failure must be
// surfaced, not merely logged). Normally *services.NoteService, which
// satisfies integration.NoteRecorder structurally. Optional: nil disables
// RegisterRun's first-head call and the failure-visibility note;
// RecordEvent/UpdateCandidate wiring is unaffected.
func (s *FeatureService) SetIntegrationNoteRecorder(recorder integration.NoteRecorder) {
	s.integrationNoteRecorder = recorder
}

// cascadeDepsBundle packages the cascade dependencies into the cascadeDeps struct.
// The featureCascadeReadAdapter satisfies CascadeFeatureRepo for the feature+epic path
// (cascadeLegFeature), which still needs to look up the feature to get feature.EpicID.
// For the epic-only path (cascadeLegEpic + epicID != 0), the cascade skips featureRepo
// entirely, so the adapter is never called — it exists only to satisfy the interface.
func (s *FeatureService) cascadeDepsBundle() cascadeDeps {
	return cascadeDeps{
		db:             s.cascadeDB,
		featureRepo:    &featureCascadeReadAdapter{repo: s.repo},
		epicRepo:       s.cascadeEpicRepo,
		historyQuerier: s.cascadeHistQuerier,
		historyTx:      s.cascadeHistTx,
		workflowSvc:    &workflowProviderAdapter{svc: s.entitySvc.GetWorkflowService()},
	}
}

// SetWritableDocRepo sets the writable document repository on the service.
// This enables LinkDocument and UnlinkDocument operations on features.
func (s *FeatureService) SetWritableDocRepo(writableRepo EntityDocumentRepository, linkRepo EntityDocumentLinkRepository, projectRoot string) {
	s.docSvc = NewEntityDocumentService(
		writableRepo,
		linkRepo,
		EntityLookupFnFromRepo(s.entityRepo),
		projectRoot,
	)
}

// SetProgressService sets the progress sub-service on the feature service.
// When nil, progress methods fall back to lazy initialization using the stored repos.
func (s *FeatureService) SetProgressService(progressService *FeatureProgressService) {
	s.progressService = progressService
}

// getProgressService returns the configured progress sub-service, or lazily creates
// one from the stored repository fields if none has been set.
func (s *FeatureService) getProgressService() *FeatureProgressService {
	if s.progressService != nil {
		return s.progressService
	}
	// Lazy initialization: build from stored repositories.
	// workflowSvc is passed unscoped; FeatureProgressService uses ForLevel(LevelTask) internally.
	return NewFeatureProgressService(s.repo, s.taskRepo, s.entitySvc.GetWorkflowService())
}

// LinkDocument creates or retrieves a document by its title and file path, then links it to a feature.
// Delegates to the shared EntityDocumentService.
func (s *FeatureService) LinkDocument(ctx context.Context, featureKey, docTitle, docPath string) error {
	if s.docSvc == nil {
		return fmt.Errorf("writable document repository not configured")
	}
	_, err := s.docSvc.LinkDocumentByKey(ctx, featureKey, docTitle, docPath)
	return err
}

// UnlinkDocument removes a document link from a feature by document title.
// Delegates to the shared EntityDocumentService.
func (s *FeatureService) UnlinkDocument(ctx context.Context, featureKey, docTitle string) error {
	if s.docSvc == nil {
		return fmt.Errorf("writable document repository not configured")
	}
	resolvedKey := featureKey
	if resolver, ok := s.repo.(interface {
		ResolveDocumentUnlinkKey(context.Context, string) (*models.Feature, error)
	}); ok {
		feature, err := resolver.ResolveDocumentUnlinkKey(ctx, featureKey)
		if err != nil {
			return fmt.Errorf("resolve feature for document unlink: %w", err)
		}
		return s.docSvc.UnlinkDocumentByEntity(ctx, feature, docTitle)
	}
	return s.docSvc.UnlinkDocumentByKey(ctx, resolvedKey, docTitle)
}

// TransitionStatus validates and performs a status transition on a feature.
//
// Parameters:
//   - ctx: context
//   - featureKey: the feature key (e.g., "E16-F01")
//   - targetStatus: the desired new status
//   - opts: transition options (force, reason, etc.)
//
// Returns:
//   - *TransitionResult: details of the transition
//   - error: validation or database errors
func (s *FeatureService) TransitionStatus(ctx context.Context, featureKey string, targetStatus string, opts TransitionOptions) (*TransitionResult, error) {
	return s.transitionStatus(ctx, featureKey, targetStatus, opts, nil)
}
