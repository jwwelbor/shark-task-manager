package gatepersist

import (
	"context"
	"database/sql"
	"time"

	"github.com/jwwelbor/shark-task-manager/internal/models"
	"github.com/jwwelbor/shark-task-manager/internal/services"
)

// TxBeginner starts a database transaction for Coordinator.Persist.
type TxBeginner interface {
	BeginTx(ctx context.Context, opts *sql.TxOptions) (*sql.Tx, error)
}

// NoteTxWriter writes notes inside a caller-owned transaction and returns an
// optional post-commit callback (e.g. FTS5 indexing) to run after Commit.
type NoteTxWriter interface {
	AddNoteForSessionWithTx(ctx context.Context, tx *sql.Tx, entityType models.EntityType, entityKey, noteType, content, createdBy, metadata, sessionID string, ttl time.Duration) (*models.EntityNote, func(), error)
	AddNoteWithMetadataWithTx(ctx context.Context, tx *sql.Tx, entityType models.EntityType, entityKey, noteType, content, createdBy, metadata string) (*models.EntityNote, func(), error)
}

// NoteTxReader reads entity notes inside a caller-owned transaction.
type NoteTxReader interface {
	ListNotesWithTx(ctx context.Context, tx *sql.Tx, entityType models.EntityType, entityKey string, noteTypes []string) ([]*models.EntityNote, error)
}

// NoteWriter creates one typed, metadata-bearing note on an entity. Its
// signature matches *services.NoteService.AddNoteWithMetadata exactly, so
// that concrete service satisfies this interface with no adapter needed.
type NoteWriter interface {
	AddNoteWithMetadata(ctx context.Context, entityType models.EntityType, entityKey string, noteType string, content string, createdBy string, metadata string) (*models.EntityNote, error)
}

// NoteReader lists notes on an entity, optionally filtered by type. Its
// signature matches *services.NoteService.ListNotes exactly.
type NoteReader interface {
	ListNotes(ctx context.Context, entityType models.EntityType, entityKey string, noteTypes []string) ([]*models.EntityNote, error)
}

// HistoryReader lists an entity's status-transition history. Its signature
// matches *services.EntityHistoryService.GetHistory exactly.
type HistoryReader interface {
	GetHistory(ctx context.Context, entityType models.EntityType, entityKey string) ([]*models.EntityHistory, error)
}

// StatusValidator reports whether status is a status/outcome defined in
// entityType's own configured workflow. This is the target-entity
// workflow-membership check for Kickback.TargetStatus that
// internal/gateresult's package doc explicitly defers to this coordinator.
type StatusValidator interface {
	IsValidStatus(entityType models.EntityType, status string) bool
}

// ReworkRouteResolver resolves the review outcome key through the target
// entity's current-step rework_outcomes map.
type ReworkRouteResolver interface {
	ResolveReworkOutcome(entityType models.EntityType, fromStatus, outcomeKey string) (string, error)
}

// QuestionBlocker checks the existing direct question_blocks gate for a
// target entity.
type QuestionBlocker interface {
	Check(ctx context.Context, entityType models.EntityType, entityKey string) (*services.QuestionBlock, error)
}

// RoutedReworkTransitioner applies review kickbacks through the dedicated
// routed-rework service path. Implementations must bind the parent lease
// verification to the child mutation transaction.
type RoutedReworkTransitioner interface {
	SupportsReviewReworkTarget(entityType models.EntityType) bool
	TransitionReviewRework(ctx context.Context, entityType models.EntityType, entityKey, outcomeKey, targetAssertion, reason, agent string, parent services.ParentLeaseAuthority) (fromStatus string, transitioned bool, err error)
}

// TransitionGuard carries the replay-protection tuple a parent-owned
// transition must supply so services.EntityService's advance_guard can
// engage (session id, the expected pre-transition status, and the semantic
// outcome driving the transition). It mirrors
// internal/runner/controller.go's guardedTransitionOptions helper for this
// package's own caller shape: gatepersist has no *services.NextStatusInfo
// to resolve an outcome name from, so callers supply Outcome directly
// (Request.OutcomeKey — the worker's own recommended_outcome, the same
// workflow-outcome-name role guardedTransitionOptions resolves for the
// runner's dispatch-loop transitions).
//
// GuardAdvance is set unconditionally true by every caller in this package,
// exactly as guardedTransitionOptions does — services.EntityService itself
// ANDs it with the configured advance_guard.enabled flag
// (shouldUseAdvanceGuard), so a legacy/unguarded deployment is unaffected
// and this package never needs its own copy of that config decision.
type TransitionGuard struct {
	SessionID         string
	FromStatus        string
	Outcome           string
	AdmissionVerified bool
	ResearchRoot      string
}

// Transitioner applies a workflow status transition to one entity, recording
// reason and agent on its audit trail. It must be idempotent: calling it
// again when the entity is already at targetStatus must succeed with
// transitioned=false rather than erroring (this is how the coordinator
// "verifies an already-applied identical target" without a second read
// path — see EntityService.TransitionStatus's step-2 idempotency check,
// which the default adapter delegates to).
type Transitioner interface {
	Transition(ctx context.Context, entityType models.EntityType, entityKey, targetStatus, reason, agent string, guard TransitionGuard) (fromStatus string, transitioned bool, err error)
}

