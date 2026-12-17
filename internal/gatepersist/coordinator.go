package gatepersist

import (
	"context"
	"database/sql"
	"fmt"

	"github.com/jwwelbor/shark-task-manager/internal/gaterun"
)

// Coordinator is the parent-owned GateResult persistence coordinator.
// Production callers wire DB (a *sql.DB implementing TxBeginner) so all notes,
// child kickbacks, and the main-entity transition commit atomically in one
// SQLite transaction while post-commit callbacks (FTS5 indexing, lease release)
// run only after tx.Commit() succeeds.
type Coordinator struct {
	// DB, when set, wraps all durable mutations (notes, kickbacks, main
	// transition) in one database transaction. Nil is supported for in-memory
	// unit-test doubles.
	DB         TxBeginner
	Notes      NoteWriter
	NoteReader NoteReader
	History    HistoryReader
	Validator  StatusValidator
	Transition Transitioner
	Status     StatusReader
	Lease      LeaseReleaser
	Identity   IdentityResolver

	ReworkRoutes    ReworkRouteResolver
	QuestionBlocker QuestionBlocker
	RoutedRework    RoutedReworkTransitioner
	ClaimVerifier   ClaimVerifier

	// Admission validates gate-specific evidence before durable writes.
	Admission func(context.Context, Request) error

	// BeforeTransition prepares/retains admission evidence immediately before
	// opening the persistence transaction. It runs pre-tx so filesystem/git
	// checks never hold a database write lock.
	BeforeTransition func(context.Context, Request) error
}

// NewCoordinator constructs a Coordinator with all required dependencies.
func NewCoordinator(notes NoteWriter, noteReader NoteReader, history HistoryReader, validator StatusValidator, transition Transitioner, status StatusReader, lease LeaseReleaser, identity IdentityResolver) *Coordinator {
	requireCoordinatorDependencies(notes, noteReader, history, validator, transition, status, lease, identity)
	coordinator := &Coordinator{
		Notes:      notes,
		NoteReader: noteReader,
		History:    history,
		Validator:  validator,
		Transition: transition,
		Status:     status,
		Lease:      lease,
		Identity:   identity,
	}
	if routes, ok := validator.(ReworkRouteResolver); ok {
		coordinator.ReworkRoutes = routes
	}
	if routed, ok := transition.(RoutedReworkTransitioner); ok {
		coordinator.RoutedRework = routed
	}
	return coordinator
}

// Persist validates req, checks entity_notes for an existing gate_summary note
// matching req.RunID (supporting idempotent replay and fail-closed digest
// conflict detection), runs pre-tx admission/kickback checks, executes all
// notes + child kickbacks + guarded main transition inside one database
// transaction, runs post-commit indexing callbacks, and releases the claim
// lease only when both RetirementConfirmed and RunConcluded hold.
func (c *Coordinator) Persist(ctx context.Context, req Request) (*Result, error) {
	if err := req.validate(); err != nil {
		return nil, err
	}
	digest, err := requestOperationDigest(req)
	if err != nil {
		return nil, fmt.Errorf("gatepersist: compute operation digest: %w", err)
	}
	ops := buildOperations(req.Result, summaryFrom(req.Gate, req.Result.Summary))
	completedSubIDs := suboperationIDs(ops, digest)

	replay, err := c.checkPreTxReplay(ctx, req, digest)
	if err != nil {
		return nil, err
	}
	if replay {
		return c.persistReplay(ctx, req, digest, completedSubIDs)
	}
	if err := c.preTxValidate(ctx, req); err != nil {
		return nil, err
	}
	if c.DB != nil {
		return c.persistFreshWithTx(ctx, req, digest, ops, completedSubIDs)
	}
	return c.persistFreshNoTx(ctx, req, digest, ops, completedSubIDs)
}

func (c *Coordinator) persistReplay(ctx context.Context, req Request, digest string, completedSubIDs []string) (*Result, error) {
	if c.DB != nil {
		return c.persistReplayWithTx(ctx, req, digest, completedSubIDs)
	}
	return c.persistReplayNoTx(ctx, req, digest, completedSubIDs)
}

