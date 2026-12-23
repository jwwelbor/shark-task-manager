package services

import (
	"context"
	"fmt"

	"github.com/jwwelbor/shark-task-manager/internal/config"
	"github.com/jwwelbor/shark-task-manager/internal/models"
	"github.com/jwwelbor/shark-task-manager/internal/repository"
	"github.com/jwwelbor/shark-task-manager/internal/workflow"
	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/trace"
)

// BugRepository defines the repository interface for bug operations.
type BugRepository interface {
	Create(ctx context.Context, bug *models.Bug) error
	GetByKey(ctx context.Context, key string) (*models.Bug, error)
	GetByID(ctx context.Context, id int64) (*models.Bug, error)
	Update(ctx context.Context, bug *models.Bug) error
	UpdateIfStatus(ctx context.Context, bug *models.Bug, expected models.BugStatus) (bool, error)
	Delete(ctx context.Context, id int64) error
	UpdateStatus(ctx context.Context, id int64, status models.BugStatus) error
	GetNextKey(ctx context.Context) (string, error)
	List(ctx context.Context, filters *repository.BugListFilters) ([]*models.Bug, error)
	CountByStatus(ctx context.Context) (map[string]int, error)
	CountBySeverity(ctx context.Context) (map[string]int, error)
}

// LinkValidatorEpicRepo defines the interface for validating epic links.
type LinkValidatorEpicRepo interface {
	GetByKey(ctx context.Context, key string) (*models.Epic, error)
}

// LinkValidatorFeatureRepo defines the interface for validating feature links.
type LinkValidatorFeatureRepo interface {
	GetByKey(ctx context.Context, key string) (*models.Feature, error)
}

// LinkValidatorTaskRepo defines the interface for validating task links.
type LinkValidatorTaskRepo interface {
	GetByKey(ctx context.Context, key string) (*models.Task, error)
}

// TagAttacher is the narrow interface that entity services depend on for
// tag-related operations. Satisfied by *TagService in production and by
// test mocks.
//
// The fourth method, ListTagsForEntity, is used by GetXxxWithTags wrappers
// (REQ-F-014, spec §2.5.3) so a single interface covers both the
// Create/Update attach path and the Get-with-tags query path.
type TagAttacher interface {
	EnforceRequired(ctx context.Context, entityType models.EntityType, names []string) error
	AttachMany(ctx context.Context, entityType models.EntityType, entityID int64, names []string) error
	DetachOne(ctx context.Context, entityType models.EntityType, entityID int64, name string) error

	// ListTagsForEntity returns the sorted normalized tag names attached to
	// (entityType, entityID). Returns an empty non-nil slice when no tags
	// are attached. Used by GetXxxWithTags (spec §2.5.3, REQ-F-014).
	ListTagsForEntity(ctx context.Context, entityType models.EntityType, entityID int64) ([]string, error)
}

// Compile-time check: *TagService must satisfy TagAttacher (AC-T2).
var _ TagAttacher = (*TagService)(nil)

// BugService provides business logic for bug operations.
type BugService struct {
	repo          BugRepository
	workflowSvc   *workflow.Service
	entitySvc     *EntityService
	entityRepo    EntityRepository
	epicRepo      LinkValidatorEpicRepo
	featureRepo   LinkValidatorFeatureRepo
	taskRepo      LinkValidatorTaskRepo
	projectRoot   string
	docSvc        *EntityDocumentService // shared document operations; built by SetWritableDocRepo
	searchIndexer SearchIndexer
	// tagSvc is optional — nil disables tag integration.
	// TagQuerier extends TagAttacher with EntityIDsByTags for list filtering (F05).
	tagSvc TagQuerier

	// sizeCfg is optional — nil disables size enforcement on create.
	sizeCfg SizeEnforcementConfig
}

// SetSizeEnforcement wires the optional SizeEnforcementConfig. When nil or
// when the config does not list "bug" in SizeRequiredFor, CreateBug accepts
// nil Size silently.
func (s *BugService) SetSizeEnforcement(cfg SizeEnforcementConfig) {
	s.sizeCfg = cfg
}

// SetSearchIndexer wires the optional search indexer used after bug writes.
func (s *BugService) SetSearchIndexer(indexer SearchIndexer) {
	s.searchIndexer = indexer
}

