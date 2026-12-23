package task

import (
	"context"
	"database/sql"
	"fmt"
	"time"

	"github.com/jwwelbor/shark-task-manager/internal/config"
	"github.com/jwwelbor/shark-task-manager/internal/models"
)

// StatusUpdateRaw performs an atomic status update without any business-logic validation.
// All validation (transition validity, backward transition checks, reason requirements)
// must be performed by the calling service layer BEFORE invoking this method.
//
// This method performs the following in a single transaction:
//   - Updates the task status and relevant timestamps (started_at, completed_at, blocked_at)
//   - Creates an entity_history record (unless params.SkipHistory is true)
//   - Optionally creates a rejection note (when RejectionReason is non-empty and params.SkipHistory is false)
//   - Auto-unblocks dependent tasks when transitioning to completed/archived
//
// Returns the list of auto-unblocked task keys.
func (r *TaskRepository) StatusUpdateRaw(ctx context.Context, params models.StatusUpdateParams) ([]string, error) {
	result, err := r.StatusUpdateRawDetailed(ctx, params)
	return result.UnblockedKeys, err
}

// StatusUpdateRawDetailed returns dependent identities alongside the legacy
// ordered unblock keys, allowing callers to maintain affected aggregates.
func (r *TaskRepository) StatusUpdateRawDetailed(ctx context.Context, params models.StatusUpdateParams) (models.TaskDependencyMutation, error) {
	var empty models.TaskDependencyMutation
	// Start transaction
	tx, err := r.db.BeginTxContext(ctx)
	if err != nil {
		return empty, fmt.Errorf("failed to begin transaction: %w", err)
	}
	defer func() { _ = tx.Rollback() }()

	result, err := r.StatusUpdateRawDetailedWithTx(ctx, tx, params)
	if err != nil {
		return empty, err
	}

	// Commit transaction
	if err := tx.Commit(); err != nil {
		return empty, fmt.Errorf("failed to commit transaction: %w", err)
	}

	return result, nil
}

// StatusUpdateRawWithTx performs the raw status update within a caller-provided transaction.
// This allows the service layer to own the transaction boundary when multiple repository
// operations must be atomic. All validation must be performed by the caller before invoking
// this method.
//
// Returns the list of auto-unblocked task keys.
func (r *TaskRepository) StatusUpdateRawWithTx(ctx context.Context, tx *sql.Tx, params models.StatusUpdateParams) ([]string, error) {
	result, err := r.StatusUpdateRawDetailedWithTx(ctx, tx, params)
	return result.UnblockedKeys, err
}

// StatusUpdateRawDetailedWithTx performs the status and dependency mutations
// in the caller's transaction and reports each changed dependent.
func (r *TaskRepository) StatusUpdateRawDetailedWithTx(ctx context.Context, tx *sql.Tx, params models.StatusUpdateParams) (models.TaskDependencyMutation, error) {
	var result models.TaskDependencyMutation
	// Update status and timestamps
	query, args := rawStatusUpdateQuery(params)

	if err := execGuardedStatusUpdate(ctx, tx, query, args, params.Guarded); err != nil {
		return result, err
	}

	if !params.SkipHistory {
		// Create history record
		historyID, err := insertStatusHistory(ctx, tx, params.TaskID, params.OldStatus, params.NewStatus, params.Agent, params.Notes, params.RejectionReason, params.Force)
		if err != nil {
			return result, err
		}

		// Create rejection note if rejection reason is provided and NoteCreator is available
		if err := r.createRejectionNote(ctx, tx, params.TaskID, historyID, params.OldStatus, params.NewStatus, params.RejectionReason, params.Agent, params.DocumentPath); err != nil {
			return result, err
		}
	}
	return r.applyDependencyTransition(ctx, tx, params)
}

