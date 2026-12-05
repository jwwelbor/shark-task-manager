package gatepersist

import (
	"bytes"
	"context"
	"fmt"
	"log/slog"

	"github.com/jwwelbor/shark-task-manager/internal/gaterun"
	"github.com/jwwelbor/shark-task-manager/internal/models"
)

// Coordinator is the T-E34-F05-003 parent-owned persistence coordinator. All
// side effects go through its injected interfaces; Coordinator itself never
// touches a database.
type Coordinator struct {
	Notes      NoteWriter
	NoteReader NoteReader
	History    HistoryReader
	Validator  StatusValidator
	Transition Transitioner
	Status     StatusReader
	Lease      LeaseReleaser
	// Identity is the authoritative, repository-backed "same entity" check
	// validateKickbacks uses for its round-12 self-kickback comparison (see
	// IdentityResolver's doc comment). Required, not optional: unlike
	// ClaimVerifier's TOCTOU re-check (a NEW protection where nil safely
	// reproduces prior behavior), a nil Identity here would silently fall
	// back to the Normalize-only comparison round 12 proved insufficient —
	// a documented path back to the exact vulnerability being fixed.
	Identity IdentityResolver

	// ReworkRoutes, QuestionBlocker, and RoutedRework are required whenever a
	// GateResult carries child kickbacks. The routed transitioner is the only
	// path allowed to apply those child state changes.
	ReworkRoutes    ReworkRouteResolver
	QuestionBlocker QuestionBlocker
	RoutedRework    RoutedReworkTransitioner

	// ClaimVerifier, when set, re-verifies Request.Session's claim ownership
	// immediately after Persist acquires the per-run lock (UAT round-2
	// Finding 1). See its doc comment (interfaces.go) for why this is a
	// separate, optional field rather than a NewCoordinator parameter: it
	// defaults to nil so every existing caller/test keeps today's behavior
	// unchanged, and production wiring (internal/cli/commands.buildGateCoordinator)
	// sets it explicitly.
	ClaimVerifier ClaimVerifier

	// Admission validates gate-specific evidence before durable writes. It is
	// optional for existing contracts and runs under the parent run lock.
	Admission func(context.Context, Request) error

	// BeforeTransition can retain admission evidence under the already-bound
	// run identity immediately before a pending transition. It must be
	// idempotent and must not mutate workflow state.
	BeforeTransition func(context.Context, Request) error
}

// NewCoordinator constructs a Coordinator. Every dependency is required —
// this coordinator is the only caller of note/kickback/transition/release
// APIs for a gate result (per its component-boundary contract), so a
// missing dependency is a wiring bug that must fail at construction, not
// silently degrade at persist time.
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

// Persist runs the full REQ-F-002/REQ-F-003 sequence for req: acquire the
// per-run lock, create-once the accepted result, initialize or verify the
// replay identity of the operation state, validate every kickback's
// target-entity workflow membership, reconcile and apply the six-step
// persistence order (skipping already-completed suboperations), apply the
// guarded main-entity transition exactly once, and release the lease only
// once BOTH RetirementConfirmed and RunConcluded are set (see their doc
// comments on Request: worker-process retirement and run-conclusion are
// deliberately distinct signals — this coordinator does not infer one from
// the other, nor trust a caller that conflates them).
//
// Persist is safe to call again for the same run_id (see gaterun's
// create-once/atomic-replace sidecar contract): a resumed call with an
// identical Request completes whatever remains; a call with a differently-
// digested Request under the same run_id fails closed
// (gaterun.VerifyResumeIdentity / gaterun.IsConflict).
func (c *Coordinator) Persist(ctx context.Context, req Request) (*Result, error) {
	if err := req.validate(); err != nil {
		return nil, err
	}

	lock, err := c.acquireLock(req)
	if err != nil {
		return nil, err
	}
	defer func() {
		if releaseErr := lock.Release(); releaseErr != nil {
			slog.Warn("release gate persistence lock", "run_id", req.RunID, "error", releaseErr)
		}
	}()

	digest, kickbackEntityTypes, state, err := c.prepareAdmittedRun(ctx, req)
	if err != nil {
		return nil, err
	}

	ops := buildOperations(req.Result, summaryFrom(req.Gate, req.Result.Summary))
	result := &Result{OperationDigest: digest}

	if state.PersistenceState == gaterun.PersistenceStatePending {
		if err := c.reconcileAndApplyOperations(ctx, req, state, ops, digest, kickbackEntityTypes); err != nil {
			return nil, err
		}
	}

	result.CompletedSuboperations = append([]string(nil), state.CompletedSuboperationIDs...)
	result.PersistenceComplete = state.PersistenceState == gaterun.PersistenceStateComplete || state.PersistenceState == gaterun.PersistenceStateTransitioned

	if err := c.applyGuardedTransition(ctx, req, state, result); err != nil {
		return nil, err
	}
	result.ToStatus = req.TargetStatus
	result.TransitionApplied = state.PersistenceState == gaterun.PersistenceStateTransitioned

	if err := c.retire(req, state, result, ctx); err != nil {
		return nil, err
	}

	return result, nil
}

