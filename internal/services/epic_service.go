package services

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"log/slog"

	"github.com/jwwelbor/shark-task-manager/internal/config"
	"github.com/jwwelbor/shark-task-manager/internal/models"
	"github.com/jwwelbor/shark-task-manager/internal/repository"
	"github.com/jwwelbor/shark-task-manager/internal/workflow"
	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/trace"
)

// EpicRepository defines the repository interface needed by EpicService.
// This interface is satisfied by *repository.EpicRepository.
type EpicRepository interface {
	GetByKey(ctx context.Context, key string) (*models.Epic, error)
	GetByID(ctx context.Context, id int64) (*models.Epic, error)
	Create(ctx context.Context, epic *models.Epic) error
	Update(ctx context.Context, epic *models.Epic) error
	Delete(ctx context.Context, id int64) error
	List(ctx context.Context, status *models.EpicStatus) ([]*models.Epic, error)
	GetByFilePath(ctx context.Context, filePath string) (*models.Epic, error)
	UpdateFilePath(ctx context.Context, epicKey string, newFilePath *string) error
	UpdateKey(ctx context.Context, oldKey string, newKey string) error
	GetFeatureProgressDataByEpic(ctx context.Context, epicID int64) ([]repository.FeatureProgressData, error)
	GetFeatureStatusBreakdown(ctx context.Context, epicID int64) (map[models.FeatureStatus]int, error)
	GetFeatureStatusBreakdownByKey(ctx context.Context, epicKey string) (map[models.FeatureStatus]int, error)
	GetFeatureStatusRollup(ctx context.Context, epicID int64) (map[string]int, error)
	GetTaskStatusRollup(ctx context.Context, epicID int64) (map[string]int, error)
	UpdateStatus(ctx context.Context, epicID int64, status models.EpicStatus) error
	CascadeStatusToFeaturesAndTasks(ctx context.Context, epicID int64, targetFeatureStatus models.FeatureStatus, targetTaskStatus models.TaskStatus) error
	// CascadeStatusToFeaturesAndTasksWithTx performs the cascade within a caller-provided
	// transaction. Services use this to own the transaction boundary (Standard 8).
	CascadeStatusToFeaturesAndTasksWithTx(ctx context.Context, tx *sql.Tx, epicID int64, targetFeatureStatus models.FeatureStatus, targetTaskStatus models.TaskStatus) error
	// BeginTx starts a new database transaction for use by the service layer.
	// Services own transaction boundaries per Standard 8.
	BeginTx(ctx context.Context) (*sql.Tx, error)
	GetEpicDisplayDataRaw(ctx context.Context, epicID int64) (*repository.EpicDisplayDataRaw, error)
}

var ErrInvalidEpicCustomKey = errors.New("invalid epic custom key")

// EpicTaskLister defines the task repository interface needed by EpicService
// for querying blocked tasks across an epic and completing all tasks in an epic.
type EpicTaskLister interface {
	ListBlockedTasksByEpic(ctx context.Context, epicKey string, blockedStatuses []string) ([]*models.Task, error)
	ListByFeature(ctx context.Context, featureID int64) ([]*models.Task, error)
	UpdateStatusForced(ctx context.Context, taskID int64, newStatus models.TaskStatus, agent *string, notes *string, rejectionReason *string, documentPath *string, force bool) error
	GetStatusBreakdownMapBatch(ctx context.Context, featureIDs []int64) (map[int64]map[models.TaskStatus]int, error)
	GetTaskCountsForFeatures(ctx context.Context, featureIDs []int64) (map[int64]int, error)
}

// EpicWritableDocumentRepository defines the writable interface for document linking on epics.
// This interface is satisfied by *repository.DocumentRepository.
// (EpicWritableDocumentRepository removed -- replaced by EntityDocumentRepository + EntityDocumentLinkRepository)

// EpicFeatureCounter defines the feature counting interface needed by EpicService
// to count child features for backward transition warnings and epic completion.
type EpicFeatureCounter interface {
	ListByEpic(ctx context.Context, epicID int64) ([]*models.Feature, error)
	GetByID(ctx context.Context, id int64) (*models.Feature, error)
	Update(ctx context.Context, feature *models.Feature) error
	GetTaskStatusBreakdown(ctx context.Context, featureID int64) (map[models.TaskStatus]int, error)
}

