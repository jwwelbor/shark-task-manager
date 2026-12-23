package services

import (
	"context"
	"database/sql"
	"fmt"
	"time"

	"github.com/jwwelbor/shark-task-manager/internal/config"
	"github.com/jwwelbor/shark-task-manager/internal/models"
	"github.com/jwwelbor/shark-task-manager/internal/repository"
	"github.com/jwwelbor/shark-task-manager/internal/repository/sprint"
	"github.com/jwwelbor/shark-task-manager/internal/workflow"
	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/trace"
)

// pluralize returns singular if n == 1, otherwise plural.
func pluralize(n int, singular, plural string) string {
	if n == 1 {
		return singular
	}
	return plural
}

// SprintRepository defines the repository interface for sprint operations.
// Extended in T-E19-F03-005 to include assignment CRUD, backlog query, and
// entity-ID resolution methods required by AddEntityToSprint and RemoveEntityFromSprint.
type SprintRepository interface {
	// --- Core CRUD (from E19-F01/F02) ---
	Create(ctx context.Context, s *models.Sprint) error
	GetByKey(ctx context.Context, key string) (*models.Sprint, error)
	GetByID(ctx context.Context, id int64) (*models.Sprint, error)
	Update(ctx context.Context, s *models.Sprint) error
	Delete(ctx context.Context, id int64) error
	UpdateStatus(ctx context.Context, id int64, status models.SprintStatus) error
	UpdateStatusTx(ctx context.Context, tx *sql.Tx, id int64, status models.SprintStatus) error
	GetNextKey(ctx context.Context) (string, error)
	List(ctx context.Context, filters *sprint.SprintListFilters) ([]*models.Sprint, error)

	// --- Assignment CRUD (F03) ---
	AddAssignment(ctx context.Context, assignment *models.SprintAssignment) error
	AddAssignmentTx(ctx context.Context, tx *sql.Tx, assignment *models.SprintAssignment) error
	RemoveAssignment(ctx context.Context, sprintID int64, entityType string, entityID int64) error
	GetActiveAssignment(ctx context.Context, entityType string, entityID int64) (*models.SprintAssignment, error)
	ListAssignments(ctx context.Context, sprintID int64, entityType *string) ([]*models.SprintAssignment, error)
	ListAssignmentsForCarryover(ctx context.Context, sprintID int64, completedStatuses ...string) ([]*models.SprintAssignment, error)
	ReassignToSprintTx(ctx context.Context, tx *sql.Tx, assignmentIDs []int64, newSprintID int64) error
	DropAssignmentsTx(ctx context.Context, tx *sql.Tx, assignmentIDs []int64) error
	CreateCompletionTx(ctx context.Context, tx *sql.Tx, completion *models.SprintCompletion) error
	ListBacklog(ctx context.Context, sprintID int64, entityType *string, blockedOnly bool, blockedStatuses ...string) ([]*sprint.BacklogItem, error)

	// --- Entity ID resolution (F03) ---
	GetTaskIDByKey(ctx context.Context, key string) (int64, error)
	GetBugIDByKey(ctx context.Context, key string) (int64, error)
	GetChangeCardIDByKey(ctx context.Context, key string) (int64, error)
	GetTechDebtIDByKey(ctx context.Context, key string) (int64, error)
	GetEpicIDByKey(ctx context.Context, key string) (int64, error)
	GetFeatureIDByKey(ctx context.Context, key string) (int64, error)

	// --- Sprint order methods (F07) ---

	// MaxSprintOrder returns max(sprint_order) for active assignments in the sprint,
	// or 0 if no ordered items exist. Used by AddEntityToSprint when Position is nil.
	MaxSprintOrder(ctx context.Context, sprintID int64) (int, error)

	// SetSprintOrderTx assigns sprint_order = newPosition for the given assignment ID
	// within the caller-supplied transaction. Pass nil to clear (set NULL).
	SetSprintOrderTx(ctx context.Context, tx *sql.Tx, assignmentID int64, newPosition *int) error

	// RenumberAssignmentsTx applies a slice of (assignment_id, new_position) pairs in a
	// single CASE WHEN UPDATE. Used by AddEntityToSprint (--at) and ReorderAssignment.
	RenumberAssignmentsTx(ctx context.Context, tx *sql.Tx, sprintID int64, ops []sprint.RenumberOp) error

	// ListOrderedAssignments returns active assignments for a sprint sorted by
	// sprint_order ASC NULLS LAST, assigned_at ASC. Used by AddEntityToSprint (--at)
	// to build the shift plan without re-scanning the full backlog UNION.
	ListOrderedAssignments(ctx context.Context, sprintID int64) ([]*models.SprintAssignment, error)

	// CountNullSprintOrder returns the number of active assignments for the sprint
	// that have sprint_order = NULL. Used by StartSprint to surface a soft warning
	// (REQ-F-009) without blocking the start transition.
	CountNullSprintOrder(ctx context.Context, sprintID int64) (int, error)

	// ListActiveAdmissionOverrides returns every roadmap admission override
	// recorded for a sprint, keyed by sprint.AdmissionOverrideKey(entity_type,
	// entity_id). Admission consumers apply these to decisions returned by
	// SprintAdmissionService so a previously-overridden candidate reports
	// SprintAdmissionOverridden instead of being re-evaluated as Blocked on
	// every subsequent plan/selection/readiness read.
	ListActiveAdmissionOverrides(ctx context.Context, sprintID int64) (map[string]*models.SprintAdmissionOverride, error)
	CreateAdmissionOverrideTx(ctx context.Context, tx *sql.Tx, override *models.SprintAdmissionOverride) error
	CreateGoalReviewTx(ctx context.Context, tx *sql.Tx, review *models.SprintGoalReview) error
	GetLatestGoalReviewTx(ctx context.Context, tx *sql.Tx, sprintID int64) (*models.SprintGoalReview, error)
}

