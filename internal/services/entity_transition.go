package services

// The shared status transition flow and the status write.

import (
	"context"
	"database/sql"
	"fmt"
	"log/slog"
	"strings"

	"github.com/jwwelbor/shark-task-manager/internal/config"
	"github.com/jwwelbor/shark-task-manager/internal/models"
)

// TransitionStatus performs a status transition on any entity via its
// EntityRepository adapter. The features parameter controls which optional
// steps are active.
//
// Steps performed:
//  1. Get entity by key via repo
//  2. Extract current status
//  3. Validate transition (unless forced)
//  4. Normalize target status (unless forced)
//  5. Enforce reason requirement for forced transitions
//  6. [opt-in] Detect backward transition and require reason
//  7. Update entity status via repo.UpdateStatus
//  8. [opt-in] Create rejection note (if backward/forced with reason and noteRepo set)
//  9. Resolve orchestrator action (opt-in, via resolveActionFn)
//
// 10. Build and return TransitionResult
func (s *EntityService) TransitionStatus(
	ctx context.Context,
	repo EntityRepository,
	entityType models.EntityType,
	key string,
	targetStatus string,
	opts TransitionOptions,
	features TransitionFeatures,
	resolveActionFn ResolveActionFn,
) (*TransitionResult, error) {
	return s.transitionStatus(ctx, nil, repo, entityType, key, targetStatus, opts, features, resolveActionFn, nil, nil, nil)
}

// TransitionStatusWithTx performs the full transition protocol inside tx,
// including history, rejection-note, and guarded-advance side effects.
func (s *EntityService) TransitionStatusWithTx(
	ctx context.Context,
	tx *sql.Tx,
	repo EntityRepository,
	entityType models.EntityType,
	key string,
	targetStatus string,
	opts TransitionOptions,
	features TransitionFeatures,
	resolveActionFn ResolveActionFn,
) (*TransitionResult, error) {
	if tx == nil {
		return nil, fmt.Errorf("transition %s %s: transaction is required", entityType, key)
	}
	return s.transitionStatus(ctx, tx, repo, entityType, key, targetStatus, opts, features, resolveActionFn, nil, nil, nil)
}

// TransitionReviewReworkWithTx applies a configured child rework route and
// verifies its parent lease in the same transaction as status/history writes.
// targetAssertion is GateResult v1's optional target_status compatibility
// field; when non-empty, it must equal the configured route for outcomeKey
// and the child's current step. When empty, the target status is derived from
// the configured route.
func (s *EntityService) TransitionReviewReworkWithTx(
	ctx context.Context,
	tx *sql.Tx,
	repo EntityRepository,
	entityType models.EntityType,
	key string,
	outcomeKey string,
	targetAssertion string,
	opts TransitionOptions,
	features TransitionFeatures,
	resolveActionFn ResolveActionFn,
	parent ParentLeaseAuthority,
	leaseVerifier ParentLeaseTxVerifier,
) (*TransitionResult, error) {
	if tx == nil {
		return nil, fmt.Errorf("review rework transition %s %s: transaction is required", entityType, key)
	}
	if err := s.checkReworkAuthority(entityType, key, outcomeKey, parent, leaseVerifier); err != nil {
		return nil, err
	}
	return s.transitionStatus(ctx, tx, repo, entityType, key, targetAssertion, opts, features, resolveActionFn,
		&reviewReworkRoute{outcomeKey: outcomeKey, targetAssertion: targetAssertion, questionBlocker: s.reworkQuestionBlocker}, &parent, leaseVerifier)
}

// checkReworkAuthority requires every input of a review rework transition.
func (s *EntityService) checkReworkAuthority(entityType models.EntityType, key, outcomeKey string, parent ParentLeaseAuthority, leaseVerifier ParentLeaseTxVerifier) error {
	if strings.TrimSpace(outcomeKey) == "" {
		return fmt.Errorf("review rework transition %s %s: outcome key is required", entityType, key)
	}
	if strings.TrimSpace(string(parent.EntityType)) == "" || strings.TrimSpace(parent.EntityKey) == "" || strings.TrimSpace(parent.SessionID) == "" {
		return fmt.Errorf("review rework transition %s %s: parent lease authority is incomplete", entityType, key)
	}
	if leaseVerifier == nil {
		return fmt.Errorf("review rework transition %s %s: parent lease verifier is required", entityType, key)
	}
	if s.reworkQuestionBlocker == nil {
		return fmt.Errorf("review rework transition %s %s: transaction-bound Question blocker is required", entityType, key)
	}
	return nil
}