// epicStatusTxRepository is the optional transactional status-write seam used
// by forced completion when aggregate coordination is wired.
type epicStatusTxRepository interface {
	UpdateStatusTx(ctx context.Context, tx *sql.Tx, id int64, status string, agent *string, notes *string) error
}

// EpicService provides business logic for epic operations.
type EpicService struct {
	repo                 EpicRepository
	entitySvc            *EntityService
	entityRepo           EntityRepository
	featureRepo          EpicFeatureCounter
	taskRepo             EpicTaskLister
	docRepo              config.DocumentRepository
	relRepo              config.EpicRelationshipRepository
	docSvc               *EntityDocumentService // shared document operations; built by SetWritableDocRepo
	analyticsService     *EpicAnalyticsService  // optional; lazy-initialized if nil
	enrichRepo           config.TemplateEnrichmentRepository
	tracer               trace.Tracer // optional; defaults to otel.Tracer("shark/services/epic") if nil
	searchIndexer        SearchIndexer
	aggregateCoordinator *AggregateMutationCoordinator
	blockedTaskStatuses  []string
	baseCommit           *epicBaseCommit // optional; nil disables base_commit stamping/fallback

	// tagSvc is optional — nil disables tag integration.
	// TagQuerier extends TagAttacher with EntityIDsByTags for list filtering (F05).
	tagSvc TagQuerier

	// sizeCfg is optional — nil disables size enforcement on create.
	sizeCfg SizeEnforcementConfig
}

// NewEpicService creates a new EpicService.
// The entitySvc provides shared transition logic; it is automatically scoped to epic level.
// featureRepo and taskRepo can be nil for graceful degradation.
// Rejection note creation is handled by EntityService (via SetNoteRepo).
//
// Panics:
//   - If repo is nil (required dependency)
//   - If entitySvc is nil (required dependency)
func NewEpicService(repo EpicRepository, entitySvc *EntityService, entityRepo EntityRepository, featureRepo EpicFeatureCounter, taskRepo EpicTaskLister) *EpicService {
	requireNonNil(repo, "EpicService requires a non-nil EpicRepository")
	requireNonNil(entitySvc, "EpicService requires a non-nil EntityService")
	requireNonNil(entityRepo, "EpicService requires a non-nil EntityRepository")
	return &EpicService{
		repo:        repo,
		entitySvc:   entitySvc.ForLevel(workflow.LevelEpic),
		entityRepo:  entityRepo,
		featureRepo: featureRepo,
		taskRepo:    taskRepo,
		docRepo:     nil,
		relRepo:     nil,
	}
}

// SetTracer sets the OpenTelemetry tracer for the service.
// When nil, getTracer falls back to the OTel global tracer (noop until provider is wired).
func (s *EpicService) SetTracer(t trace.Tracer) {
	s.tracer = t
}

// SetAggregateMutationCoordinator wires transactional aggregate maintenance
// for force completion. It is optional to preserve service test doubles.
func (s *EpicService) SetAggregateMutationCoordinator(coordinator *AggregateMutationCoordinator) {
	s.aggregateCoordinator = coordinator
}

// getTracer returns the configured tracer or falls back to the OTel global tracer.
func (s *EpicService) getTracer() trace.Tracer {
	if s.tracer != nil {
		return s.tracer
	}
	return otel.Tracer("shark/services/epic")
}

// SetRelRepo sets the epic relationship repository on the service.
// This enables related epic lookups.
func (s *EpicService) SetRelRepo(relRepo config.EpicRelationshipRepository) {
	s.relRepo = relRepo
}

// SetDocRepo sets the document repository on the service.
// This is used when the service is created via NewEpicService (which does not accept docRepo)
// but the caller needs document lookup functionality (e.g., GetRelatedDocuments).
func (s *EpicService) SetDocRepo(docRepo config.DocumentRepository) {
	s.docRepo = docRepo
}

// SetEnrichRepo sets the template enrichment repository on the service.
// This enables enrichment data population for template rendering.
func (s *EpicService) SetEnrichRepo(enrichRepo config.TemplateEnrichmentRepository) {
	s.enrichRepo = enrichRepo
}