// NewBugService creates a BugService. tagSvc is optional (pass nil to
// disable tag integration). Panics if repo or entitySvc is nil.
func NewBugService(
	repo BugRepository,
	entitySvc *EntityService,
	entityRepo EntityRepository,
	epicRepo LinkValidatorEpicRepo,
	featureRepo LinkValidatorFeatureRepo,
	taskRepo LinkValidatorTaskRepo,
	projectRoot string,
	tagSvc TagQuerier,
) *BugService {
	requireNonNil(repo, "BugService requires a non-nil BugRepository")
	requireNonNil(entitySvc, "BugService requires a non-nil EntityService")
	return &BugService{
		repo:        repo,
		workflowSvc: entitySvc.GetWorkflowService().ForLevel(workflow.LevelBug),
		entitySvc:   entitySvc.ForLevel(workflow.LevelBug),
		entityRepo:  entityRepo,
		epicRepo:    epicRepo,
		featureRepo: featureRepo,
		taskRepo:    taskRepo,
		projectRoot: projectRoot,
		tagSvc:      tagSvc,
	}
}

func (s *BugService) attachTagsAndIndex(ctx context.Context, bugID int64, tags []string) error {
	if err := attachTagsIfAny(ctx, s.tagSvc, models.EntityTypeBug, bugID, tags); err != nil {
		return err
	}
	return indexEntityIfConfigured(ctx, s.searchIndexer, models.EntityTypeBug, bugID)
}

// GetBug retrieves a bug by its key.
func (s *BugService) GetBug(ctx context.Context, key string) (*models.Bug, error) {
	bug, err := s.repo.GetByKey(ctx, key)
	if err != nil {
		return nil, fmt.Errorf("failed to get bug %s: %w", key, err)
	}
	return bug, nil
}

// GetBugWithTags returns the bug and the sorted list of tag names attached to
// it. When tagSvc is nil the tags slice is nil (graceful degradation —
// consistent with F04 REQ-F-018). When ListTagsForEntity fails the method
// returns (nil, nil, wrappedErr) per AC-T3.
func (s *BugService) GetBugWithTags(ctx context.Context, key string) (*models.Bug, []string, error) {
	ctx, span := otel.Tracer("shark/services/bug").Start(ctx, "BugService.GetBugWithTags",
		trace.WithAttributes(attribute.String("bug.key", key)),
	)
	defer span.End()

	bug, err := s.GetBug(ctx, key)
	if err != nil {
		return nil, nil, err
	}
	if s.tagSvc == nil {
		return bug, nil, nil
	}
	names, err := s.tagSvc.ListTagsForEntity(ctx, models.EntityTypeBug, bug.ID)
	if err != nil {
		return nil, nil, recordSpanError(span, fmt.Errorf("load tags for bug %s: %w", key, err))
	}
	return bug, names, nil
}

// ListBugs retrieves bugs with optional filters.
func (s *BugService) ListBugs(ctx context.Context, filters BugFilters) ([]*models.Bug, error) {
	taggedIDSet, empty, err := s.resolveBugTagFilter(ctx, filters.Tags)
	if err != nil {
		return nil, err
	}
	if empty {
		return []*models.Bug{}, nil
	}

	repoFilters := &repository.BugListFilters{
		Status:           filters.Status,
		Severity:         filters.Severity,
		LinkedEntityKey:  filters.LinkedEntityKey,
		IncludeTerminal:  filters.ShowAll,
		TerminalStatuses: s.workflowSvc.GetTerminalStatuses(),
	}

	bugs, err := s.repo.List(ctx, repoFilters)
	if err != nil {
		return nil, fmt.Errorf("failed to list bugs: %w", err)
	}
	return filterByTagIDs(bugs, taggedIDSet, func(b *models.Bug) int64 { return b.ID }), nil
}

func (s *BugService) resolveBugTagFilter(ctx context.Context, tags []string) (map[int64]struct{}, bool, error) {
	if len(tags) == 0 {
		return nil, false, nil
	}
	if s.tagSvc == nil {
		return nil, false, &TagFilterUnavailableError{}
	}
	ids, err := s.tagSvc.EntityIDsByTags(ctx, models.EntityTypeBug, tags, TagQueryOpAnd)
	if err != nil {
		return nil, false, err
	}
	if len(ids) == 0 {
		return nil, true, nil
	}
	set := make(map[int64]struct{}, len(ids))
	for _, id := range ids {
		set[id] = struct{}{}
	}
	return set, false, nil
}

