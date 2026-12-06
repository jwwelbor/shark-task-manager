package services

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/jwwelbor/shark-task-manager/internal/models"
	questionrepo "github.com/jwwelbor/shark-task-manager/internal/repository/question"
	"github.com/jwwelbor/shark-task-manager/internal/repository/repoerr"
	"github.com/jwwelbor/shark-task-manager/internal/utils"
	"github.com/jwwelbor/shark-task-manager/internal/workflow"
)

// QuestionRepository is the direct persistence seam for QuestionService.
// The F01 transport slice owns its read, update, and status methods; this
// service owns direct creation and deletion orchestration.
type QuestionRepository interface {
	Create(ctx context.Context, question *models.Question) error
	GetByKey(ctx context.Context, key string) (*models.Question, error)
	GetByID(ctx context.Context, id int64) (*models.Question, error)
	List(ctx context.Context, filter questionrepo.QuestionListFilter) ([]*models.Question, error)
	ListOpenCandidates(ctx context.Context, limit, offset int) ([]*models.Question, error)
	Update(ctx context.Context, question *models.Question) error
	UpdateStatus(ctx context.Context, id int64, status models.QuestionStatus) error
	ConfigureWorkflow(ctx context.Context, id int64, expectedStatus models.QuestionStatus, expectedContextData, contextData *string, resolutionOwner string) error
	RecordResponse(ctx context.Context, id int64, expectedStatus, status models.QuestionStatus, expectedContextData, contextData *string, responder, sessionID string) error
	FollowUpWorkExists(ctx context.Context, key string) (bool, error)
	NoteExists(ctx context.Context, noteID string) (bool, error)
	Resolve(ctx context.Context, id int64, expectedStatus, status models.QuestionStatus, expectedContextData, contextData *string, owner, kind string, lease *questionrepo.ResponderLease) error
	Withdraw(ctx context.Context, id int64, expectedStatus, status models.QuestionStatus, expectedContextData, contextData *string, owner, reason string) error
	Delete(ctx context.Context, id int64) error
}

// QuestionUpdates is the finite mutable base-record surface. A nil field means
// leave the stored value unchanged; status is intentionally excluded because
// workflow routing owns status transitions.
type QuestionUpdates struct {
	Title       *string
	Summary     *string
	Requester   *string
	Description *string
	Blocking    *bool
}

// QuestionListFilter is the service-owned finite query shape for Question
// list transports. Repository adapters may translate it to their SQL filter.
type QuestionListFilter struct {
	Status    *models.QuestionStatus
	Requester *string
	Blocking  *bool
	Limit     int
	Offset    int
}

// QuestionFullReadDeniedError is the typed policy result for an actor that is
// not the Question's current responder or configured resolution owner.
type QuestionFullReadDeniedError struct{ Key string }

func (e *QuestionFullReadDeniedError) Error() string {
	return fmt.Sprintf("full Question read for %s is not authorized", e.Key)
}

// QuestionOwnerMismatchError is the typed rejection for a caller whose Owner
// input does not match a Question's configured resolution owner. Error()
// stays transport-neutral (names the concept and the configured value, no
// CLI flag syntax or JSON field name) so it is safe to surface verbatim from
// the HTTP API; a transport that wants an audience-specific hint (e.g. the
// CLI's --resolution-owner flag) unwraps this type with errors.As and builds
// its own message instead of relying on Error() text.
type QuestionOwnerMismatchError struct{ ConfiguredOwner string }

func (e *QuestionOwnerMismatchError) Error() string {
	return fmt.Sprintf("resolution owner does not match configured owner %q", e.ConfiguredOwner)
}

// QuestionRuleError is a caller-correctable Question workflow rejection.
// Its class lets transports preserve the public 400/409 contract without
// inferring business semantics from Error text.
type QuestionRuleError struct {
	Class QuestionRuleErrorClass
	Err   error
}

// QuestionRuleErrorClass classifies a Question rule rejection for transports.
type QuestionRuleErrorClass uint8

const (
	QuestionRuleValidation QuestionRuleErrorClass = iota + 1
	QuestionRuleConflict
)

func (e *QuestionRuleError) Error() string { return e.Err.Error() }
func (e *QuestionRuleError) Unwrap() error { return e.Err }

func questionValidationError(err error) error {
	return &QuestionRuleError{Class: QuestionRuleValidation, Err: err}
}

func questionConflictError(err error) error {
	return &QuestionRuleError{Class: QuestionRuleConflict, Err: err}
}