// prepareAdmittedRun keeps claim and evidence checks under the run lock and
// before the first coordinator-owned durable write.
func (c *Coordinator) prepareAdmittedRun(ctx context.Context, req Request) (string, map[string]models.EntityType, *gaterun.OperationState, error) {
	if err := c.verifyClaimSession(ctx, req); err != nil {
		return "", nil, nil, err
	}
	if err := c.requireResearchResultIdentity(req); err != nil {
		return "", nil, nil, err
	}
	if err := c.admitBeforeWrites(ctx, req); err != nil {
		return "", nil, nil, err
	}
	digest, kickbacks, state, err := c.initializeRun(ctx, req)
	if err != nil {
		return "", nil, nil, err
	}
	if err := c.markBoundAdmission(req, state); err != nil {
		return "", nil, nil, err
	}
	return digest, kickbacks, state, nil
}

// admitBeforeWrites revalidates new and not-yet-applied operations. A replay
// that has already reached its target must be allowed to finish retirement even
// if evidence has since changed, but only after verifying all durable identity
// and result bytes. Persist will perform its normal reconciliation afterwards.
func (c *Coordinator) admitBeforeWrites(ctx context.Context, req Request) error {
	if c.Admission == nil {
		return nil
	}
	state, exists, err := gaterun.LoadOperationState(req.RunDir)
	if err != nil {
		return fmt.Errorf("gatepersist: admission load state: %w", err)
	}
	if exists {
		if err := verifyAdmissionReplay(req, state); err != nil {
			return fmt.Errorf("gatepersist: verify replay identity for run %s: %w", req.RunID, err)
		}
		applied, err := c.admissionReplayApplied(ctx, req, state)
		if err != nil {
			return err
		}
		if applied {
			return nil
		}
	}
	if err := c.Admission(ctx, req); err != nil {
		return fmt.Errorf("gatepersist: admission rejected: %w", err)
	}
	return nil
}
func verifyAdmissionReplay(req Request, state *gaterun.OperationState) error {
	digest, err := requestOperationDigest(req)
	if err != nil {
		return err
	}
	if err := gaterun.VerifyResumeIdentity(state, req.EntityKey, string(req.EntityType), req.SourceStatus, digest); err != nil {
		return err
	}
	identity, found, err := gaterun.ReadIdentity(req.RunDir)
	if err != nil {
		return err
	}
	if !found {
		return fmt.Errorf("gatepersist: admission replay identity missing")
	}
	want := gaterun.RunIdentity{RunID: req.RunID, EntityKey: req.EntityKey, EntityType: string(req.EntityType), SourceStatus: req.SourceStatus, Gate: req.Gate, OperationDigest: digest, EvidenceRoot: req.EvidenceRoot, PlanRoot: req.PlanRoot, PlanCommit: req.PlanCommit, PlanBlob: req.PlanBlob}
	if identity.RunID != req.RunID {
		return fmt.Errorf("gatepersist: admission replay run identity mismatch")
	}
	if err := gaterun.VerifyRunIdentity(identity, want); err != nil {
		return err
	}
	stored, found, err := gaterun.ReadResult(req.RunDir)
	if err != nil {
		return err
	}
	if !found || !bytes.Equal(stored, req.EnvelopeJSON) {
		return fmt.Errorf("gatepersist: admission replay result mismatch")
	}
	return nil
}
func (c *Coordinator) admissionReplayApplied(ctx context.Context, req Request, state *gaterun.OperationState) (bool, error) {
	if state.PersistenceState != gaterun.PersistenceStateTransitioned && state.PersistenceState != gaterun.PersistenceStateComplete {
		return false, nil
	}
	current, err := c.Status.CurrentStatus(ctx, req.EntityType, req.EntityKey)
	if err != nil {
		return false, fmt.Errorf("gatepersist: admission read status: %w", err)
	}
	if state.PersistenceState == gaterun.PersistenceStateTransitioned {
		if !c.sameStatus(req.EntityType, current, req.TargetStatus) {
			return false, fmt.Errorf("gatepersist: admission replay target diverged")
		}
		return true, nil
	}
	if !c.sameStatus(req.EntityType, req.SourceStatus, req.TargetStatus) && c.sameStatus(req.EntityType, current, req.TargetStatus) {
		return true, c.requireBoundTransition(ctx, req, state)
	}
	if !c.sameStatus(req.EntityType, current, req.SourceStatus) {
		return false, fmt.Errorf("gatepersist: admission replay source diverged")
	}
	return false, nil
}