// SprintAssignmentQueryRepository handles assignment queries needed for sprint planning.
// Implemented by *sprint.SprintRepository — no separate type needed.
type SprintAssignmentQueryRepository interface {
	BulkAssign(ctx context.Context, sprintID int64, assignments []models.SprintAssignment) (int, error)
	ListUnassignedBacklog(ctx context.Context, entityTypes []string, assignedSprintStatuses ...string) ([]sprint.BacklogItem, error)
	GetAssignmentsWithSize(ctx context.Context, sprintID int64) ([]sprint.AssignmentWithSize, error)
}

// SprintCapacityRepository handles capacity CRUD for sprints.
// Implemented by *sprint.SprintRepository — no separate type needed.
type SprintCapacityRepository interface {
	GetCapacity(ctx context.Context, sprintID int64) ([]*models.SprintCapacity, error)
	SetCapacity(ctx context.Context, c *models.SprintCapacity) error
}

// SprintClaimReader supplies non-mutating claimability checks used by
// GetNextTask to exclude actively-claimed backlog items from selection
// (B044). Mirrors the StandalonePlanClaimReader seam: read-only, cannot
// claim, release, or heartbeat.
type SprintClaimReader interface {
	IsClaimable(ctx context.Context, entityType, entityKey string) (bool, error)
}

// SprintActiveClaimReader is the optional batch capability implemented by
// ClaimService. Keeping it separate preserves compatibility with narrow test
// and integration readers that only implement per-candidate IsClaimable.
type SprintActiveClaimReader interface {
	ListActiveReadOnly(ctx context.Context, evaluatedAt time.Time) ([]*models.EntityClaim, error)
}

// SprintQuestionBlocker supplies the read-only Question gate for sprint
// selection. It intentionally exposes only Check so selection cannot mutate
// Question or workflow state.
type SprintQuestionBlocker interface {
	Check(ctx context.Context, entityType models.EntityType, entityKey string) (*QuestionBlock, error)
}