// classifyQuestionTransitionError preserves the API's caller-correctable 409
// for the repository's typed optimistic-write conflict while leaving actual
// database failures unclassified as internal errors.
func classifyQuestionTransitionError(err error) error {
	if errors.Is(err, repoerr.ErrConditionalWriteConflict) {
		return questionConflictError(err)
	}
	return err
}

// CreateQuestionInput is the bounded base-record shape for direct Question
// creation. It intentionally excludes workflow, responder, and provenance
// fields owned by later features.
type CreateQuestionInput struct {
	Title       string
	Summary     string
	Requester   string
	Description string
	Blocking    bool
}

// QuestionClaimReader is the read-only portion of ClaimService needed by the
// Question domain. It intentionally cannot claim, release, or heartbeat.
//
// Get returns the raw claim row (used by RecordResponse to check session/
// responder identity against an already-known-active lease). IsClaimable
// applies the lease's TTL/expiry policy (mirrors SprintClaimReader and
// StandalonePlanClaimReader, both backed by the same *ClaimService.IsClaimable)
// and is the only correct source for "is this entity actively claimed right
// now" — GetNextStatus's IsClaimed must be computed from IsClaimable, not
// from a bare claim-row-exists check, or an expired-but-unswept claim would
// wrongly keep blocking dispatch forever (stale-lease-as-live-input defect
// class, T-E34-F01-003 UAT rejection).
type QuestionClaimReader interface {
	TTL() time.Duration
	Get(ctx context.Context, entityType, entityKey string) (*models.EntityClaim, error)
	IsClaimable(ctx context.Context, entityType, entityKey string) (bool, error)
}

// QuestionFocusedRelationshipReader is the bounded direct-edge seam used only
// by the focused blocking read. It cannot create, mutate, or traverse edges.
type QuestionFocusedRelationshipReader interface {
	GetIncomingPage(ctx context.Context, entityType models.EntityType, entityID int64, relTypes []models.EntityRelationshipType, limit, offset int) ([]*models.EntityRelationship, error)
}

// QuestionService owns direct creation of the Question base record.
type QuestionService struct {
	repo            QuestionRepository
	historyRepo     EntityHistoryRecorder // optional: records the initial draft status
	searchIndexer   SearchIndexer         // optional: keeps Question discovery current
	claimReader     QuestionClaimReader
	focusedEdges    QuestionFocusedRelationshipReader
	focusedRegistry QuestionBlockerRegistry
	projectRoot     string
	entitySvc       *EntityService // optional: shared config-driven transition engine, see SetEntityTransitioner
	entityRepo      EntityRepository
}

// NewQuestionService constructs the Question lifecycle service.
func NewQuestionService(repo QuestionRepository) (*QuestionService, error) {
	if repo == nil {
		return nil, fmt.Errorf("QuestionService requires a non-nil QuestionRepository")
	}
	return &QuestionService{repo: repo, projectRoot: "."}, nil
}

// SetProjectRoot sets the canonical root used to validate resolution documents.
func (s *QuestionService) SetProjectRoot(projectRoot string) { s.projectRoot = projectRoot }

// SetHistoryRepo sets the optional shared entity-history recorder. Creation
// history follows the existing non-blocking audit convention: a recorder
// failure is logged by recordEntityHistory but does not undo a successfully
// persisted Question.
func (s *QuestionService) SetHistoryRepo(repo EntityHistoryRecorder) {
	s.historyRepo = repo
}

// SetSearchIndexer wires the optional unified-search indexer used after
// Question writes. Search indexing is best effort, matching the existing
// standalone entity services.
func (s *QuestionService) SetSearchIndexer(indexer SearchIndexer) {
	s.searchIndexer = indexer
}

// SetClaimReader wires the existing single-lease authority into response
// validation without giving the Question domain lifecycle authority.
func (s *QuestionService) SetClaimReader(reader QuestionClaimReader) { s.claimReader = reader }

// SetFocusedReadDependencies wires the read-only target registry and bounded
// incoming-edge reader required by ListQuestionsBlocking. Keeping this seam
// explicit lets CLI and HTTP share the same service without granting either
// transport relationship mutation authority.
func (s *QuestionService) SetFocusedReadDependencies(edges QuestionFocusedRelationshipReader, registry QuestionBlockerRegistry) {
	s.focusedEdges = edges
	s.focusedRegistry = registry
}

