// Package services provides the business logic layer for the shark task manager.
package services

import (
	"context"
	"fmt"
	"path/filepath"
	"sort"

	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/attribute"

	"github.com/jwwelbor/shark-task-manager/internal/config"
	"github.com/jwwelbor/shark-task-manager/internal/repository/entityhistory"
	"github.com/jwwelbor/shark-task-manager/internal/status"
	"github.com/jwwelbor/shark-task-manager/internal/workflow"
)

// ----- ViewerService -----

// ViewerService provides read-only dashboard aggregation for the viewer API.
// It composes existing repositories and the workflow service to expose
// seven dashboard-shaped aggregates.
//
// ViewerService has NO mutation methods (ADR-E27-003).
type ViewerService struct {
	epicRepo           ViewerEpicRepository
	featureRepo        ViewerFeatureRepository
	taskRepo           ViewerTaskRepository
	bugRepo            ViewerBugRepository
	changeCardRepo     ViewerChangeCardRepository
	historyRepo        ViewerEntityHistoryRepository
	entityDocRepo      ViewerEntityDocRepository         // optional; used by Hierarchy for linked docs
	noteRepo           ViewerEntityNoteRepository        // optional; used by Notes endpoint
	docByEntityRepo    ViewerEntityDocByEntityRepository // optional; used by RelatedDocs endpoint
	ideaRepo           ViewerIdeaRepository              // optional; used by Summary and Hierarchy
	bugListRepo        ViewerBugListRepository           // optional; used by Hierarchy for bug flat list
	changeCardListRepo ViewerChangeCardListRepository    // optional; used by Hierarchy for change card flat list
	techDebtRepo       ViewerTechDebtRepository          // optional; used by Summary and Hierarchy for tech-debt flat list
	questionRepo       ViewerQuestionRepository          // optional; used by generic key-based viewer reads
	tagSvc             TagReader                         // optional; used by Tags, Hierarchy, FeatureTasks (REQ-F-015)
	sprintSvc          ViewerSprintService               // optional; used by Sprint Overview and Plan
	sprintAnalyticsSvc ViewerSprintAnalyticsService      // optional; used by Sprint Report
	entityRelSvc       *EntityRelationshipService        // optional; retained for History/RelatedDocs lookups
	entityRegistry     *EntityRegistry                   // optional; retained for History/RelatedDocs lookups
	workflowSvc        *workflow.Service
	statusCalc         *status.CalculationService // optional; reserved for future use
	projectRoot        string
	browsableFolders   []config.BrowsableFolder
	authTokenFile      string
}

// NewViewerService constructs a ViewerService.
// All repository and workflow arguments except statusCalc, entityRelSvc, and entityRegistry
// are required and must be non-nil. entityRelSvc and entityRegistry are optional; when
// provided they are used for entity lookups in History and other endpoints. Relationship
// data in Hierarchy/FeatureTasks is now loaded via the viewer_task_relationships SQL view
// and no longer requires entityRelSvc or entityRegistry.
// Panics if any required dependency is nil (matching existing service constructors).
func NewViewerService(
	epicRepo ViewerEpicRepository,
	featureRepo ViewerFeatureRepository,
	taskRepo ViewerTaskRepository,
	bugRepo ViewerBugRepository,
	changeCardRepo ViewerChangeCardRepository,
	historyRepo ViewerEntityHistoryRepository,
	workflowSvc *workflow.Service,
	statusCalc *status.CalculationService,
	projectRoot string,
	entityRelSvc *EntityRelationshipService,
	entityRegistry *EntityRegistry,
) *ViewerService {
	requireNonNil(epicRepo, "ViewerService requires a non-nil EpicRepository")
	requireNonNil(featureRepo, "ViewerService requires a non-nil FeatureRepository")
	requireNonNil(taskRepo, "ViewerService requires a non-nil TaskRepository")
	requireNonNil(bugRepo, "ViewerService requires a non-nil BugRepository")
	requireNonNil(changeCardRepo, "ViewerService requires a non-nil ChangeCardRepository")
	requireNonNil(historyRepo, "ViewerService requires a non-nil EntityHistoryRepository")
	if workflowSvc == nil {
		panic("ViewerService requires a non-nil WorkflowService must not be nil")
	}
	return &ViewerService{
		epicRepo:       epicRepo,
		featureRepo:    featureRepo,
		taskRepo:       taskRepo,
		bugRepo:        bugRepo,
		changeCardRepo: changeCardRepo,
		historyRepo:    historyRepo,
		workflowSvc:    workflowSvc,
		statusCalc:     statusCalc,
		projectRoot:    projectRoot,
		entityRelSvc:   entityRelSvc,
		entityRegistry: entityRegistry,
	}
}