// SetWritableDocRepo sets the writable document repository on the service.
// This enables LinkDocument and UnlinkDocument operations on epics.
// The *repository.DocumentRepository type satisfies the EpicWritableDocumentRepository interface.
func (s *EpicService) SetWritableDocRepo(writableRepo EntityDocumentRepository, linkRepo EntityDocumentLinkRepository, projectRoot string) {
	s.docSvc = NewEntityDocumentService(
		writableRepo,
		linkRepo,
		EntityLookupFnFromRepo(s.entityRepo),
		projectRoot,
	)
}

// SetAnalyticsService sets the analytics sub-service on EpicService.
// When set, analytics methods (CalculateProgress, GetProgress, GetFeatureRollup,
// GetTaskStatusRollup, GetImpediments, GetBlockedTasks, GetHealth, GetEpicDisplayData)
// delegate to this service instead of being computed inline.
//
// If not set, a default EpicAnalyticsService is lazily created from s.repo and s.taskRepo
// on first analytics method call.
func (s *EpicService) SetAnalyticsService(svc *EpicAnalyticsService) {
	s.analyticsService = svc
}

// SetBlockedTaskStatuses supplies the task workflow's blocked-status vocabulary
// to lazy epic analytics queries.
func (s *EpicService) SetBlockedTaskStatuses(statuses []string) {
	s.blockedTaskStatuses = statuses
}

// SetTagService wires the optional TagQuerier dependency. When nil, tag
// hooks in CreateEpic, UpdateEpic, and ListEpics are skipped silently.
// TagQuerier extends TagAttacher with EntityIDsByTags for list filtering (F05).
func (s *EpicService) SetTagService(tagSvc TagQuerier) {
	s.tagSvc = tagSvc
}

// SetSearchIndexer wires the optional search indexer used after epic writes.
func (s *EpicService) SetSearchIndexer(indexer SearchIndexer) {
	s.searchIndexer = indexer
}

// SetSizeEnforcement wires the optional SizeEnforcementConfig. When nil or
// when the config does not list "epic" in SizeRequiredFor, CreateEpic accepts
// nil Size silently.
func (s *EpicService) SetSizeEnforcement(cfg SizeEnforcementConfig) {
	s.sizeCfg = cfg
}

// getAnalyticsService returns the analytics sub-service, creating one lazily if nil.
func (s *EpicService) getAnalyticsService() *EpicAnalyticsService {
	if s.analyticsService == nil {
		s.analyticsService = NewEpicAnalyticsService(s.repo, s.taskRepo, s.blockedTaskStatuses)
	}
	return s.analyticsService
}

// LinkDocument creates or retrieves a document by its title and file path, then links it to an epic.
// Delegates to the shared EntityDocumentService.
func (s *EpicService) LinkDocument(ctx context.Context, epicKey, docTitle, docPath string) error {
	if s.docSvc == nil {
		return fmt.Errorf("writable document repository not configured")
	}
	_, err := s.docSvc.LinkDocumentByKey(ctx, epicKey, docTitle, docPath)
	return err
}

// UnlinkDocument removes a document link from an epic by document title.
// Delegates to the shared EntityDocumentService.
func (s *EpicService) UnlinkDocument(ctx context.Context, epicKey, docTitle string) error {
	if s.docSvc == nil {
		return fmt.Errorf("writable document repository not configured")
	}
	return s.docSvc.UnlinkDocumentByKey(ctx, epicKey, docTitle)
}

// TransitionStatus validates and performs a status transition on an epic.
//
// Parameters:
//   - ctx: context
//   - epicKey: the epic key (e.g., "E16")
//   - targetStatus: the desired new status
//   - opts: transition options (force, reason, etc.)
//
// Returns:
//   - *TransitionResult: details of the transition
//   - error: validation or database errors
func (s *EpicService) TransitionStatus(ctx context.Context, epicKey string, targetStatus string, opts TransitionOptions) (*TransitionResult, error) {
	ctx, span := s.getTracer().Start(ctx, "EpicService.TransitionStatus",
		trace.WithAttributes(
			attribute.String("epic.key", epicKey),
			attribute.String("epic.target_status", targetStatus),
		),
	)
	defer span.End()

	// Delegate shared logic to EntityService
	result, err := s.entitySvc.TransitionStatus(
		ctx, s.entityRepo, models.EntityTypeEpic, epicKey, targetStatus, opts,
		DefaultTransitionFeatures(),
		s.makeResolveActionFn(ctx),
	)
	if err != nil {
		return nil, recordSpanError(span, err)
	}

	s.stampBaseCommitIfActive(ctx, result)

	// Post-hook: count child features
	if s.featureRepo != nil {
		features, listErr := s.featureRepo.ListByEpic(ctx, result.EntityID)
		if listErr == nil {
			result.ChildCount = len(features)
		}
	}
	if err := indexEntityIfConfigured(ctx, s.searchIndexer, models.EntityTypeEpic, result.EntityID); err != nil {
		return nil, recordSpanError(span, err)
	}

	return result, nil
}