type reviewReworkRoute struct {
	outcomeKey      string
	targetAssertion string
	questionBlocker ReviewReworkQuestionBlocker
}

// HasHistoryRepo reports whether EntityService records transition history.
func (s *EntityService) HasHistoryRepo() bool {
	return s != nil && s.historyRepo != nil
}

type postHistoryNoteRecorder interface {
	RecordPostHistoryNote(ctx context.Context, historyID int64) (bool, error)
}

type historySkipAwareEntityRepo interface {
	withSkipHistory(skip bool) EntityRepository
}

// transition is the state of one status change as it moves through the flow.
type transition struct {
	tx         *sql.Tx
	repo       EntityRepository
	entityType models.EntityType
	key        string
	entity     models.Entity
	// from is the stored status, preserved for FromStatus and history so audit
	// trails record what actually happened (route-based-workflow.md §5:
	// "task_history is left untouched").
	from string
	// source and target have aliases resolved, so an entity still parked under a
	// pre-migration status name (e.g. a bug at "reported") resolves via its
	// step's `aliases:` list instead of failing validation.
	source, target string
	opts           TransitionOptions
	isBackward     bool
	historyID      int64
	// tier is the complexity tier decided by a feature's research report.
	tier string
}

func (s *EntityService) transitionStatus(
	ctx context.Context,
	tx *sql.Tx,
	repo EntityRepository,
	entityType models.EntityType,
	key string,
	targetStatus string,
	opts TransitionOptions,
	features TransitionFeatures,
	resolveActionFn ResolveActionFn,
	rework *reviewReworkRoute,
	parent *ParentLeaseAuthority,
	leaseVerifier ParentLeaseTxVerifier,
) (*TransitionResult, error) {
	repo = s.prepareTransitionRepo(repo, tx)
	// Step 1: Get entity
	entity, err := loadTransitionEntity(ctx, repo, entityType, key)
	if err != nil {
		return nil, err
	}

	current := entity.GetStatus()
	t := &transition{
		tx: tx, repo: repo, entityType: entityType, key: key, entity: entity,
		from: current, source: s.workflowSvc.NormalizeStatus(current),
		target: s.workflowSvc.NormalizeStatus(targetStatus), opts: opts,
	}
	if rework != nil {
		if err := s.applyReworkRoute(ctx, t, rework, parent, leaseVerifier); err != nil {
			return nil, err
		}
	}
	if !s.matchesExpectedSource(t) {
		return nil, ErrAdvanceGuardStaleFromStatus
	}
	// Step 2: Idempotency check — if already at target status, return early without writing
	if strings.EqualFold(t.source, t.target) {
		return t.unchanged(), nil
	}
	if err := s.checkTransition(ctx, t, features); err != nil {
		return nil, err
	}
	if err := s.persistTransition(ctx, t, features); err != nil {
		return nil, err
	}

	// Step 9-10: Resolve orchestrator action (opt-in) and build result
	return t.result(resolveTransitionAction(entity, t.target, features, resolveActionFn)), nil
}

func (s *EntityService) prepareTransitionRepo(repo EntityRepository, tx *sql.Tx) EntityRepository {
	if s.historyRepo != nil {
		if aware, ok := repo.(historySkipAwareEntityRepo); ok {
			repo = aware.withSkipHistory(true)
		}
	}
	return wrapEntityRepoWithTx(repo, tx)
}

func resolveTransitionAction(entity models.Entity, target string, features TransitionFeatures, resolveActionFn ResolveActionFn) *config.PopulatedAction {
	if features.ResolveOrchestratorAction && resolveActionFn != nil {
		return resolveActionFn(entity, target)
	}
	return nil
}

