package task

import (
	"context"
	"database/sql"
	"fmt"
	"strings"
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
//   - Creates a task_history record
//   - Optionally creates a rejection note (when RejectionReason is non-empty)
//   - Auto-unblocks dependent tasks when transitioning to completed/archived
//
// Returns the list of auto-unblocked task keys.
func (r *TaskRepository) StatusUpdateRaw(ctx context.Context, params models.StatusUpdateParams) ([]string, error) {
	// Start transaction
	tx, err := r.db.BeginTxContext(ctx)
	if err != nil {
		return nil, fmt.Errorf("failed to begin transaction: %w", err)
	}
	defer func() { _ = tx.Rollback() }()

	unblockedKeys, err := r.StatusUpdateRawWithTx(ctx, tx, params)
	if err != nil {
		return nil, err
	}

	// Commit transaction
	if err := tx.Commit(); err != nil {
		return nil, fmt.Errorf("failed to commit transaction: %w", err)
	}

	return unblockedKeys, nil
}

// StatusUpdateRawWithTx performs the raw status update within a caller-provided transaction.
// This allows the service layer to own the transaction boundary when multiple repository
// operations must be atomic. All validation must be performed by the caller before invoking
// this method.
//
// Returns the list of auto-unblocked task keys.
func (r *TaskRepository) StatusUpdateRawWithTx(ctx context.Context, tx *sql.Tx, params models.StatusUpdateParams) ([]string, error) {
	// Update status and timestamps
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
	} else if isBlockedTaskStatus(params.BlockedStatuses, params.NewStatus) && !params.BlockedAt.Valid {
		query += ", blocked_at = ?"
		args = append(args, now)
	}

	query += " WHERE id = ?"
	args = append(args, params.TaskID)
	if params.Guarded {
		query += " AND lower(status) = lower(?)"
		args = append(args, params.OldStatus)
	}

	result, err := tx.ExecContext(ctx, query, args...)
	if err != nil {
		return nil, fmt.Errorf("failed to update task status: %w", err)
	}
	if params.Guarded {
		rowsAffected, err := result.RowsAffected()
		if err != nil {
			return nil, fmt.Errorf("failed to get rows affected: %w", err)
		}
		if rowsAffected == 0 {
			return nil, ErrGuardedUpdateStale
		}
	}

	// Create history record
	historyQuery := `
		INSERT INTO task_history (task_id, old_status, new_status, agent, notes, rejection_reason, forced)
		VALUES (?, ?, ?, ?, ?, ?, ?)
	`
	result, err = tx.ExecContext(ctx, historyQuery, params.TaskID, params.OldStatus, params.NewStatus, params.Agent, params.Notes, params.RejectionReason, params.Force)
	if err != nil {
		return nil, fmt.Errorf("failed to create history record: %w", err)
	}

	historyID, err := result.LastInsertId()
	if err != nil {
		return nil, fmt.Errorf("failed to get history record id: %w", err)
	}

	// Create rejection note if rejection reason is provided and NoteCreator is available
	if params.RejectionReason != nil && strings.TrimSpace(*params.RejectionReason) != "" && r.noteCreator != nil {
		rejectedBy := "system"
		if params.Agent != nil && *params.Agent != "" {
			rejectedBy = *params.Agent
		}

		_, err := r.noteCreator.CreateRejectionNoteWithTx(
			ctx, tx, models.EntityTypeTask, params.TaskID, historyID,
			params.OldStatus, string(params.NewStatus),
			*params.RejectionReason, rejectedBy, params.DocumentPath,
		)
		if err != nil {
			return nil, fmt.Errorf("failed to create rejection note: %w", err)
		}
	}

	// Auto-unblock dependents when transitioning into a terminal status.
	// Terminality comes from params.TerminalStatuses (resolved by the service
	// layer from the task workflow), not a hardcoded completed/archived pair.
	var unblockedKeys []string
	if isTerminalTaskStatus(params.TerminalStatuses, params.NewStatus) {
		unblockedKeys, err = r.AutoUnblockDependentsWithPolicy(ctx, tx, params.TaskKey, params.TerminalStatuses, params.BlockedStatuses, params.UnblockedStatus)
		if err != nil {
			return nil, fmt.Errorf("failed to auto-unblock dependents: %w", err)
		}
	}

	return unblockedKeys, nil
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
