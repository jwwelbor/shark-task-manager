package task

import (
	"context"
	"database/sql"
	"fmt"

	"github.com/jwwelbor/shark-task-manager/internal/models"
)

// ReopenTaskWithAutoBlock reopens a task and automatically blocks all dependent tasks.
// This is the recommended method to use when reopening tasks with dependents.
func (r *TaskRepository) ReopenTaskWithAutoBlock(ctx context.Context, taskID int64, agent *string, notes *string) error {
	return r.ReopenTaskWithAutoBlockWithPolicy(ctx, taskID, agent, notes, models.TaskDependencyStatusPolicy{})
}

// ReopenTaskWithAutoBlockWithPolicy applies caller-resolved workflow status
// semantics while retaining the legacy convenience API above.
func (r *TaskRepository) ReopenTaskWithAutoBlockWithPolicy(ctx context.Context, taskID int64, agent *string, notes *string, policy models.TaskDependencyStatusPolicy) error {
	// Start transaction for atomic operations
	tx, err := r.db.BeginTxContext(ctx)
	if err != nil {
		return fmt.Errorf("failed to begin transaction: %w", err)
	}
	defer func() { _ = tx.Rollback() }()

	if err := r.ReopenTaskWithAutoBlockWithPolicyWithTx(ctx, tx, taskID, agent, notes, policy); err != nil {
		return err
	}

	// Commit transaction
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("failed to commit transaction: %w", err)
	}

	return nil
}

// ReopenTaskWithAutoBlockWithTx reopens a task and blocks all dependents within a
// caller-provided transaction. This allows the service layer to own the transaction
// boundary when this operation must be composed with other atomic operations.
func (r *TaskRepository) ReopenTaskWithAutoBlockWithTx(ctx context.Context, tx *sql.Tx, taskID int64, agent *string, notes *string) error {
	return r.ReopenTaskWithAutoBlockWithPolicyWithTx(ctx, tx, taskID, agent, notes, models.TaskDependencyStatusPolicy{})
}

// ReopenTaskWithAutoBlockWithPolicyWithTx is the transaction-aware form of
// ReopenTaskWithAutoBlockWithPolicy.
func (r *TaskRepository) ReopenTaskWithAutoBlockWithPolicyWithTx(ctx context.Context, tx *sql.Tx, taskID int64, agent *string, notes *string, policy models.TaskDependencyStatusPolicy) error {
	// Get the task being reopened
	var taskKey string
	err := tx.QueryRowContext(ctx, "SELECT key FROM tasks WHERE id = ?", taskID).Scan(&taskKey)
	if err != nil {
		return fmt.Errorf("failed to get task key: %w", err)
	}

	// Reopen the task
	if err := r.reopenTaskInTx(ctx, tx, taskID, agent, notes, policy.ReopenStatus); err != nil {
		return fmt.Errorf("failed to reopen task: %w", err)
	}

	// Get all dependents (need to query before transaction commits)
	dependents, err := r.getTaskDependentsInTx(ctx, tx, taskKey)
	if err != nil {
		return fmt.Errorf("failed to get dependents: %w", err)
	}

	// Block all non-completed dependents and their transitive dependents
	blockedTasks := make(map[string]bool)
	for _, dependent := range dependents {
		if err := r.blockTaskAndDependentsInTx(ctx, tx, dependent, taskKey, blockedTasks, policy); err != nil {
			return fmt.Errorf("failed to block dependent %s: %w", dependent.Key, err)
		}
	}

	return nil
}

// reopenTaskInTx reopens a task within a transaction.
// NOTE: Workflow validation is handled by the service layer. This method performs
// the raw status update without checking the current status.
func (r *TaskRepository) reopenTaskInTx(ctx context.Context, tx *sql.Tx, taskID int64, agent *string, notes *string, reopenStatus models.TaskStatus) error {
	if reopenStatus == "" {
		reopenStatus = defaultTaskReopenStatus
	}
	// Get current task state for history record
	var currentStatus string
	err := tx.QueryRowContext(ctx, "SELECT status FROM tasks WHERE id = ?", taskID).Scan(&currentStatus)
	if err == sql.ErrNoRows {
		return fmt.Errorf("task not found with id %d", taskID)
	}
	if err != nil {
		return fmt.Errorf("failed to get current task status: %w", err)
	}

	// Update status and clear completed_at
	query := `UPDATE tasks SET status = ?, completed_at = NULL WHERE id = ?`
	_, err = tx.ExecContext(ctx, query, reopenStatus, taskID)
	if err != nil {
		return fmt.Errorf("failed to update task: %w", err)
	}

	// Create history record
	historyQuery := `INSERT INTO task_history (task_id, old_status, new_status, agent, notes, forced) VALUES (?, ?, ?, ?, ?, ?)`
	_, err = tx.ExecContext(ctx, historyQuery, taskID, currentStatus, reopenStatus, agent, notes, false)
	if err != nil {
		return fmt.Errorf("failed to create history record: %w", err)
	}

	return nil
}

// blockTaskAndDependentsInTx recursively blocks a task and all its dependents within a transaction
func (r *TaskRepository) blockTaskAndDependentsInTx(ctx context.Context, tx *sql.Tx, task *models.Task, reopenedTaskKey string, blockedTasks map[string]bool, policy models.TaskDependencyStatusPolicy) error {
	// Skip if already processed
	if blockedTasks[task.Key] {
		return nil
	}

	// Skip tasks already in a terminal status.
	//
	// FOLLOW-UP: this reopen path has no channel for a service-resolved terminal
	// list — supplying one means threading it through the exported
	// ReopenTaskWithAutoBlock / ReopenTaskWithAutoBlockWithTx methods and their
	// service callers. Until then it routes through isTerminalTaskStatus with
	// the documented default, so the literal set lives in exactly one place in
	// this package rather than being restated here.
	if isTerminalTaskStatus(policy.TerminalStatuses, task.Status) {
		return nil
	}

	// Block this task
	reason := fmt.Sprintf("%s%s was reopened", DependencyReopenedBlockReasonPrefix, reopenedTaskKey)
	query := `UPDATE tasks SET status = ?, blocked_at = CURRENT_TIMESTAMP, blocked_reason = ? WHERE id = ?`
	blockedStatus := policy.BlockedStatuses
	if len(blockedStatus) == 0 {
		blockedStatus = defaultTaskBlockedStatuses
	}
	_, err := tx.ExecContext(ctx, query, blockedStatus[0], reason, task.ID)
	if err != nil {
		return fmt.Errorf("failed to block task: %w", err)
	}

	// Create history record
	historyQuery := `INSERT INTO task_history (task_id, old_status, new_status, agent, notes, forced) VALUES (?, ?, ?, ?, ?, ?)`
	_, err = tx.ExecContext(ctx, historyQuery, task.ID, task.Status, blockedStatus[0], nil, reason, false)
	if err != nil {
		return fmt.Errorf("failed to create history record: %w", err)
	}

	// Mark as blocked
	blockedTasks[task.Key] = true

	// Find and block all dependents of this task
	dependents, err := r.getTaskDependentsInTx(ctx, tx, task.Key)
	if err != nil {
		return fmt.Errorf("failed to get dependents of %s: %w", task.Key, err)
	}

	for _, dependent := range dependents {
		if err := r.blockTaskAndDependentsInTx(ctx, tx, dependent, reopenedTaskKey, blockedTasks, policy); err != nil {
			return err
		}
	}

	return nil
}