// preTxValidate runs claim, admission, kickback, source-status, and evidence
// checks before BeginTx so filesystem/git operations never hold a SQLite lock.
func (c *Coordinator) preTxValidate(ctx context.Context, req Request) error {
	if err := c.verifyClaimSession(ctx, req); err != nil {
		return err
	}
	if err := c.runAdmissionCheck(ctx, req); err != nil {
		return err
	}
	kickbackTypes, err := validateKickbacks(ctx, req.Result.Kickbacks, req.EntityType, req.EntityKey, c.Validator, c.Identity)
	if err != nil {
		return err
	}
	if err := c.preflightKickbacks(ctx, req, kickbackTypes); err != nil {
		return err
	}
	if err := c.verifyPendingSourceStatus(ctx, req); err != nil {
		return err
	}
	if c.BeforeTransition != nil {
		if err := c.BeforeTransition(ctx, req); err != nil {
			return fmt.Errorf("gatepersist: prepare transition evidence: %w", err)
		}
	}
	return nil
}

func (c *Coordinator) runAdmissionCheck(ctx context.Context, req Request) error {
	if c.Admission == nil {
		return nil
	}
	if err := c.Admission(ctx, req); err != nil {
		return fmt.Errorf("gatepersist: admission rejected: %w", err)
	}
	return nil
}

func (c *Coordinator) checkPreTxReplay(ctx context.Context, req Request, digest string) (bool, error) {
	notes, err := c.NoteReader.ListNotes(ctx, req.EntityType, req.EntityKey, []string{noteTypeReview})
	if err != nil {
		return false, fmt.Errorf("gatepersist: read entity review notes: %w", err)
	}
	existing, found, err := FindRunSummaryNote(notes, req.RunID)
	if err != nil {
		return false, err
	}
	if !found {
		return false, nil
	}
	if err := verifyReplayDigest(req.RunID, existing.OperationDigest, digest); err != nil {
		return false, err
	}
	return true, nil
}

func (c *Coordinator) persistReplayWithTx(ctx context.Context, req Request, digest string, completedSubIDs []string) (*Result, error) {
	tx, err := c.DB.BeginTx(ctx, nil)
	if err != nil {
		return nil, fmt.Errorf("gatepersist: begin replay transaction: %w", err)
	}
	defer func() { _ = tx.Rollback() }()

	if err := c.verifyReplayInTx(ctx, tx, req, digest); err != nil {
		return nil, err
	}
	if err := c.verifyClaimSessionWithTx(ctx, tx, req); err != nil {
		return nil, err
	}
	result := replayResult(digest, completedSubIDs, req)
	if err := c.verifyTargetStatusWithTx(ctx, tx, req); err != nil {
		return nil, err
	}
	if err := tx.Commit(); err != nil {
		return nil, fmt.Errorf("gatepersist: commit replay transaction: %w", err)
	}
	if err := c.retire(ctx, req, result); err != nil {
		return nil, err
	}
	return result, nil
}

func (c *Coordinator) persistReplayNoTx(ctx context.Context, req Request, digest string, completedSubIDs []string) (*Result, error) {
	if err := c.verifyClaimSession(ctx, req); err != nil {
		return nil, err
	}
	result := replayResult(digest, completedSubIDs, req)
	if err := c.verifyTargetStatus(ctx, req); err != nil {
		return nil, err
	}
	if err := c.retire(ctx, req, result); err != nil {
		return nil, err
	}
	return result, nil
}

func (c *Coordinator) persistFreshWithTx(ctx context.Context, req Request, digest string, ops []operation, completedSubIDs []string) (*Result, error) {
	tx, err := c.DB.BeginTx(ctx, nil)
	if err != nil {
		return nil, fmt.Errorf("gatepersist: begin persistence transaction: %w", err)
	}
	defer func() { _ = tx.Rollback() }()

	alreadyApplied, err := c.checkInTxReplay(ctx, tx, req, digest)
	if err != nil {
		return nil, err
	}
	if err := c.verifyClaimSessionWithTx(ctx, tx, req); err != nil {
		return nil, err
	}
	if alreadyApplied {
		return c.finishReplayInTx(ctx, tx, req, digest, completedSubIDs)
	}
	result, postCommit, err := c.applyFreshInTx(ctx, tx, req, digest, ops, completedSubIDs)
	if err != nil {
		return nil, err
	}
	if err := tx.Commit(); err != nil {
		return nil, fmt.Errorf("gatepersist: commit persistence transaction: %w", err)
	}
	runPostCommitHooks(postCommit)
	if err := c.retire(ctx, req, result); err != nil {
		return nil, err
	}
	return result, nil
}

