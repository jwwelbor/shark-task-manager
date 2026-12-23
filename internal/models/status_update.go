package models

import (
	"database/sql"
	"errors"
)

// ErrGuardedUpdateStale is returned by TaskRepository.StatusUpdateRaw/
// StatusUpdateRawWithTx when params.Guarded is true and the row's current
// status no longer matches params.OldStatus at the time of the UPDATE — i.e.
// the compare-and-swap lost the race or the caller's view of the current
// status was stale. Defined here (not in internal/repository/task) so the
// service layer can check for it via errors.Is without importing the
// concrete repository package.
var ErrGuardedUpdateStale = errors.New("task status update: current status no longer matches expected (guarded update stale)")

// ErrAdvanceGuardAlreadyConsumed reports that a replay-protection tuple was
// recorded already. It lives in models so services can use errors.Is without
// importing a concrete repository package.
var ErrAdvanceGuardAlreadyConsumed = errors.New("guarded advance already consumed")

// TaskDependencyStatusPolicy supplies workflow semantics to repository-owned
// atomic dependency mutations. A configured blocked phase uses BlockTarget
// for new holds and BlockedStatuses for stored holds, even when empty. Direct
// callers without a configured phase keep the documented legacy defaults.
type TaskDependencyStatusPolicy struct {
	TerminalStatuses       []string
	BlockedStatuses        []string
	BlockedPhaseConfigured bool
	BlockTarget            TaskStatus
	BlockTargetError       error
	ReopenStatus           TaskStatus
	UnblockedStatus        TaskStatus
}

// TaskDependencyChangeKind distinguishes a new hold from a release.
type TaskDependencyChangeKind string

const (
	TaskDependencyBlocked   TaskDependencyChangeKind = "blocked"
	TaskDependencyUnblocked TaskDependencyChangeKind = "unblocked"
)

// TaskDependencyChange identifies a dependent whose persisted state changed.
// Services use it to refresh affected aggregates and search documents.
type TaskDependencyChange struct {
	TaskID    int64
	TaskKey   string
	FeatureID int64
	Kind      TaskDependencyChangeKind
}

// TaskDependencyMutation retains the existing release-key order and the
// identities needed for transaction-owned aggregate maintenance.
type TaskDependencyMutation struct {
	UnblockedKeys []string
	Changes       []TaskDependencyChange
}

// TaskStatusTransition records an actual task status write inside a batch.
type TaskStatusTransition struct {
	TaskID    int64
	TaskKey   string
	FeatureID int64
	From      TaskStatus
	To        TaskStatus
}

// DependencyHoldSelectionError retains the task workflow diagnostic for a
// new dependency hold whose configured target cannot be selected.
type DependencyHoldSelectionError struct {
	Cause error
}

func (e *DependencyHoldSelectionError) Error() string { return e.Cause.Error() }
func (e *DependencyHoldSelectionError) Unwrap() error { return e.Cause }

// StatusUpdateParams contains all parameters for a raw (no-validation) status update.
// This struct is defined in the models package to avoid circular imports between
// the services and repository packages.
//
// Used by TaskRepository.StatusUpdateRaw() which performs an atomic status update
// without any business-logic validation (transitions, backward checks, etc.).
// All validation is expected to be done by the service layer before calling this.
type StatusUpdateParams struct {
	// TaskID is the database ID of the task to update.
	TaskID int64

	// NewStatus is the target status string.
	NewStatus TaskStatus

	// Agent is the optional agent performing the transition.
	Agent *string

	// Notes is optional notes for the transition.
	Notes *string

	// RejectionReason is optional reason for backward transitions.
	RejectionReason *string

	// DocumentPath is optional path to a related document.
	DocumentPath *string

	// Force indicates whether this is a forced transition (bypassing validation).
	Force bool

	// SkipHistory, when true, skips inserting an entity_history row (and
	// creating a premature rejection note with a stale/zero history ID) inside
	// TaskRepository.StatusUpdateRaw*. EntityService sets this when
	// EntityService.HasHistoryRepo() is true so every transition writes exactly
	// one entity_history row.
	SkipHistory bool

	// OldStatus is the current status before the transition (set by service layer).
	// This is used for history records and rejection notes.
	OldStatus string

	// TaskKey is the task key (e.g., "T-E07-F01-001"), used for auto-unblock logic.
	TaskKey string

	// StartedAt, CompletedAt, BlockedAt are current timestamp values from the task.
	// Used to determine whether timestamp columns need updating.
	StartedAt   sql.NullTime
	CompletedAt sql.NullTime
	BlockedAt   sql.NullTime

	// TerminalStatuses is the authoritative list of terminal task statuses,
	// used to decide (a) whether this transition finishes the task and should
	// therefore auto-unblock its dependents, and (b) whether each dependency of
	// a blocked dependent is satisfied. Callers should populate this from
	// workflow.Service.ForLevel(workflow.LevelTask).GetTerminalStatuses() so
	// custom workflows that rename terminal statuses keep working. When empty
	// the repository falls back to the historical hardcoded pair
	// (completed/archived) so callers that do not yet supply it keep working —
	// same contract as BugListFilters.TerminalStatuses and
	// ChangeCardRepoFilter.TerminalStatuses.
	TerminalStatuses []string

	// ExecutionStatuses and BlockedStatuses classify workflow phases for the
	// legacy started_at and blocked_at columns. TaskService resolves these from
	// the task workflow before handing this raw mutation to the repository.
	// Empty lists retain the historical behavior for direct repository callers.
	ExecutionStatuses []string
	BlockedStatuses   []string

	// BlockedPhaseConfigured makes an empty blocked phase authoritative.
	BlockedPhaseConfigured bool

	// DependencyBlockTarget and DependencyBlockTargetError carry the caller's
	// configured blocked-phase selection into an atomic regression cascade.
	DependencyBlockTarget      TaskStatus
	DependencyBlockTargetError error

	// UnblockedStatus is the workflow-resolved target used when all dependency
	// prerequisites are satisfied. An empty value retains the historical todo
	// fallback for direct repository callers.
	UnblockedStatus TaskStatus

	// Guarded, when true, makes the UPDATE conditional on the row's current
	// status still matching OldStatus (case-insensitive unless ExactSourceStatus
	// is set), evaluated atomically
	// as part of the single UPDATE statement rather than a separate read. Used
	// for advance_guard compare-and-swap semantics; see
	// TaskRepository.StatusUpdateRawWithTx and ErrGuardedUpdateStale.
	Guarded bool

	// ExactSourceStatus requires byte-for-byte source matching when Guarded is
	// set. Service transitions use the observed stored spelling for history.
	// Legacy guarded repository callers retain case-insensitive matching.
	ExactSourceStatus bool
}