// RecordRejectionNoteWithTx writes a rejection note inside tx linked to the
// caller-recorded entity_history row (historyID). Used by EntityService's
// transactional post-history hook when params.SkipHistory is true.
func (r *TaskRepository) RecordRejectionNoteWithTx(ctx context.Context, tx *sql.Tx, taskID, historyID int64, oldStatus string, newStatus models.TaskStatus, rejectionReason, agent, documentPath *string) error {
	return r.createRejectionNote(ctx, tx, taskID, historyID, oldStatus, newStatus, rejectionReason, agent, documentPath)
}

func (r *TaskRepository) applyDependencyTransition(ctx context.Context, tx *sql.Tx, params models.StatusUpdateParams) (models.TaskDependencyMutation, error) {
	var result models.TaskDependencyMutation
	var err error
	policy := models.TaskDependencyStatusPolicy{
		TerminalStatuses: params.TerminalStatuses, BlockedStatuses: params.BlockedStatuses,
		BlockedPhaseConfigured: params.BlockedPhaseConfigured, UnblockedStatus: params.UnblockedStatus,
		BlockTarget: params.DependencyBlockTarget, BlockTargetError: params.DependencyBlockTargetError,
	}
	if isTerminalTaskStatus(params.TerminalStatuses, models.TaskStatus(params.OldStatus)) && !isTerminalTaskStatus(params.TerminalStatuses, params.NewStatus) {
		key := params.TaskKey
		if key == "" {
			if err := tx.QueryRowContext(ctx, "SELECT key FROM tasks WHERE id=?", params.TaskID).Scan(&key); err != nil {
				return result, fmt.Errorf("failed to identify regressed task: %w", err)
			}
		}
		result.Changes, err = r.blockDependentsInTx(ctx, tx, key, policy)
		if err != nil {
			return models.TaskDependencyMutation{}, fmt.Errorf("failed to block dependents: %w", err)
		}
	}

	// Auto-unblock dependents when transitioning into a terminal status.
	// Terminality comes from params.TerminalStatuses (resolved by the service
	// layer from the task workflow), not a hardcoded completed/archived pair.
	if isTerminalTaskStatus(params.TerminalStatuses, params.NewStatus) {
		result, err = r.autoUnblockDependentsDetailed(ctx, tx, params.TaskKey, policy)
		if err != nil {
			return models.TaskDependencyMutation{}, fmt.Errorf("failed to auto-unblock dependents: %w", err)
		}
	}

	return result, nil
}

// UpdateStatusWithAction updates a task's status and returns the updated task with orchestrator action
// This method combines status update with retrieval of orchestrator action from workflow config
// Returns:
// - *models.Task: The updated task
// - *config.PopulatedAction: The orchestrator action for the new status (nil if not defined)
// - error: Any error that occurred during the update
func (r *TaskRepository) UpdateStatusWithAction(ctx context.Context, taskKey string, newStatus string, workflow *config.WorkflowConfig) (*models.Task, *config.PopulatedAction, error) {
	// Get task by key
	task, err := r.GetByKey(ctx, taskKey)
	if err != nil {
		return nil, nil, fmt.Errorf("failed to get task: %w", err)
	}

	// Update task status using existing method
	taskStatus := models.TaskStatus(newStatus)
	if err := r.UpdateStatus(ctx, task.ID, taskStatus, nil, nil); err != nil {
		return nil, nil, fmt.Errorf("failed to update task status: %w", err)
	}

	// Fetch updated task
	updatedTask, err := r.GetByID(ctx, task.ID)
	if err != nil {
		return nil, nil, fmt.Errorf("failed to get updated task: %w", err)
	}

	// Get orchestrator action for new status from workflow config
	action, err := r.getOrchestratorAction(ctx, updatedTask, newStatus, workflow)
	if err != nil {
		// Log warning but don't fail - action is optional
		fmt.Printf("WARNING: Failed to get orchestrator action for status %s: %v\n", newStatus, err)
		action = nil
	}

	return updatedTask, action, nil
}