// SprintExternalTaskLookupRepo batch-loads external task dependencies by key
// for readiness scoring without constructing a concrete task repository inside
// SprintService.
type SprintExternalTaskLookupRepo interface {
	GetByKeys(ctx context.Context, keys []string) (map[string]*models.Task, error)
}

// testDefaultExternalTaskLookupFromDB is nil in all production binaries.
// Legacy tests in internal/services/sprint_service_test.go (kept untouched per
// TD-287 / .golangci-limits.yml --whole-files) register a fallback strictly
// from sprint_external_lookup_test.go init(). Production composition roots
// always call SetExternalTaskLookupRepo explicitly.
var testDefaultExternalTaskLookupFromDB func(*repository.DB) SprintExternalTaskLookupRepo

// CreateSprintInput contains parameters for creating a new sprint.
type CreateSprintInput struct {
	Name      string    // Required, non-empty
	Goal      string    // Optional
	StartDate time.Time // Required
	EndDate   time.Time // Required
}

// UpdateSprintInput contains parameters for updating a sprint.
// Fields are pointers to indicate optional updates.
type UpdateSprintInput struct {
	Name    *string    // Optional update
	Goal    *string    // Optional update
	EndDate *time.Time // Optional update
}

// SprintListFilters contains filter options for listing sprints.
type SprintListFilters struct {
	Status string // Optional filter, e.g. "active"
}

// SprintService provides business logic for sprint operations.
type SprintService struct {
	repo             SprintRepository
	workflowSvc      *workflow.Service
	assignmentRepo   SprintAssignmentQueryRepository // optional: nil-safe
	capacityRepo     SprintCapacityRepository        // optional: nil-safe
	cfg              *config.Config                  // optional: nil-safe; used for sprint_defaults
	db               *repository.DB                  // optional: nil-safe; required for CloseSprintWithCarryover
	entitySvc        *EntityService                  // optional: nil-safe; wired via EnableWorkflowDispatch, required for TransitionStatus/GetNextStatus (B059)
	entityRepo       EntityRepository                // optional: nil-safe; wired via EnableWorkflowDispatch
	claimReader      SprintClaimReader               // optional: nil-safe; wired via SetClaimReader, used by GetNextTask (B044)
	questionBlocker  SprintQuestionBlocker           // optional: nil-safe; wired via SetQuestionBlocker, used by GetNextTask (E19-F09)
	admissionSvc     *SprintAdmissionService         // optional: wired before roadmap-gated admission consumers (E19-F10)
	externalTaskRepo SprintExternalTaskLookupRepo    // optional: nil-safe; wired via SetExternalTaskLookupRepo (E44-F02)
}

// NewSprintService creates a SprintService with dependency injection.
// Panics if repo or workflowSvc is nil.
// assignmentRepo, capacityRepo, cfg, and db are optional (nil-safe) and degrade gracefully.
// db is required only for CloseSprintWithCarryover (transaction support); pass nil to skip it.
// Passing db alone does not enable external dependency lookups; call SetExternalTaskLookupRepo explicitly.
func NewSprintService(
	repo SprintRepository,
	workflowSvc *workflow.Service,
	assignmentRepo SprintAssignmentQueryRepository,
	capacityRepo SprintCapacityRepository,
	cfg *config.Config,
	db ...*repository.DB,
) *SprintService {
	if repo == nil {
		panic("SprintRepository cannot be nil")
	}
	if workflowSvc == nil {
		panic("workflow.Service cannot be nil")
	}

	svc := &SprintService{
		repo:           repo,
		workflowSvc:    workflowSvc.ForLevel(workflow.LevelSprint),
		assignmentRepo: assignmentRepo,
		capacityRepo:   capacityRepo,
		cfg:            cfg,
	}
	// db is optional variadic; take the first value if provided.
	if len(db) > 0 && db[0] != nil {
		svc.db = db[0]
		if testDefaultExternalTaskLookupFromDB != nil {
			svc.externalTaskRepo = testDefaultExternalTaskLookupFromDB(db[0])
		}
	}
	return svc
}