// SetEntityTransitioner wires the shared, config-driven transition engine
// every sibling entity service (Bug, ChangeCard, TechDebt, Task, Feature,
// Epic) uses for TransitionStatus, via the level-scoped workflow.Service and
// the existing Question EntityRepository adapter. entitySvc is stored scoped
// to workflow.LevelQuestion. Optional: TransitionStatus falls back to a
// hand-rolled check when unset, matching prior behavior for callers (tests)
// that don't wire it.
func (s *QuestionService) SetEntityTransitioner(entitySvc *EntityService, entityRepo EntityRepository) {
	s.entitySvc = entitySvc.ForLevel(workflow.LevelQuestion)
	s.entityRepo = entityRepo
}

// CreateQuestion validates the finite F01 input contract before persistence.
// The repository atomically allocates and persists the canonical Q### identity.
// It then reloads that record so callers receive database-assigned fields such
// as created_at and updated_at instead of the pre-insert model.
func (s *QuestionService) CreateQuestion(ctx context.Context, input CreateQuestionInput) (*models.Question, error) {
	title := strings.TrimSpace(input.Title)
	summary := strings.TrimSpace(input.Summary)
	requester := strings.TrimSpace(input.Requester)
	if title == "" {
		return nil, questionValidationError(fmt.Errorf("question title is required"))
	}
	if summary == "" {
		return nil, questionValidationError(fmt.Errorf("question summary is required"))
	}
	if requester == "" {
		return nil, questionValidationError(fmt.Errorf("question requester is required"))
	}

	slug := utils.GenerateSlug(title)
	question := &models.Question{
		BaseEntity: models.BaseEntity{
			Title: title,
			Slug:  &slug,
		},
		Status:    models.QuestionStatusDraft,
		Summary:   summary,
		Blocking:  input.Blocking,
		Requester: requester,
	}
	if input.Description != "" {
		description := input.Description
		question.Description = &description
	}

	if err := s.repo.Create(ctx, question); err != nil {
		return nil, fmt.Errorf("create question: %w", err)
	}
	// A newly persisted Question begins its auditable lifecycle in draft. The
	// repository assigns its identity before this call, so the generic history
	// row refers to the durable Question rather than a caller-supplied model.
	recordEntityHistory(ctx, s.historyRepo, models.EntityTypeQuestion, question.ID,
		"", string(question.Status), false, EntityHistoryOpts{})
	if err := indexEntityIfConfigured(ctx, s.searchIndexer, models.EntityTypeQuestion, question.ID); err != nil {
		return nil, err
	}
	persisted, err := s.repo.GetByKey(ctx, question.Key)
	if err != nil {
		return nil, fmt.Errorf("reload created question %s: %w", question.Key, err)
	}
	if persisted == nil {
		return nil, fmt.Errorf("reload created question %s: repository returned no question", question.Key)
	}
	return persisted, nil
}

// UpdateQuestion applies only the finite F01 mutable fields. Required text
// values are trimmed once and rejected before the repository is called.
func (s *QuestionService) UpdateQuestion(ctx context.Context, key string, updates QuestionUpdates) (*models.Question, error) {
	if updates.Title == nil && updates.Summary == nil && updates.Requester == nil && updates.Description == nil && updates.Blocking == nil {
		return nil, questionValidationError(fmt.Errorf("question update requires at least one supported field"))
	}
	question, err := s.GetQuestion(ctx, key)
	if err != nil {
		return nil, err
	}
	applyQuestionUpdates(question, updates)
	if err := question.Validate(); err != nil {
		return nil, fmt.Errorf("validate question update: %w", questionValidationError(err))
	}
	if err := s.repo.Update(ctx, question); err != nil {
		return nil, fmt.Errorf("update question %s: %w", key, err)
	}
	if err := indexEntityIfConfigured(ctx, s.searchIndexer, models.EntityTypeQuestion, question.ID); err != nil {
		return nil, err
	}
	return question, nil
}

func applyQuestionUpdates(question *models.Question, updates QuestionUpdates) {
	if updates.Title != nil {
		question.Title = strings.TrimSpace(*updates.Title)
	}
	if updates.Summary != nil {
		question.Summary = strings.TrimSpace(*updates.Summary)
	}
	if updates.Requester != nil {
		question.Requester = strings.TrimSpace(*updates.Requester)
	}
	if updates.Description != nil {
		question.Description = updates.Description
	}
	if updates.Blocking != nil {
		question.Blocking = *updates.Blocking
	}
}