// validateLinkedEntity validates that a linked entity exists.
func (s *BugService) validateLinkedEntity(ctx context.Context, entityType, entityKey string) error {
	switch entityType {
	case "epic":
		return s.validateLinkedEpic(ctx, entityKey)
	case "feature":
		return s.validateLinkedFeature(ctx, entityKey)
	case "task":
		return s.validateLinkedTask(ctx, entityKey)
	default:
		return fmt.Errorf("invalid linked entity type %q: must be epic, feature, or task", entityType)
	}
}

func (s *BugService) validateLinkedEpic(ctx context.Context, entityKey string) error {
	if s.epicRepo == nil {
		return fmt.Errorf("epic repository not available for link validation")
	}
	if _, err := s.epicRepo.GetByKey(ctx, entityKey); err != nil {
		return fmt.Errorf("epic %q not found: %w", entityKey, err)
	}
	return nil
}

func (s *BugService) validateLinkedFeature(ctx context.Context, entityKey string) error {
	if s.featureRepo == nil {
		return fmt.Errorf("feature repository not available for link validation")
	}
	if _, err := s.featureRepo.GetByKey(ctx, entityKey); err != nil {
		return fmt.Errorf("feature %q not found: %w", entityKey, err)
	}
	return nil
}

func (s *BugService) validateLinkedTask(ctx context.Context, entityKey string) error {
	if s.taskRepo == nil {
		return fmt.Errorf("task repository not available for link validation")
	}
	if _, err := s.taskRepo.GetByKey(ctx, entityKey); err != nil {
		return fmt.Errorf("task %q not found: %w", entityKey, err)
	}
	return nil
}

// SetWritableDocRepo sets the writable document repository on the service.
// This enables LinkDocument, UnlinkDocument, and ListRelatedDocumentsByKey operations on bugs.
func (s *BugService) SetWritableDocRepo(writableRepo EntityDocumentRepository, linkRepo EntityDocumentLinkRepository, projectRoot string) {
	s.docSvc = NewEntityDocumentService(
		writableRepo,
		linkRepo,
		EntityLookupFnFromRepo(s.entityRepo),
		projectRoot,
	)
}

// LinkDocument links a document to a bug identified by key.
// Delegates to the shared EntityDocumentService.
func (s *BugService) LinkDocument(ctx context.Context, bugKey, docTitle, docPath string) error {
	if s.docSvc == nil {
		return fmt.Errorf("writable document repository not configured")
	}
	_, err := s.docSvc.LinkDocumentByKey(ctx, bugKey, docTitle, docPath)
	return err
}

// UnlinkDocument removes a document link from a bug by document title.
// Delegates to the shared EntityDocumentService.
func (s *BugService) UnlinkDocument(ctx context.Context, bugKey, docTitle string) error {
	if s.docSvc == nil {
		return fmt.Errorf("writable document repository not configured")
	}
	return s.docSvc.UnlinkDocumentByKey(ctx, bugKey, docTitle)
}

// ListRelatedDocumentsByKey returns all documents linked to a bug identified by key.
// Delegates to the shared EntityDocumentService.
func (s *BugService) ListRelatedDocumentsByKey(ctx context.Context, bugKey string) ([]*models.Document, error) {
	if s.docSvc == nil {
		return []*models.Document{}, nil
	}
	return s.docSvc.ListDocumentsByKey(ctx, bugKey)
}

// makeResolveActionFn returns a ResolveActionFn callback that generates
// Bug-specific placeholders for orchestrator action resolution.
func (s *BugService) makeResolveActionFn() ResolveActionFn {
	return func(entity models.Entity, status string) *config.PopulatedAction {
		bug, ok := entity.(*models.Bug)
		if !ok {
			return nil
		}
		placeholders := config.BugPlaceholders(bug)
		// Fresh transition context: suppress RESUME CONTEXT preamble in templates.
		// is_resume="true" is reserved for shark get (GetOrchestratorAction).
		placeholders["is_resume"] = "false"
		return s.entitySvc.ResolveActionForStatus(status, placeholders)
	}
}

// GetOrchestratorAction returns the orchestrator action for the bug's current status.
// Used by shark get — entity is already in this status, so RESUME CONTEXT preamble is shown.
func (s *BugService) GetOrchestratorAction(bug *models.Bug) *config.PopulatedAction {
	placeholders := config.BugPlaceholders(bug)
	placeholders["is_resume"] = "true"
	return s.entitySvc.ResolveActionForStatus(string(bug.Status), placeholders)
}