// WithEntityDocRepo wires the optional entity-document repository used by Hierarchy.
// Call after NewViewerService; safe to skip (docs section will be empty).
func (s *ViewerService) WithEntityDocRepo(r ViewerEntityDocRepository) {
	s.entityDocRepo = r
}

// WithNoteRepo wires the optional note repository; safe to skip (Notes returns empty slice when nil).
func (s *ViewerService) WithNoteRepo(r ViewerEntityNoteRepository) {
	s.noteRepo = r
}

// WithDocByEntityRepo wires the optional per-entity document repository; safe to skip (RelatedDocs returns empty slice when nil).
func (s *ViewerService) WithDocByEntityRepo(r ViewerEntityDocByEntityRepository) {
	s.docByEntityRepo = r
}

// WithIdeaRepo wires the optional idea repository used by Summary and Hierarchy.
// Call after NewViewerService; safe to skip (ideas fields omitted when nil).
func (s *ViewerService) WithIdeaRepo(r ViewerIdeaRepository) {
	s.ideaRepo = r
}

// WithBugListRepo wires the optional bug-list repository used by Hierarchy.
// Call after NewViewerService; safe to skip (bugs section omitted when nil).
func (s *ViewerService) WithBugListRepo(r ViewerBugListRepository) {
	s.bugListRepo = r
}

// WithChangeCardListRepo wires the optional change-card-list repository used by Hierarchy.
// Call after NewViewerService; safe to skip (change_cards section omitted when nil).
func (s *ViewerService) WithChangeCardListRepo(r ViewerChangeCardListRepository) {
	s.changeCardListRepo = r
}

// WithTechDebtRepo wires the optional tech-debt repository used by Summary, Hierarchy,
// History, File, and RelatedDocs. Call after NewViewerService; safe to skip.
func (s *ViewerService) WithTechDebtRepo(r ViewerTechDebtRepository) {
	s.techDebtRepo = r
}

// WithQuestionRepo wires the optional typed Question repository into the
// existing History, File, Notes, and RelatedDocs viewer paths.
func (s *ViewerService) WithQuestionRepo(r ViewerQuestionRepository) {
	s.questionRepo = r
}

// WithTagService wires the optional tag reader used by Tags, Hierarchy, and FeatureTasks.
// Call after NewViewerService; safe to skip — the service degrades gracefully:
// Tags() returns {tags: []}, all entity DTOs carry tags: [], tag filters are silently ignored.
// (REQ-F-015, ADR-F06-3)
func (s *ViewerService) WithTagService(r TagReader) *ViewerService {
	s.tagSvc = r
	return s
}

// WithSprintService wires the optional sprint service used by Sprint Overview and Plan.
// Call after NewViewerService; safe to skip if Sprint mode is not exposed.
func (s *ViewerService) WithSprintService(r ViewerSprintService) *ViewerService {
	s.sprintSvc = r
	return s
}

// WithSprintAnalyticsService wires the optional sprint analytics service used by Sprint Report.
// Call after NewViewerService; safe to skip if Sprint mode is not exposed.
func (s *ViewerService) WithSprintAnalyticsService(r ViewerSprintAnalyticsService) *ViewerService {
	s.sprintAnalyticsSvc = r
	return s
}

// WithBrowsableFolders wires optional configured sidebar folders. Path
// validation remains deferred to NavFolders, where it is checked against the
// current project root immediately before exposure.
func (s *ViewerService) WithBrowsableFolders(folders []config.BrowsableFolder) *ViewerService {
	s.browsableFolders = append([]config.BrowsableFolder(nil), folders...)
	return s
}

// WithAuthTokenFile configures an optional auth_token_file path to exclude
// from viewer read and folder-browse operations when inside projectRoot.
func (s *ViewerService) WithAuthTokenFile(path string) *ViewerService {
	s.authTokenFile = path
	return s
}

// Tags returns the full tag vocabulary for the viewer filter UI.
// The method delegates to TagReader.ListTags and reshapes each *models.Tag into a
// narrow TagDTO. Results are sorted alphabetically by name ascending.
//
// When tagSvc is nil (not wired), Tags degrades gracefully and returns {tags: []}
// with no error and no error-level log (REQ-F-015, AC-14, REQ-NF-011).
//
// OTel span: viewer_service.tags with tag.count attribute (REQ-NF-004).
func (s *ViewerService) Tags(ctx context.Context) (*TagsResponse, error) {
	ctx, span := otel.Tracer("shark/services/viewer").Start(ctx, "viewer_service.tags")
	defer span.End()

	if s.tagSvc == nil {
		span.SetAttributes(attribute.Int("tag.count", 0))
		return &TagsResponse{Tags: []TagDTO{}}, nil
	}

	tags, err := s.tagSvc.ListTags(ctx)
	if err != nil {
		return nil, fmt.Errorf("viewer service: list tags: %w", err)
	}

	out := make([]TagDTO, len(tags))
	for i, t := range tags {
		out[i] = TagDTO{Name: t.Name}
	}
	// Sort alphabetically ascending (REQ-F-001, AC-02).
	sort.Slice(out, func(i, j int) bool {
		return out[i].Name < out[j].Name
	})
	span.SetAttributes(attribute.Int("tag.count", len(out)))
	return &TagsResponse{Tags: out}, nil
}