func loadTransitionEntity(ctx context.Context, repo EntityRepository, entityType models.EntityType, key string) (models.Entity, error) {
	entity, err := repo.GetByKey(ctx, key)
	if err != nil {
		return nil, fmt.Errorf("failed to get %s: %w", entityType, err)
	}
	if entity == nil {
		return nil, fmt.Errorf("%s not found: %s", entityType, key)
	}
	return entity, nil
}

func (s *EntityService) matchesExpectedSource(t *transition) bool {
	return t.opts.ExpectedSource == "" || strings.EqualFold(t.source, s.workflowSvc.NormalizeStatus(t.opts.ExpectedSource))
}

func (t *transition) unchanged() *TransitionResult {
	return &TransitionResult{
		EntityType:   t.entityType,
		EntityKey:    t.key,
		EntityID:     t.entity.GetID(),
		FromStatus:   t.from,
		ToStatus:     t.from,
		Transitioned: false,
	}
}

// result describes an applied transition. ChildCount is set by the calling
// entity service in its post-hook.
func (t *transition) result(action *config.PopulatedAction) *TransitionResult {
	return &TransitionResult{
		EntityType:         t.entityType,
		EntityKey:          t.key,
		EntityID:           t.entity.GetID(),
		FromStatus:         t.from,
		ToStatus:           t.target,
		Transitioned:       true,
		OrchestratorAction: action,
		IsBackward:         t.isBackward,
		IsForced:           t.opts.Force,
		Reason:             t.opts.Reason,
	}
}

// applyReworkRoute authorizes a review rework and replaces the caller's target
// and guard options with the configured route's.
func (s *EntityService) applyReworkRoute(ctx context.Context, t *transition, rework *reviewReworkRoute, parent *ParentLeaseAuthority, leaseVerifier ParentLeaseTxVerifier) error {
	routeTarget, err := s.resolveReworkTarget(t, rework)
	if err != nil {
		return err
	}
	if err := checkReworkQuestionHold(ctx, t, rework); err != nil {
		return err
	}
	t.target = routeTarget
	t.opts.SessionID = parent.SessionID
	t.opts.FromStatus = t.from
	t.opts.Outcome = rework.outcomeKey
	t.opts.GuardAdvance = true
	t.opts.reviewRework = true
	if err := leaseVerifier.VerifySessionWithTx(ctx, t.tx, parent.EntityType, parent.EntityKey, parent.SessionID); err != nil {
		return fmt.Errorf("%w: %v", ErrReviewReworkLeaseUnauthorized, err)
	}
	return nil
}

// resolveReworkTarget returns the configured route target after checking it
// against the requested target and GateResult's assertion.
func (s *EntityService) resolveReworkTarget(t *transition, rework *reviewReworkRoute) (string, error) {
	if t.opts.Force || t.opts.ForceTerminalReopen {
		return "", ErrReviewReworkForceNotAllowed
	}
	routeTarget, err := s.workflowSvc.ResolveReworkOutcome(t.source, rework.outcomeKey)
	if err != nil {
		return "", fmt.Errorf("%w: %s: %v", ErrReviewReworkRouteMissing, t.source, err)
	}
	resolved := s.workflowSvc.NormalizeStatus(routeTarget)
	if !s.workflowSvc.IsValidStatus(resolved) {
		return "", fmt.Errorf("%w: configured target %q is not a status in the %s workflow", ErrReviewReworkRouteMissing, routeTarget, t.entityType)
	}
	if rework.targetAssertion != "" {
		if !strings.EqualFold(t.target, resolved) || !strings.EqualFold(s.workflowSvc.NormalizeStatus(rework.targetAssertion), resolved) {
			return "", fmt.Errorf("%w: outcome %q from %q resolves to %q, assertion is %q", ErrReviewReworkTargetMismatch, rework.outcomeKey, t.source, resolved, rework.targetAssertion)
		}
	}
	return resolved, nil
}

func checkReworkQuestionHold(ctx context.Context, t *transition, rework *reviewReworkRoute) error {
	if rework.questionBlocker == nil {
		return fmt.Errorf("review rework transition %s %s: transaction-bound Question blocker is required", t.entityType, t.key)
	}
	block, err := rework.questionBlocker.CheckWithTx(ctx, t.tx, t.entityType, t.key, t.entity.GetID())
	if err != nil {
		return fmt.Errorf("review rework transition %s %s: check Question hold in transaction: %w", t.entityType, t.key, err)
	}
	if block != nil {
		return fmt.Errorf("%w: review rework target %s is blocked by open Question %s", ErrReviewReworkQuestionBlocked, t.key, block.QuestionKey)
	}
	return nil
}