// LeaseReleaser releases the parent's claim/lease session on an entity. Its
// signature matches *services.ClaimService.Release exactly.
type LeaseReleaser interface {
	Release(ctx context.Context, entityType, entityKey, sessionID, outcome string, force bool) (bool, error)
}

// StatusReader reads an entity's current live status. It is used only on
// the already-transitioned resume path (state.PersistenceState ==
// gaterun.PersistenceStateTransitioned): architecture.md step 8 requires
// that path to "verify the expected live target state" without repeating
// the transition call, so this coordinator never trusts Transitioner's own
// idempotency to stand in for that verification once a transition is
// already durably recorded applied.
type StatusReader interface {
	CurrentStatus(ctx context.Context, entityType models.EntityType, entityKey string) (string, error)
}

// IdentityResolver resolves an entity key to the database row it identifies
// (its primary key), via the SAME repository-backed key resolution
// production transitions use (registry.GetRepository(entityType).GetByKey).
// This is the authoritative "same entity" check for kickback self-target
// validation (code-review round 12 finding): keys.KeyService.Normalize is a
// SYNTACTIC-ONLY canonicalization with no database access, so it cannot
// fold every alias production resolution folds. In particular a feature's
// bare suffix form ("F05") has no epic context for Normalize to fold into
// its full form ("E34-F05"), but FeatureRepository.GetByKey's suffix-match
// resolves both to the same row — a gap Normalize-only comparison (still
// used as a cheap first-pass reject, see gateresult.ValidateRole and
// validateKickbacks' own defense-in-depth check) cannot catch. A caller
// that needs "is this the same entity production would resolve it to"
// MUST go through IdentityResolver rather than key-string comparison alone.
type IdentityResolver interface {
	ResolveEntityID(ctx context.Context, entityType models.EntityType, entityKey string) (int64, error)
}

// RoutedReworkTxTransitioner applies review kickbacks inside a caller-owned
// transaction, returning post-commit callbacks (e.g. FTS5 indexing).
type RoutedReworkTxTransitioner interface {
	TransitionReviewReworkWithTx(ctx context.Context, tx *sql.Tx, entityType models.EntityType, entityKey, outcomeKey, targetAssertion, reason, agent string, parent services.ParentLeaseAuthority) (fromStatus string, transitioned bool, postCommit []func(), err error)
}

// TransitionerTx applies the main-entity status transition inside a
// caller-owned transaction, returning post-commit callbacks.
type TransitionerTx interface {
	TransitionWithTx(ctx context.Context, tx *sql.Tx, entityType models.EntityType, entityKey, targetStatus, reason, agent string, guard TransitionGuard) (fromStatus string, transitioned bool, postCommit []func(), err error)
}

// IdentityTxResolver resolves an entity ID inside a caller-owned transaction.
type IdentityTxResolver interface {
	ResolveEntityIDWithTx(ctx context.Context, tx *sql.Tx, entityType models.EntityType, entityKey string) (int64, error)
}

// StatusTxReader reads an entity's alias-normalized current status inside tx.
type StatusTxReader interface {
	CurrentStatusWithTx(ctx context.Context, tx *sql.Tx, entityType models.EntityType, entityKey string) (string, error)
}

// ClaimTxVerifier verifies claim ownership inside a caller-owned transaction.
type ClaimTxVerifier interface {
	VerifySessionWithTx(ctx context.Context, tx *sql.Tx, entityType models.EntityType, entityKey, sessionID string) error
}

// ClaimVerifier re-verifies that Request.Session.ID still names the ACTIVE
// claim/lease session on Request.EntityKey. Persist calls this immediately
// after acquiring the per-run lock and before any mutating write (UAT
// round-2 Finding 1, T-E34-F05-004 rework round 4): the CLI-level
// authorization gate (run.go's verifyClaimSession) is checked exactly once,
// at the top of the command, before the envelope file is read and before
// this coordinator is even constructed. A claim that expires via TTL, or is
// force-reclaimed by another process, in the window between that check and
// Persist's actual writes would otherwise still have the stale session's
// writes applied. Folding the re-check into the same critical section the
// per-run file lock (gaterun.AcquireRunLock) already uses to serialize this
// run_id's writes narrows that window as far as the existing lock
// discipline supports, without requiring a new distributed-lock primitive.
//
// A nil Coordinator.ClaimVerifier skips this re-check entirely, preserving
// today's single-check behavior for every existing caller/test that never
// wires one; production callers that hold a claim/lease system (Rider's
// --apply-result/--resume-run surfaces) must set it.
//
// Its method set matches *services.ClaimService's Get/TTL methods exactly,
// so that concrete service satisfies this interface with no adapter
// needed.
type ClaimVerifier interface {
	Get(ctx context.Context, entityType, entityKey string) (*models.EntityClaim, error)
	TTL() time.Duration
}