// acquireLock acquires the per-run lock guarding the whole Persist critical
// section, applying Request.LockTimeout (or gaterun.DefaultLockTimeout when
// unset).
func (c *Coordinator) acquireLock(req Request) (*gaterun.RunLock, error) {
	lockTimeout := req.LockTimeout
	if lockTimeout <= 0 {
		lockTimeout = gaterun.DefaultLockTimeout
	}
	lock, err := gaterun.AcquireRunLock(req.RunDir, lockTimeout)
	if err != nil {
		return nil, fmt.Errorf("gatepersist: acquire run lock: %w", err)
	}
	return lock, nil
}

// initializeRun computes this call's operation digest, durably binds the
// run's replay identity, validates every kickback's target-entity workflow
// membership, create-once-writes the accepted result, and loads (or
// initializes) the operation state — the full REQ-F-003 setup that must
// happen exactly once, in this order, before any suboperation is applied.
func (c *Coordinator) initializeRun(ctx context.Context, req Request) (digest string, kickbackEntityTypes map[string]models.EntityType, state *gaterun.OperationState, err error) {
	// The operation digest is computed here — BEFORE CreateIdentity — so
	// identity.json's OperationDigest and the OperationDigest this call will
	// later pass to NewOperationState/VerifyResumeIdentity are always the
	// SAME computed value for the same call. This is one computation reused
	// twice, not two independent digest computations that could drift.
	digest, err = requestOperationDigest(req)
	if err != nil {
		return "", nil, nil, fmt.Errorf("gatepersist: compute operation digest: %w", err)
	}

	state, exists, err := gaterun.LoadOperationState(req.RunDir)
	if err != nil {
		return "", nil, nil, fmt.Errorf("gatepersist: load operation state: %w", err)
	}

	// Resolve identity and basic workflow membership before accepting a new
	// immutable result. Route and Question preflight also happen before a new
	// result is accepted. Existing operation states defer route checks until
	// reconciliation has identified already-applied kickbacks, so replay never
	// resolves an applied child from its new live status.
	kickbackEntityTypes, err = validateKickbacks(ctx, req.Result.Kickbacks, req.EntityType, req.EntityKey, c.Validator, c.Identity)
	if err != nil {
		return "", nil, nil, err
	}
	if !exists {
		if err := c.preflightKickbacks(ctx, req, kickbackEntityTypes, nil, digest); err != nil {
			return "", nil, nil, err
		}
	}

	// Bind replay identity only after a fresh result has passed every route
	// and Question preflight. The identity must still precede result.json so a
	// resumed or conflicting result is checked against its durable owner.
	if err := bindRunIdentity(req, digest); err != nil {
		return "", nil, nil, err
	}

	if _, err := gaterun.CreateResult(req.RunDir, []byte(req.EnvelopeJSON)); err != nil {
		return "", nil, nil, err
	}

	state, err = initializeOrVerifyState(req, state, exists, digest)
	if err != nil {
		return "", nil, nil, err
	}

	return digest, kickbackEntityTypes, state, nil
}