// GetNextStatus returns the available transitions for the current status of an epic.
func (s *EpicService) GetNextStatus(ctx context.Context, epicKey string) (*NextStatusInfo, error) {
	return s.entitySvc.GetNextStatus(ctx, s.entityRepo, models.EntityTypeEpic, epicKey,
		s.makeResolveActionFn(ctx))
}

// ValidateStatus checks if a status is valid in the epic workflow.
func (s *EpicService) ValidateStatus(status string) error {
	return s.entitySvc.GetWorkflowService().ValidateStatus(status)
}

// makeResolveActionFn returns a ResolveActionFn that generates Epic-specific
// placeholders including enrichment data, related documents, and related epics.
func (s *EpicService) makeResolveActionFn(ctx context.Context) ResolveActionFn {
	return func(entity models.Entity, status string) *config.PopulatedAction {
		epic, ok := entity.(*models.Epic)
		if !ok {
			return nil
		}

		// Fetch enrichment data (optional, graceful degradation)
		var enrichment *config.TemplateEnrichmentData
		if s.enrichRepo != nil {
			data, err := s.enrichRepo.GetEpicEnrichment(ctx, epic.ID)
			if err != nil {
				slog.Warn("Failed to fetch enrichment data for epic", "epic", epic.Key, "error", err)
			} else {
				enrichment = data
			}
		}

		// Determine which placeholder function to use based on available repositories
		var placeholders map[string]string
		if s.docRepo != nil && s.relRepo != nil {
			placeholders = config.EpicPlaceholdersWithRelated(epic, s.docRepo, s.relRepo, ctx, enrichment)
		} else {
			placeholders = config.EpicPlaceholders(epic)
			config.ApplyEnrichmentData(enrichment, placeholders)
		}
		s.ApplyBaseCommitPlaceholder(ctx, epic, placeholders)

		// Fresh transition context: suppress RESUME CONTEXT preamble in templates.
		// is_resume="true" is reserved for shark get (display_service.go).
		placeholders["is_resume"] = "false"

		return s.entitySvc.ResolveActionForStatus(status, placeholders)
	}
}

// GetEpic retrieves an epic by key.
func (s *EpicService) GetEpic(ctx context.Context, key string) (*models.Epic, error) {
	ctx, span := s.getTracer().Start(ctx, "EpicService.GetEpic",
		trace.WithAttributes(attribute.String("epic.key", key)),
	)
	defer span.End()

	epic, err := s.repo.GetByKey(ctx, key)
	if err != nil {
		return nil, recordSpanError(span, fmt.Errorf("failed to get epic %s: %w", key, err))
	}
	if epic == nil {
		return nil, recordSpanError(span, fmt.Errorf("epic not found: %s", key))
	}
	return epic, nil
}

// GetEpicWithTags returns the epic and the sorted list of tag names attached to
// it. When tagSvc is nil the tags slice is nil (graceful degradation —
// consistent with F04 REQ-F-018). When ListTagsForEntity fails the method
// returns (nil, nil, wrappedErr) per AC-T3.
func (s *EpicService) GetEpicWithTags(ctx context.Context, key string) (*models.Epic, []string, error) {
	ctx, span := s.getTracer().Start(ctx, "EpicService.GetEpicWithTags",
		trace.WithAttributes(attribute.String("epic.key", key)),
	)
	defer span.End()

	epic, err := s.GetEpic(ctx, key)
	if err != nil {
		return nil, nil, err
	}
	if s.tagSvc == nil {
		return epic, nil, nil
	}
	names, err := s.tagSvc.ListTagsForEntity(ctx, models.EntityTypeEpic, epic.ID)
	if err != nil {
		return nil, nil, recordSpanError(span, fmt.Errorf("load tags for epic %s: %w", key, err))
	}
	return epic, names, nil
}

