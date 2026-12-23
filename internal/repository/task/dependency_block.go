package task

import (
	"context"
	"database/sql"
	"fmt"
	"time"

	"github.com/jwwelbor/shark-task-manager/internal/models"
	"github.com/jwwelbor/shark-task-manager/internal/repository/dbconn"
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
	_, err = r.blockDependentsInTx(ctx, tx, taskKey, policy)
	return err
}

// blockDependentsInTx applies dependent holds after the caller has performed
// the root transition. It does not update or audit that root a second time.
func (r *TaskRepository) blockDependentsInTx(ctx context.Context, tx *sql.Tx, taskKey string, policy models.TaskDependencyStatusPolicy) ([]models.TaskDependencyChange, error) {
	if policy.BlockedPhaseConfigured && policy.BlockTarget == "" && policy.BlockTargetError == nil {
		return nil, nil
	}

	// Index the epic once before recursively walking the dependency graph.
	graph, err := loadDependencyGraph(ctx, tx, taskKey)
	if err != nil {
		return nil, fmt.Errorf("failed to get dependents: %w", err)
	}
	return r.blockDependentsFromGraph(ctx, tx, graph, taskKey, policy, nil, nil)
}

func (r *TaskRepository) blockDependentsFromGraph(ctx context.Context, tx *sql.Tx, graph *dependencyGraph, taskKey string, policy models.TaskDependencyStatusPolicy, excluded, visited map[string]bool) ([]models.TaskDependencyChange, error) {
	if policy.BlockedPhaseConfigured && policy.BlockTarget == "" && policy.BlockTargetError == nil {
		return nil, nil
	}
	root := graph.byKey[taskKey]
	if root == nil {
		return nil, fmt.Errorf("failed to get dependents: task %s has no resolvable epic", taskKey)
	}

	if visited == nil {
		visited = make(map[string]bool)
	}
	// Each explicit root must still start its own walk even if reached earlier.
	visited[taskKey] = true
	var changes []models.TaskDependencyChange
	for _, dependent := range graph.dependents(root) {
		if err := r.blockTaskAndDependentsInTx(ctx, tx, graph, dependent, taskKey, visited, excluded, policy, &changes); err != nil {
			return nil, fmt.Errorf("failed to block dependent %s: %w", dependent.Key, err)
		}
	}

	return changes, nil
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
	historyQuery := `INSERT INTO entity_history (entity_type, entity_id, from_status, to_status, changed_by, notes, forced, changed_at) VALUES ('task', ?, ?, ?, ?, ?, ?, ?)`
	_, err = tx.ExecContext(ctx, historyQuery, taskID, currentStatus, reopenStatus, agent, notes, false, dbconn.FormatTime(time.Now()))
	if err != nil {
		return fmt.Errorf("failed to create history record: %w", err)
	}

	return nil
}

// blockTaskAndDependentsInTx recursively blocks a task and all its dependents within a transaction
func (r *TaskRepository) blockTaskAndDependentsInTx(ctx context.Context, tx *sql.Tx, graph *dependencyGraph, task *models.Task, reopenedTaskKey string, visited, protected map[string]bool, policy models.TaskDependencyStatusPolicy, changes *[]models.TaskDependencyChange) error {
	if visited[task.Key] || isTerminalTaskStatus(policy.TerminalStatuses, task.Status) {
		return nil
	}
	visited[task.Key] = true

	if graph.ineligible[task.ID] {
		return nil
	}

	if !protected[task.Key] && !isDependencyHoldStatus(policy.BlockedStatuses, policy.BlockedPhaseConfigured, task.Status) {
		if err := writeDependencyHold(ctx, tx, task, reopenedTaskKey, policy); err != nil {
			return err
		}
		target := policy.BlockTarget
		if target == "" {
			target = legacyDependencyHoldTarget(policy.BlockedStatuses)
		}
		task.Status = target
		reason := fmt.Sprintf("%s%s was reopened", DependencyReopenedBlockReasonPrefix, reopenedTaskKey)
		task.BlockedReason = &reason
		*changes = append(*changes, models.TaskDependencyChange{TaskID: task.ID, TaskKey: task.Key, FeatureID: task.FeatureID, Kind: models.TaskDependencyBlocked})
	}

	for _, dependent := range graph.dependents(task) {
		if err := r.blockTaskAndDependentsInTx(ctx, tx, graph, dependent, reopenedTaskKey, visited, protected, policy, changes); err != nil {
			return err
		}
	}

	return nil
}

func writeDependencyHold(ctx context.Context, tx *sql.Tx, task *models.Task, reopenedTaskKey string, policy models.TaskDependencyStatusPolicy) error {
	if policy.BlockTargetError != nil {
		return policy.BlockTargetError
	}
	target := policy.BlockTarget
	if target == "" {
		target = legacyDependencyHoldTarget(policy.BlockedStatuses)
	}

	reason := fmt.Sprintf("%s%s was reopened", DependencyReopenedBlockReasonPrefix, reopenedTaskKey)
	query := `UPDATE tasks SET status = ?, blocked_at = CURRENT_TIMESTAMP, blocked_reason = ? WHERE id = ?`
	if _, err := tx.ExecContext(ctx, query, target, reason, task.ID); err != nil {
		return fmt.Errorf("failed to block task: %w", err)
	}

	historyQuery := `INSERT INTO entity_history (entity_type, entity_id, from_status, to_status, changed_by, notes, forced, changed_at) VALUES ('task', ?, ?, ?, ?, ?, ?, ?)`
	if _, err := tx.ExecContext(ctx, historyQuery, task.ID, task.Status, target, nil, reason, false, dbconn.FormatTime(time.Now())); err != nil {
		return fmt.Errorf("failed to create history record: %w", err)
	}
	return nil
}

func legacyDependencyHoldTarget(statuses []string) models.TaskStatus {
	if len(statuses) == 0 {
		statuses = defaultTaskBlockedStatuses
	}
	return models.TaskStatus(statuses[0]) //shark:ordered preserve direct repository callers' historical target
}