// GetNextStatus implements runner.EntityTransitioner's read side for the
// deliberately minimal F01 Question workflow. The workflow fixture supplies
// the draft pause action; this service only reports persisted state and the
// terminal archived boundary, so keyed-next cannot mutate a Question while it
// resolves a dispatch response.
//
// This intentionally does not delegate to EntityService.GetNextStatus (unlike
// TransitionStatus above): question.yaml's ready_for_resolution/resolved/
// withdrawn/superseded steps declare non-empty `outcomes:` for Resolve/
// Withdraw/Supersede's typed use, but those are human-owned resolution-owner
// actions, not machine-dispatchable transitions. The generic engine would
// read that same config and report ready_for_resolution as non-terminal with
// available transitions, which would make `shark next`/`shark run` treat a
// human-owned checkpoint as dispatchable again -- the exact regression this
// method's IsTerminal override below exists to prevent.
func (s *QuestionService) GetNextStatus(ctx context.Context, key string) (*NextStatusInfo, error) {
	question, err := s.GetQuestion(ctx, key)
	if err != nil {
		return nil, fmt.Errorf("get next status for question %s: %w", key, err)
	}
	status := string(question.Status)
	if status == string(models.QuestionStatusOpen) || status == string(models.QuestionStatusAnswering) {
		state, err := models.DecodeQuestionState(question.ContextData)
		if err != nil {
			return nil, fmt.Errorf("get next status for question %s: %w", key, err)
		}
		if state == nil || state.CurrentResponder() == "" {
			return &NextStatusInfo{EntityType: models.EntityTypeQuestion, EntityKey: question.Key, CurrentStatus: status, IsTerminal: true}, nil
		}
		info := &NextStatusInfo{
			EntityType:    models.EntityTypeQuestion,
			EntityKey:     question.Key,
			CurrentStatus: status,
			// A parent loop advances the worker stage while it owns the lease.
			// Answering intentionally self-transitions: RecordResponse alone
			// establishes whether all responders are complete and moves to
			// ready_for_resolution.
			AvailableTransitions: []TransitionInfoWithAction{{
				TransitionInfo: workflow.TransitionInfo{TargetStatus: string(models.QuestionStatusAnswering)},
			}},
			Outcomes: map[string]string{"pass": string(models.QuestionStatusAnswering)},
		}
		if s.claimReader == nil {
			return info, nil
		}
		// IsClaimable applies the lease TTL/expiry policy (stale-lease-as-
		// live-input defect fix, T-E34-F01-003 rework): a bare "claim row
		// exists" check would keep IsClaimed true forever for an
		// expired-but-unswept claim, permanently pausing dispatch.
		claimable, err := s.claimReader.IsClaimable(ctx, string(models.EntityTypeQuestion), question.Key)
		if err != nil {
			return nil, fmt.Errorf("get next status for question %s: check claim: %w", key, err)
		}
		info.IsClaimed = !claimable
		return info, nil
	}
	return &NextStatusInfo{
		EntityType:           models.EntityTypeQuestion,
		EntityKey:            question.Key,
		CurrentStatus:        status,
		AvailableTransitions: []TransitionInfoWithAction{},
		// A persisted F01 draft has no configured responder state. It must use
		// the normal keyed-next pause compatibility path instead of reaching the
		// responder prompt renderer without a durable identity.
		// ready_for_resolution is not a terminal durable status, but it is a
		// non-dispatching checkpoint: all responders are complete and the next
		// operation belongs to the resolution owner. Mark it terminal to the
		// responder dispatch adapters so keyed next, run, and cascades stop before
		// attempting to render a nonexistent current responder.
		IsTerminal: questionNextStatusTerminal(status),
	}, nil
}

func questionNextStatusTerminal(status string) bool {
	return status == string(models.QuestionStatusDraft) || status == string(models.QuestionStatusArchived) || status == string(models.QuestionStatusReadyForResolution) || status == string(models.QuestionStatusResolved) || status == string(models.QuestionStatusWithdrawn) || status == string(models.QuestionStatusSuperseded)
}