// RecentActivity returns the most recent status transitions across all entity types.
// Limit is clamped to [1, 200]; zero defaults to 50.
func (s *ViewerService) RecentActivity(ctx context.Context, opts RecentActivityOptions) (*RecentActivityResponse, error) {
	// Clamp limit: 0 → 50; >200 → 200.
	if opts.Limit <= 0 {
		opts.Limit = 50
	} else if opts.Limit > 200 {
		opts.Limit = 200
	}

	// Map service DTO → repository options.
	repoOpts := entityhistory.ListRecentAcrossEntitiesOptions{
		Limit:      opts.Limit,
		EntityType: opts.EntityType,
		Since:      opts.Since,
	}

	rows, err := s.historyRepo.ListRecentAcrossEntities(ctx, repoOpts)
	if err != nil {
		return nil, fmt.Errorf("viewer recent activity: %w", err)
	}

	// Map repository rows → ActivityRecord response type.
	result := make([]*ActivityRecord, 0, len(rows))
	for _, row := range rows {
		result = append(result, &ActivityRecord{
			EntityType: row.EntityType,
			Key:        row.Key,
			Title:      row.Title,
			FromStatus: row.FromStatus,
			ToStatus:   row.ToStatus,
			ChangedAt:  row.ChangedAt,
		})
	}

	return &RecentActivityResponse{Records: result}, nil
}

// WorkflowMeta returns the status and transition metadata for all entity levels.
func (s *ViewerService) WorkflowMeta(_ context.Context) (*WorkflowMetaResponse, error) {
	levels := []string{
		workflow.LevelEpic,
		workflow.LevelFeature,
		workflow.LevelTask,
		workflow.LevelBug,
		workflow.LevelChange,
		workflow.LevelTechDebt,
	}
	response := &WorkflowMetaResponse{
		Levels: make(map[string]*WorkflowLevelMeta, len(levels)),
	}
	for _, levelName := range levels {
		response.Levels[levelName] = buildWorkflowLevelMeta(levelName, s.workflowSvc.ForLevel(levelName))
	}
	return response, nil
}

func buildWorkflowLevelMeta(levelName string, svc *workflow.Service) *WorkflowLevelMeta {
	statuses := svc.GetAllStatusesOrdered()
	ordinal := make(map[string]int, len(statuses))
	for i, st := range statuses {
		ordinal[st] = i
	}
	statusMetas := make([]WorkflowStatusMeta, 0, len(statuses))
	for _, st := range statuses {
		meta := svc.GetStatusMetadata(st)
		statusMetas = append(statusMetas, WorkflowStatusMeta{
			Name:           st,
			Color:          colorOrGray(meta.Color),
			Phase:          phaseOrUnknown(meta.Phase),
			ProgressWeight: getProgressWeight(svc, st),
			SprintBucket:   meta.SprintBucket,
		})
	}
	transitions := make([]WorkflowTransitionMeta, 0)
	for _, from := range statuses {
		for _, to := range svc.GetValidTransitions(from) {
			transitions = append(transitions, WorkflowTransitionMeta{
				From:      from,
				To:        to,
				Direction: transitionDirection(ordinal, from, to),
			})
		}
	}
	return &WorkflowLevelMeta{
		Level:       levelName,
		Statuses:    statusMetas,
		Transitions: transitions,
	}
}

func transitionDirection(ordinal map[string]int, from, to string) string {
	fromOrd, fromKnown := ordinal[from]
	toOrd, toKnown := ordinal[to]
	if !fromKnown || !toKnown {
		return "lateral"
	}
	if toOrd > fromOrd {
		return "forward"
	}
	if toOrd < fromOrd {
		return "backward"
	}
	return "lateral"
}

// projectNameFromRoot returns the folder name from projectRoot.
// Handles ".", "..", "/", and empty string gracefully.
func projectNameFromRoot(projectRoot string) string {
	abs, err := filepath.Abs(projectRoot)
	if err != nil || abs == "" {
		return "Project"
	}
	name := filepath.Base(abs)
	if name == "." || name == "/" || name == "" {
		return "Project"
	}
	return name
}