// checkTransition runs every check that precedes a write, in order: route
// validity, evidence, force reason, backward reason, advance guard.
func (s *EntityService) checkTransition(ctx context.Context, t *transition, features TransitionFeatures) error {
	if s.isStaleBugAdmission(t) {
		return ErrAdvanceGuardStaleFromStatus
	}
	// Steps 3-4: Validate and normalize. Pass the resolved target so a legacy
	// alias passed as the target (e.g. "reported") validates against its
	// canonical step ("draft") instead of failing a literal StatusFlow match.
	if !t.opts.reviewRework {
		target, err := s.ValidateAndNormalize(t.source, t.target, t.opts.Force)
		if err != nil {
			return rejectTransition(err, invalidTransitionMessage)
		}
		t.target = target
	}
	tier, err := s.validateTransitionEvidenceWithTx(ctx, t.tx, t.entityType, t.key, t.entity, t.source, t.target, t.opts)
	if err != nil {
		return err
	}
	t.tier = tier
	// Step 5: Enforce reason for forced transitions
	if t.opts.Force && t.opts.Reason == "" {
		return ErrForceReasonRequired
	}
	// Step 6: Backward detection (opt-in)
	if err := s.resolveTransitionDirection(t, features); err != nil {
		return err
	}
	return s.enforceAdvanceGuard(ctx, t.tx, t.entityType, t.entity.GetID(), t.from, t.opts)
}

// isStaleBugAdmission reports an admitted bug transition whose admission names
// a source other than the current one.
func (s *EntityService) isStaleBugAdmission(t *transition) bool {
	if t.entityType != models.EntityTypeBug || !t.opts.GateAdmissionVerified {
		return false
	}
	return t.opts.FromStatus == "" || !strings.EqualFold(t.source, s.workflowSvc.NormalizeStatus(t.opts.FromStatus))
}

// persistTransition writes the feature tier and the status, then the history and
// rejection note.
func (s *EntityService) persistTransition(ctx context.Context, t *transition, features TransitionFeatures) error {
	if err := s.storeTier(ctx, t); err != nil {
		return err
	}
	if err := s.updateTransitionStatus(ctx, t.tx, t.repo, t.entityType, t.entity.GetID(), t.from, t.target, t.opts, t.opts.reviewRework); err != nil {
		return err
	}
	if err := s.recordTransitionHistory(ctx, t); err != nil {
		return err
	}
	handled, err := recordPostHistoryNote(ctx, t.repo, t.historyID)
	if err != nil || handled || !s.shouldCreateRejectionNote(t, features) {
		return err
	}
	return s.createTransitionNote(ctx, t)
}

func recordPostHistoryNote(ctx context.Context, repo EntityRepository, historyID int64) (bool, error) {
	if postNote, ok := repo.(postHistoryNoteRecorder); ok {
		return postNote.RecordPostHistoryNote(ctx, historyID)
	}
	return false, nil
}

func (s *EntityService) shouldCreateRejectionNote(t *transition, features TransitionFeatures) bool {
	if !features.CreateRejectionNotes || t.opts.SuppressRejectionNote || s.noteRepo == nil {
		return false
	}
	return (t.isBackward || t.opts.Force) && t.opts.Reason != ""
}

// recordTransitionHistory records the change. Transactional callers require
// history to succeed so the transition and all audit side effects commit or
// roll back together.
func (s *EntityService) recordTransitionHistory(ctx context.Context, t *transition) error {
	opts := EntityHistoryOpts{
		Agent:          t.opts.Agent,
		Reason:         t.opts.Reason,
		UseAsRejection: t.isBackward && !t.opts.Force,
	}
	if t.tx == nil || s.historyRepo == nil {
		t.historyID = recordEntityHistory(ctx, s.historyRepo, t.entityType, t.entity.GetID(), t.from, t.target, t.opts.Force, opts)
		return nil
	}
	historyTx, ok := s.historyRepo.(EntityHistoryTxRecorder)
	if !ok {
		return fmt.Errorf("transactional %s transition requires transaction-aware history repository", t.entityType)
	}
	history := newEntityHistory(t.entityType, t.entity.GetID(), t.from, t.target, t.opts.Force, opts)
	if err := historyTx.CreateTx(ctx, t.tx, history); err != nil {
		return fmt.Errorf("record %s transition history: %w", t.entityType, err)
	}
	t.historyID = history.ID
	return nil
}