// TransitionStatus satisfies runner.EntityTransitioner for the bounded
// Question workflow. GetNextStatus above only ever offers "answering" (from
// open/answering) and "archived" (from draft) as targets -- but that
// restriction is enforced by GetNextStatus's caller (shark status advance
// consults info.AvailableTransitions/Outcomes before calling here). This
// method is also reachable directly via `shark status set <key> <status>`
// and the HTTP transition endpoint, NEITHER of which consult GetNextStatus
// first: they pass a caller-supplied targetStatus straight through. Because
// question.yaml's step graph declares ready_for_resolution/resolved/
// withdrawn/superseded as ordinary forward edges (needed for GetTransitionInfo
// display and the generic engine's own validation), delegating to
// EntityService.TransitionStatus unconditionally would let status set/the
// HTTP endpoint force a Question through those statuses without ever
// calling RecordResponse/Resolve/Withdraw/Supersede -- skipping responder
// completion, resolution-owner, and provenance checks entirely, and
// silently defeating the F03 blocking gate for anything linked to it. This
// was shipped and caught by review; the guard below closes it
// unconditionally, regardless of entry point or whether entitySvc is wired.
func (s *QuestionService) TransitionStatus(ctx context.Context, key, targetStatus string, opts TransitionOptions) (*TransitionResult, error) {
	target := strings.ToLower(strings.TrimSpace(targetStatus))
	if !allowedQuestionTarget(target) {
		question, err := s.GetQuestion(ctx, key)
		if err != nil {
			return nil, fmt.Errorf("transition question %s: %w", key, err)
		}
		return nil, ValidateQuestionTransitionTarget(key, string(question.Status), targetStatus)
	}

	if s.entitySvc != nil && s.entityRepo != nil {
		result, err := s.entitySvc.TransitionStatus(ctx, s.entityRepo, models.EntityTypeQuestion, key, targetStatus, opts, SimpleTransitionFeatures(), nil)
		if err != nil {
			return nil, fmt.Errorf("transition question %s: %w", key, err)
		}
		if err := indexEntityIfConfigured(ctx, s.searchIndexer, models.EntityTypeQuestion, result.EntityID); err != nil {
			return nil, err
		}
		return result, nil
	}

	return s.transitionQuestionFallback(ctx, key, targetStatus, target, opts)
}

func (s *QuestionService) transitionQuestionFallback(ctx context.Context, key, targetStatus, target string, opts TransitionOptions) (*TransitionResult, error) {
	if opts.ExpectedSource != "" {
		return nil, fmt.Errorf("transition question %s: source-bound transition requires the shared transition engine", key)
	}
	question, err := s.GetQuestion(ctx, key)
	if err != nil {
		return nil, fmt.Errorf("transition question %s: %w", key, err)
	}
	valid := validQuestionFallbackTarget(question.Status, target)
	if !valid {
		return nil, fmt.Errorf("cannot transition question %s from %q to %q", key, question.Status, targetStatus)
	}
	if _, err := s.SetQuestionStatus(ctx, key, target); err != nil {
		return nil, fmt.Errorf("transition question %s to %s: %w", key, target, err)
	}
	return &TransitionResult{
		EntityType:   models.EntityTypeQuestion,
		EntityKey:    key,
		EntityID:     question.ID,
		FromStatus:   string(question.Status),
		ToStatus:     target,
		Transitioned: true,
	}, nil
}

func allowedQuestionTarget(target string) bool {
	return target == string(models.QuestionStatusAnswering) || target == string(models.QuestionStatusArchived)
}

func validQuestionFallbackTarget(status models.QuestionStatus, target string) bool {
	return (target == string(models.QuestionStatusAnswering) && (status == models.QuestionStatusOpen || status == models.QuestionStatusAnswering)) ||
		(target == string(models.QuestionStatusArchived) && status == models.QuestionStatusDraft)
}

// DeleteQuestion resolves a Question by its canonical key and delegates the
// single atomic delete to the typed repository. The repository delete executes
// the Question table's cleanup triggers in the same database statement, so a
// cleanup failure leaves both the base row and its generic associations intact.
func (s *QuestionService) DeleteQuestion(ctx context.Context, key string) error {
	question, err := s.repo.GetByKey(ctx, key)
	if err != nil {
		return fmt.Errorf("get question %s for deletion: %w", key, err)
	}
	if question == nil {
		return fmt.Errorf("get question %s for deletion: repository returned no question", key)
	}
	if err := s.repo.Delete(ctx, question.ID); err != nil {
		return fmt.Errorf("delete question %s: %w", key, err)
	}
	if err := removeEntityFromIndexIfConfigured(ctx, s.searchIndexer, models.EntityTypeQuestion, question.ID); err != nil {
		return err
	}
	return nil
}