// EnableWorkflowDispatch wires the shared EntityService/EntityRepository so
// SprintService satisfies runner.EntityTransitioner (TransitionStatus,
// GetNextStatus), enabling `shark next`/`shark status set|advance` for
// sprints (B059). Optional: TransitionStatus and GetNextStatus return an
// error if called before this is set, matching the nil-safe degrade pattern
// used for assignmentRepo/capacityRepo above.
func (s *SprintService) EnableWorkflowDispatch(entitySvc *EntityService, entityRepo EntityRepository) {
	if entitySvc == nil || entityRepo == nil {
		return
	}
	s.entitySvc = entitySvc.ForLevel(workflow.LevelSprint)
	s.entityRepo = entityRepo
}

// SetClaimReader wires the optional claim-awareness dependency used by
// GetNextTask to skip actively-claimed backlog items (B044). A nil reader
// (the default when unset) preserves prior behavior — no claim filtering.
func (s *SprintService) SetClaimReader(reader SprintClaimReader) {
	s.claimReader = reader
}

// SetQuestionBlocker wires the optional read-only Question gate used by sprint
// selection to omit directly blocked candidates.
func (s *SprintService) SetQuestionBlocker(blocker SprintQuestionBlocker) {
	s.questionBlocker = blocker
}

// SetAdmissionService wires the shared read-only roadmap admission evaluator.
func (s *SprintService) SetAdmissionService(admissionSvc *SprintAdmissionService) {
	s.admissionSvc = admissionSvc
}

// SetExternalTaskLookupRepo wires the optional batch task lookup repository
// used by computeExternalDependencyTerminalStatus. Passing nil explicitly
// disables external dependency lookups even when s.db is set.
func (s *SprintService) SetExternalTaskLookupRepo(repo SprintExternalTaskLookupRepo) {
	s.externalTaskRepo = repo
}

// TransitionStatus transitions a sprint to a specific status with workflow
// validation. Delegates to EntityService.TransitionStatus for shared
// transition logic (same pattern as BugService/TechDebtService/QuestionService).
// Requires EnableWorkflowDispatch to have been called; returns an error otherwise.
func (s *SprintService) TransitionStatus(ctx context.Context, key string, targetStatus string, opts TransitionOptions) (*TransitionResult, error) {
	if s.entitySvc == nil || s.entityRepo == nil {
		return nil, fmt.Errorf("sprint workflow dispatch not configured: EnableWorkflowDispatch was not called")
	}
	return s.entitySvc.TransitionStatus(
		ctx, s.entityRepo, models.EntityTypeSprint, key, targetStatus, opts,
		SimpleTransitionFeatures(), s.makeResolveActionFn(),
	)
}

// GetNextStatus returns the available transitions for the current status of a sprint.
// Requires EnableWorkflowDispatch to have been called; returns an error otherwise.
func (s *SprintService) GetNextStatus(ctx context.Context, key string) (*NextStatusInfo, error) {
	if s.entitySvc == nil || s.entityRepo == nil {
		return nil, fmt.Errorf("sprint workflow dispatch not configured: EnableWorkflowDispatch was not called")
	}
	return s.entitySvc.GetNextStatus(ctx, s.entityRepo, models.EntityTypeSprint, key, s.makeResolveActionFn())
}

// makeResolveActionFn returns a ResolveActionFn callback that generates
// Sprint-specific placeholders for route-based workflow actions.
func (s *SprintService) makeResolveActionFn() ResolveActionFn {
	return func(entity models.Entity, status string) *config.PopulatedAction {
		sprint, ok := entity.(*models.Sprint)
		if !ok {
			return nil
		}
		placeholders := config.EntityPlaceholders(sprint)
		placeholders["is_resume"] = "false"
		return s.entitySvc.ResolveActionForStatus(status, placeholders)
	}
}

func (s *SprintService) getTracer() trace.Tracer {
	return otel.Tracer("shark/services/sprint")
}