// createTransitionNote writes the rejection note. Outside a transaction a
// failure only warns.
func (s *EntityService) createTransitionNote(ctx context.Context, t *transition) error {
	var docPath *string
	if t.opts.DocumentPath != "" {
		docPath = &t.opts.DocumentPath
	}
	if t.tx == nil {
		if _, err := s.noteRepo.CreateRejectionNote(ctx, t.entityType, t.entity.GetID(),
			t.historyID, t.from, t.target, t.opts.Reason, t.opts.Agent, docPath); err != nil {
			slog.Warn("failed to create rejection note", "entity_type", t.entityType, "entity_id", t.entity.GetID(), "error", err)
		}
		return nil
	}
	noteTx, ok := s.noteRepo.(RejectionNoteTxCreator)
	if !ok {
		return fmt.Errorf("transactional %s transition requires transaction-aware rejection-note repository", t.entityType)
	}
	if _, err := noteTx.CreateRejectionNoteWithTx(ctx, t.tx, t.entityType, t.entity.GetID(),
		t.historyID, t.from, t.target, t.opts.Reason, t.opts.Agent, docPath); err != nil {
		return fmt.Errorf("create %s rejection note: %w", t.entityType, err)
	}
	return nil
}

// updateTransitionStatus persists a transition, applying the guarded replay
// protocol when requested. Keeping this boundary separate from validation makes
// the ordering of ledger record, conditional update, and compensation explicit.
func (s *EntityService) updateTransitionStatus(
	ctx context.Context,
	tx *sql.Tx,
	repo EntityRepository,
	entityType models.EntityType,
	entityID int64,
	currentStatus, targetStatus string,
	opts TransitionOptions,
	requireConditionalSource bool,
) error {
	if !s.shouldUseAdvanceGuard(opts) {
		// Preserve the observed source for terminal reopens and unforced bug
		// transitions even without the optional replay ledger. Otherwise a
		// concurrent transition can invalidate the evidence checks above.
		conditional := requireConditionalSource || opts.ExpectedSource != "" || opts.ForceTerminalReopen || (entityType == models.EntityTypeBug && !opts.Force)
		return updateUnguardedStatus(ctx, repo, entityType, entityID, currentStatus, targetStatus, conditional)
	}

	if !opts.ForceRepeat {
		if err := s.recordAdvanceGuard(ctx, tx, entityType, entityID, currentStatus, opts); err != nil {
			return err
		}
	}
	err := updateStatusFromSource(ctx, repo, entityType, entityID, currentStatus, targetStatus)
	if err != nil && tx == nil {
		s.compensateAdvanceGuard(ctx, entityType, entityID, currentStatus, opts)
	}
	return err
}

// updateUnguardedStatus writes the target without the replay ledger.
func updateUnguardedStatus(ctx context.Context, repo EntityRepository, entityType models.EntityType, entityID int64, currentStatus, targetStatus string, conditional bool) error {
	if conditional {
		return updateStatusFromSource(ctx, repo, entityType, entityID, currentStatus, targetStatus)
	}
	if err := repo.UpdateStatus(ctx, entityID, targetStatus); err != nil {
		return fmt.Errorf("failed to update %s status: %w", entityType, err)
	}
	return nil
}

// updateStatusFromSource writes the target only while the entity is still at
// the observed source.
func updateStatusFromSource(ctx context.Context, repo EntityRepository, entityType models.EntityType, entityID int64, currentStatus, targetStatus string) error {
	updated, err := repo.UpdateStatusIfCurrent(ctx, entityID, currentStatus, targetStatus)
	if err != nil {
		return fmt.Errorf("failed to update %s status: %w", entityType, err)
	}
	if !updated {
		return ErrAdvanceGuardStaleFromStatus
	}
	return nil
}