// reconcileAndApplyOperations reconciles already-completed suboperations
// (a resumed call may find some already applied at the target store) and
// then applies every suboperation still pending, saving state after each
// step so a crash mid-loop resumes from the last completed suboperation
// rather than repeating already-applied writes.
func (c *Coordinator) reconcileAndApplyOperations(ctx context.Context, req Request, state *gaterun.OperationState, ops []operation, digest string, kickbackEntityTypes map[string]models.EntityType) error {
	rec := &reconciler{
		noteReader:       c.NoteReader,
		historyReader:    c.History,
		mainEntityType:   req.EntityType,
		mainEntityKey:    req.EntityKey,
		kickbackEntities: kickbackEntityTypes,
		ops:              ops,
		operationDigest:  digest,
		normalizeStatus:  c.normalizeHistoryStatus,
	}
	changed, err := gaterun.ReconcileCompletedSuboperations(ctx, rec, state)
	if err != nil {
		return err
	}
	if changed {
		if err := state.Save(req.RunDir); err != nil {
			return fmt.Errorf("gatepersist: save reconciled operation state: %w", err)
		}
	}
	if err := c.preflightKickbacks(ctx, req, kickbackEntityTypes, state, digest); err != nil {
		return err
	}

	if err := c.applyPendingOperations(ctx, req, state, ops, digest); err != nil {
		return err
	}

	if err := state.MarkPersistenceComplete(); err != nil {
		return err
	}
	if err := state.Save(req.RunDir); err != nil {
		return fmt.Errorf("gatepersist: save operation state after persistence complete: %w", err)
	}
	return nil
}

// requireCoordinatorDependencies panics on a missing dependency: that is a
// wiring bug that must fail at construction.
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

// bindRunIdentity durably binds the run's replay identity.
func bindRunIdentity(req Request, digest string) error {
	if _, err := gaterun.CreateIdentity(req.RunDir, gaterun.RunIdentity{
		RunID:           req.RunID,
		EntityKey:       req.EntityKey,
		EntityType:      string(req.EntityType),
		SourceStatus:    req.SourceStatus,
		Gate:            req.Gate,
		OperationDigest: digest,
		EvidenceRoot:    req.EvidenceRoot,
		PlanRoot:        req.PlanRoot,
		PlanCommit:      req.PlanCommit,
		PlanBlob:        req.PlanBlob,
	}); err != nil {
		return fmt.Errorf("gatepersist: bind run identity: %w", err)
	}
	return nil
}

// applyPendingOperations applies every suboperation not yet completed.
func (c *Coordinator) applyPendingOperations(ctx context.Context, req Request, state *gaterun.OperationState, ops []operation, digest string) error {
	for _, op := range ops {
		subID := op.suboperationID(digest)
		if state.HasCompleted(subID) {
			continue
		}
		if err := c.applyOperation(ctx, op, subID, digest, req); err != nil {
			return err
		}
		state.AddCompletedSuboperation(subID)
		if err := state.Save(req.RunDir); err != nil {
			return fmt.Errorf("gatepersist: save operation state after suboperation %s: %w", subID, err)
		}
	}
	return nil
}

// initializeOrVerifyState creates the operation state for a first call and
// verifies the replay identity of an existing one.
func initializeOrVerifyState(req Request, state *gaterun.OperationState, exists bool, digest string) (*gaterun.OperationState, error) {
	if !exists {
		// Entity identity here (req.EntityKey/req.EntityType) is no longer
		// established solely from THIS call's Request (the UAT-3-1 gap): the
		// CreateIdentity call above already durably bound req.RunID to
		// req.EntityKey/EntityType before CreateResult ever ran, and fails
		// closed with *ConflictError if a prior call already bound this
		// run_id to a DIFFERENT entity — so reaching this branch at all
		// means req.EntityKey/EntityType is either this run_id's first
		// binding or already matches its one durable owner. This closes the
		// window run_resume.go's resumeGateIngestForUninitializedState used
		// to accept as risk: a caller naming a DIFFERENT entity's run_id that
		// crashed in the create-once-result/before-state-init window now
		// fails at CreateIdentity, before this state is ever initialized.
		state = gaterun.NewOperationState(req.RunID, req.EntityKey, string(req.EntityType), req.SourceStatus, req.Gate, digest)
		if err := state.Save(req.RunDir); err != nil {
			return nil, fmt.Errorf("gatepersist: initialize operation state: %w", err)
		}
	} else if err := gaterun.VerifyResumeIdentity(state, req.EntityKey, string(req.EntityType), req.SourceStatus, digest); err != nil {
		return nil, err
	}
	return state, nil
}