// getOrchestratorAction retrieves and populates orchestrator action for a status
// Returns nil if no action is defined for the status (not an error)
func (r *TaskRepository) getOrchestratorAction(ctx context.Context, task *models.Task, status string, workflow *config.WorkflowConfig) (*config.PopulatedAction, error) {
	// Check if workflow is configured
	if workflow == nil || workflow.StatusMetadata == nil {
		return nil, nil // No workflow - no actions
	}

	// Get status metadata
	metadata, exists := workflow.StatusMetadata[status]
	if !exists {
		return nil, nil // Status not in config - no actions
	}

	// Check if action is defined
	if metadata.OrchestratorAction == nil {
		return nil, nil // No action for this status - OK
	}

	// Return populated action
	populatedAction := metadata.OrchestratorAction.ToPopulatedAction(config.TaskPlaceholders(task))

	return populatedAction, nil
}

// rawStatusUpdateQuery builds the params-based status UPDATE, including the
// optimistic-guard predicate when params.Guarded is set.
func rawStatusUpdateQuery(params models.StatusUpdateParams) (string, []interface{}) {
	now := time.Now()
	query := "UPDATE tasks SET status = ?"
	args := []interface{}{params.NewStatus}

	// The service resolves status classifications from the task workflow. The
	// repository applies that policy while retaining its atomic status/history
	// write; direct legacy callers get the documented historical fallbacks.
	if isExecutionTaskStatus(params.ExecutionStatuses, params.NewStatus) && !params.StartedAt.Valid {
		query += ", started_at = ?"
		args = append(args, now)
	} else if isTerminalTaskStatus(params.TerminalStatuses, params.NewStatus) && !params.CompletedAt.Valid {
		query += ", completed_at = ?"
		args = append(args, now)
	} else if isDependencyHoldStatus(params.BlockedStatuses, params.BlockedPhaseConfigured, params.NewStatus) {
		query, args = appendManualHoldFields(query, args, params, now)
	}

	query += " WHERE id = ?"
	args = append(args, params.TaskID)
	if params.Guarded {
		if params.ExactSourceStatus {
			query += " AND status = ? COLLATE BINARY"
		} else {
			query += " AND lower(status) = lower(?)"
		}
		args = append(args, params.OldStatus)
	}
	return query, args
}

func appendManualHoldFields(query string, args []interface{}, params models.StatusUpdateParams, now time.Time) (string, []interface{}) {
	if !params.BlockedAt.Valid {
		query += ", blocked_at = ?"
		args = append(args, now)
	}
	if !isDependencyHoldStatus(params.BlockedStatuses, params.BlockedPhaseConfigured, models.TaskStatus(params.OldStatus)) {
		// A fresh manual hold can follow an override that left a machine
		// marker behind. Clear it only on the source row we classified.
		query += `, blocked_reason = CASE
			WHEN lower(status) = lower(?)
			 AND (instr(blocked_reason, ?) = 1 OR instr(blocked_reason, ?) = 1) THEN NULL
			ELSE blocked_reason END`
		args = append(args, params.OldStatus, DependencyReopenedBlockReasonPrefix, AutoBlockedReasonPrefix)
	}
	return query, args
}

// execGuardedStatusUpdate runs the status UPDATE and, for guarded updates,
// returns ErrGuardedUpdateStale when no row matched the expected status.
func execGuardedStatusUpdate(ctx context.Context, tx *sql.Tx, query string, args []interface{}, guarded bool) error {
	result, err := tx.ExecContext(ctx, query, args...)
	if err != nil {
		return fmt.Errorf("failed to update task status: %w", err)
	}
	if guarded {
		rowsAffected, err := result.RowsAffected()
		if err != nil {
			return fmt.Errorf("failed to get rows affected: %w", err)
		}
		if rowsAffected == 0 {
			return ErrGuardedUpdateStale
		}
	}
	return nil
}