func (c *Coordinator) finishReplayInTx(ctx context.Context, tx *sql.Tx, req Request, digest string, completedSubIDs []string) (*Result, error) {
	result := replayResult(digest, completedSubIDs, req)
	if err := c.verifyTargetStatusWithTx(ctx, tx, req); err != nil {
		return nil, err
	}
	if err := tx.Commit(); err != nil {
		return nil, fmt.Errorf("gatepersist: commit replay transaction: %w", err)
	}
	if err := c.retire(ctx, req, result); err != nil {
		return nil, err
	}
	return result, nil
}

func (c *Coordinator) applyFreshInTx(ctx context.Context, tx *sql.Tx, req Request, digest string, ops []operation, completedSubIDs []string) (*Result, []func(), error) {
	if _, err := validateKickbacksWithTx(ctx, tx, req.Result.Kickbacks, req.EntityType, req.EntityKey, c.Validator, c.Identity); err != nil {
		return nil, nil, err
	}
	if err := c.verifyPendingSourceStatusWithTx(ctx, tx, req); err != nil {
		return nil, nil, err
	}
	var postCommit []func()
	for _, op := range ops {
		hooks, err := c.applyOperationWithTx(ctx, tx, op, op.suboperationID(digest), digest, req)
		if err != nil {
			return nil, nil, err
		}
		postCommit = append(postCommit, hooks...)
	}
	result := &Result{
		OperationDigest:        digest,
		CompletedSuboperations: completedSubIDs,
		PersistenceComplete:    true,
		ToStatus:               req.TargetStatus,
	}
	hooks, err := c.applyMainTransitionWithTx(ctx, tx, req, result)
	if err != nil {
		return nil, nil, err
	}
	result.TransitionApplied = true
	return result, append(postCommit, hooks...), nil
}

func runPostCommitHooks(hooks []func()) {
	for _, fn := range hooks {
		if fn != nil {
			fn()
		}
	}
}

func (c *Coordinator) persistFreshNoTx(ctx context.Context, req Request, digest string, ops []operation, completedSubIDs []string) (*Result, error) {
	for _, op := range ops {
		subID := op.suboperationID(digest)
		if err := c.applyOperation(ctx, op, subID, digest, req); err != nil {
			return nil, err
		}
	}
	result := &Result{
		OperationDigest:        digest,
		CompletedSuboperations: completedSubIDs,
		PersistenceComplete:    true,
		ToStatus:               req.TargetStatus,
	}
	if err := c.applyMainTransition(ctx, req, result); err != nil {
		return nil, err
	}
	result.TransitionApplied = true
	if err := c.retire(ctx, req, result); err != nil {
		return nil, err
	}
	return result, nil
}

func suboperationIDs(ops []operation, digest string) []string {
	ids := make([]string, 0, len(ops))
	for _, op := range ops {
		ids = append(ids, op.suboperationID(digest))
	}
	return ids
}

func replayResult(digest string, completedSubIDs []string, req Request) *Result {
	return &Result{
		OperationDigest:        digest,
		CompletedSuboperations: completedSubIDs,
		PersistenceComplete:    true,
		TransitionApplied:      true,
		FromStatus:             req.SourceStatus,
		ToStatus:               req.TargetStatus,
		Transitioned:           false,
	}
}

func verifyReplayDigest(runID, existingDigest, incomingDigest string) error {
	if existingDigest != incomingDigest {
		return fmt.Errorf("gatepersist: run %s: %w", runID, &gaterun.ConflictError{
			Field:    "operation_digest",
			Existing: existingDigest,
			Incoming: incomingDigest,
		})
	}
	return nil
}

func requireCoordinatorDependencies(notes NoteWriter, noteReader NoteReader, history HistoryReader, validator StatusValidator, transition Transitioner, status StatusReader, lease LeaseReleaser, identity IdentityResolver) {
	switch {
	case notes == nil:
		panic("gatepersist: NewCoordinator requires a non-nil NoteWriter")
	case noteReader == nil:
		panic("gatepersist: NewCoordinator requires a non-nil NoteReader")
	case history == nil:
		panic("gatepersist: NewCoordinator requires a non-nil HistoryReader")
	case validator == nil:
		panic("gatepersist: NewCoordinator requires a non-nil StatusValidator")
	case transition == nil:
		panic("gatepersist: NewCoordinator requires a non-nil Transitioner")
	case status == nil:
		panic("gatepersist: NewCoordinator requires a non-nil StatusReader")
	case lease == nil:
		panic("gatepersist: NewCoordinator requires a non-nil LeaseReleaser")
	case identity == nil:
		panic("gatepersist: NewCoordinator requires a non-nil IdentityResolver")
	}
}