// ListEpics retrieves epics with optional filtering.
func (s *EpicService) ListEpics(ctx context.Context, filters EpicFilters) ([]*models.Epic, error) {
	ctx, span := s.getTracer().Start(ctx, "EpicService.ListEpics")
	defer span.End()

	// Block 1: pre-filter by tag IDs (E28-F05 §2.5.2).
	var taggedIDSet map[int64]struct{}
	if len(filters.Tags) > 0 {
		if s.tagSvc == nil {
			return nil, recordSpanError(span, &TagFilterUnavailableError{})
		}
		ids, err := s.tagSvc.EntityIDsByTags(ctx, models.EntityTypeEpic, filters.Tags, TagQueryOpAnd)
		if err != nil {
			return nil, recordSpanError(span, err)
		}
		if len(ids) == 0 {
			return []*models.Epic{}, nil // REQ-F-017 short-circuit
		}
		taggedIDSet = make(map[int64]struct{}, len(ids))
		for _, id := range ids {
			taggedIDSet[id] = struct{}{}
		}
	}

	var statusPtr *models.EpicStatus
	if filters.Status != "" {
		status := models.EpicStatus(filters.Status)
		statusPtr = &status
	}
	epics, err := s.repo.List(ctx, statusPtr)
	if err != nil {
		return nil, recordSpanError(span, fmt.Errorf("failed to list epics: %w", err))
	}

	// Block 2: post-filter in-memory (E28-F05 §2.5.2).
	epics = filterByTagIDs(epics, taggedIDSet, func(e *models.Epic) int64 { return e.ID })

	return epics, nil
}

// CalculateProgress computes epic progress from raw feature data.
// Delegates to EpicAnalyticsService (lazily initialized if not set via SetAnalyticsService).
func (s *EpicService) CalculateProgress(ctx context.Context, epicID int64) (float64, error) {
	return s.getAnalyticsService().CalculateProgress(ctx, epicID)
}

// GetProgress retrieves progress metrics for an epic.
// Delegates to EpicAnalyticsService (lazily initialized if not set via SetAnalyticsService).
func (s *EpicService) GetProgress(ctx context.Context, key string) (*EpicProgressInfo, error) {
	return s.getAnalyticsService().GetProgress(ctx, key)
}

// GetFeatureRollup aggregates feature statuses for an epic.
// Delegates to EpicAnalyticsService (lazily initialized if not set via SetAnalyticsService).
func (s *EpicService) GetFeatureRollup(ctx context.Context, key string) (*FeatureRollup, error) {
	return s.getAnalyticsService().GetFeatureRollup(ctx, key)
}

// GetTaskStatusRollup aggregates task statuses across all features in an epic.
// Delegates to EpicAnalyticsService (lazily initialized if not set via SetAnalyticsService).
func (s *EpicService) GetTaskStatusRollup(ctx context.Context, key string) (map[string]int, error) {
	return s.getAnalyticsService().GetTaskStatusRollup(ctx, key)
}

// GetImpediments returns blocked tasks that impede epic progress.
// Delegates to EpicAnalyticsService (lazily initialized if not set via SetAnalyticsService).
func (s *EpicService) GetImpediments(ctx context.Context, key string) ([]*Impediment, error) {
	return s.getAnalyticsService().GetImpediments(ctx, key)
}

// GetBlockedTasks returns the raw blocked tasks that impede epic progress.
// Delegates to EpicAnalyticsService (lazily initialized if not set via SetAnalyticsService).
func (s *EpicService) GetBlockedTasks(ctx context.Context, key string) ([]*models.Task, error) {
	return s.getAnalyticsService().GetBlockedTasks(ctx, key)
}

// GetHealth analyzes the health of an epic based on blocked tasks and feature status.
// Delegates to EpicAnalyticsService (lazily initialized if not set via SetAnalyticsService).
func (s *EpicService) GetHealth(ctx context.Context, key string) (*EpicHealthInfo, error) {
	return s.getAnalyticsService().GetHealth(ctx, key)
}

// GetEpicDisplayData fetches all data needed to display an epic in a single SQL query
// via the epic_display_data view.
// Delegates to EpicAnalyticsService (lazily initialized if not set via SetAnalyticsService).
func (s *EpicService) GetEpicDisplayData(ctx context.Context, epic *models.Epic, projectRoot string) (*EpicDisplayData, error) {
	return s.getAnalyticsService().GetEpicDisplayData(ctx, epic, projectRoot)
}
