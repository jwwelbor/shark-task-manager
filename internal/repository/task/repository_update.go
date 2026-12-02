package task

import (
	"context"
	"database/sql"
	"fmt"

	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/trace"

	"github.com/jwwelbor/shark-task-manager/internal/models"
	repoerr "github.com/jwwelbor/shark-task-manager/internal/repository/repoerr"
	"github.com/jwwelbor/shark-task-manager/internal/repository/repoutil"
)

// UpdateFilePath updates the file_path for a task
// Pass nil to clear the file path
func (r *TaskRepository) UpdateFilePath(ctx context.Context, taskKey string, newFilePath *string) error {
	query := `
		UPDATE tasks
		SET file_path = ?, updated_at = CURRENT_TIMESTAMP
		WHERE key = ?
	`

	result, err := r.db.ExecContext(ctx, query, newFilePath, taskKey)
	if err != nil {
		return fmt.Errorf("failed to update file path: %w", err)
	}

	rowsAffected, err := result.RowsAffected()
	if err != nil {
		return fmt.Errorf("failed to check rows affected: %w", err)
	}

	if rowsAffected == 0 {
		return fmt.Errorf("task not found: %s", taskKey)
	}

	return nil
}

// UpdateFilePathWithTx updates the file_path for a task inside a caller-owned transaction.
func (r *TaskRepository) UpdateFilePathWithTx(ctx context.Context, tx *sql.Tx, taskKey string, newFilePath *string) error {
	if tx == nil {
		return fmt.Errorf("transaction is required")
	}
	query := `
		UPDATE tasks
		SET file_path = ?, updated_at = CURRENT_TIMESTAMP
		WHERE key = ?
	`

	result, err := tx.ExecContext(ctx, query, newFilePath, taskKey)
	if err != nil {
		return fmt.Errorf("failed to update file path: %w", err)
	}

	rowsAffected, err := result.RowsAffected()
	if err != nil {
		return fmt.Errorf("failed to check rows affected: %w", err)
	}
	if rowsAffected == 0 {
		return fmt.Errorf("task not found: %s", taskKey)
	}
	return nil
}

// Update updates an existing task.
// It starts an internal transaction to handle execution_order cascade atomically.
// For service-owned transactions, use updateWithTx directly after calling BeginTx.
func (r *TaskRepository) Update(ctx context.Context, task *models.Task) (retErr error) {
	ctx, span := tracer.Start(ctx, "TaskRepository.Update",
		trace.WithAttributes(
			attribute.String("db.system", "sqlite"),
			attribute.String("db.operation", "UPDATE"),
			attribute.String("db.table", "tasks"),
			attribute.String("db.key", task.Key),
		))
	defer func() { repoutil.RecordSpanError(span, retErr); span.End() }()

	return r.updateInternal(ctx, task, false)
}

// UpdateNoResequence updates a task without cascading execution_order changes
// to siblings. Used to preserve intentional duplicate-order groups (parallel
// work) when callers re-assign a task's order via `shark task update --parallel`.
// Equivalent to Update in every other respect.
func (r *TaskRepository) UpdateNoResequence(ctx context.Context, task *models.Task) (retErr error) {
	ctx, span := tracer.Start(ctx, "TaskRepository.UpdateNoResequence",
		trace.WithAttributes(
			attribute.String("db.system", "sqlite"),
			attribute.String("db.operation", "UPDATE"),
			attribute.String("db.table", "tasks"),
			attribute.String("db.key", task.Key),
		))
	defer func() { repoutil.RecordSpanError(span, retErr); span.End() }()

	return r.updateInternal(ctx, task, true)
}

// UpdateClearingDependencies updates task fields and removes task-to-task
// depends_on relationship rows in the same transaction. It is intentionally
// separate from Update: only an explicit --clear-depends-on request may erase
// relationship-backed dependencies that predate the legacy JSON field.
func (r *TaskRepository) UpdateClearingDependencies(ctx context.Context, task *models.Task, skipResequence bool) error {
	if err := r.updateInternal(ctx, task, skipResequence, true); err != nil {
		return err
	}
	return nil
}

// updateInternal performs the task update. When forceSkipCascade is true the
// execution_order resequence is suppressed regardless of whether the order has
// actually changed.
//
// In the skip-cascade path (TD-008), one optimization applies: no transaction
// is opened — the operation is a single non-cascading row update, so
// BEGIN/COMMIT add latency (meaningful on Turso, negligible on local SQLite)
// without any atomicity benefit.
//
// Dependency validation (ValidateTaskDependencies) still runs on this path.
// It originally didn't need to: the --parallel update path (UpdateNoResequence)
// only renumbered execution_order and never touched DependsOn. B048 wired
// `--depends-on` through `shark task update` (including when combined with
// `--parallel`), so this path can now set/clear tasks.depends_on too, and an
// unvalidated write here would let a nonexistent, circular, or self
// dependency reach the column that gates status advancement. The call is a
// cheap no-op when task.DependsOn is nil/empty (ValidateTaskDependencies
// returns immediately without a query in that case).
func (r *TaskRepository) updateInternal(ctx context.Context, task *models.Task, forceSkipCascade bool, clearDependencyRelationships ...bool) error {
	clearRelationships := clearRequested(clearDependencyRelationships)
	if err := r.validateTaskForUpdate(ctx, task); err != nil {
		return err
	}

	// Skip-cascade fast path: single-row UPDATE, no transaction. Used by
	// UpdateNoResequence (--parallel renumber).
	if forceSkipCascade && !clearRelationships {
		return r.updateRowDirect(ctx, task)
	}

	// Check if execution_order is being changed - if so, cascade to other tasks.
	needsCascade, err := r.executionOrderChanged(ctx, task)
	if err != nil {
		return err
	}

	// Start transaction for cascade updates
	tx, err := r.db.BeginTxContext(ctx)
	if err != nil {
		return fmt.Errorf("failed to begin transaction: %w", err)
	}
	defer func() { _ = tx.Rollback() }()

	if err := r.updateWithTx(ctx, tx, task, needsCascade); err != nil {
		return err
	}
	if clearRelationships {
		if err := clearTaskDependencyRelationships(ctx, tx, task.ID); err != nil {
			return err
		}
	}

	// Commit transaction
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("failed to commit transaction: %w", err)
	}

	return nil
}

// validateTaskForUpdate runs structural and dependency validation for an update.
func (r *TaskRepository) validateTaskForUpdate(ctx context.Context, task *models.Task) error {
	if err := task.Validate(); err != nil {
		return fmt.Errorf("validation failed: %w", err)
	}
	if task.DependsOn != nil && *task.DependsOn != "" && *task.DependsOn != "[]" {
		if err := r.ValidateTaskDependencies(ctx, task); err != nil {
			return fmt.Errorf("dependency validation failed: %w", err)
		}
	}
	return nil
}

// executionOrderChanged reports whether task carries an execution_order that
// differs from the stored value, which requires a sibling cascade.
func (r *TaskRepository) executionOrderChanged(ctx context.Context, task *models.Task) (bool, error) {
	if task.ExecutionOrder == nil {
		return false, nil
	}
	oldTask, err := r.GetByID(ctx, task.ID)
	if err != nil {
		return false, fmt.Errorf("failed to get old task: %w", err)
	}

	// Check if order actually changed
	return (oldTask.ExecutionOrder == nil) ||
		(oldTask.ExecutionOrder != nil && *oldTask.ExecutionOrder != *task.ExecutionOrder), nil
}

// clearTaskDependencyRelationships removes the task's depends_on relationship
// rows inside the caller's transaction.
func clearTaskDependencyRelationships(ctx context.Context, tx *sql.Tx, taskID int64) error {
	if _, err := tx.ExecContext(ctx, `
		DELETE FROM entity_relationships
		WHERE from_entity_type = 'task' AND from_entity_id = ?
		  AND to_entity_type = 'task' AND relationship_type = 'depends_on'
	`, taskID); err != nil {
		return fmt.Errorf("clear task dependency relationships: %w", err)
	}
	return nil
}

// updateRowDirect performs a single-row task UPDATE outside any transaction.
// Used by the --parallel update path (forceSkipCascade=true) where no sibling
// cascade is needed and atomicity across multiple rows is irrelevant. See
// TD-008 for the rationale.
func (r *TaskRepository) updateRowDirect(ctx context.Context, task *models.Task) error {
	query := `
		UPDATE tasks
		SET title = ?, description = ?, status = ?, agent_type = ?, priority = ?,
		    depends_on = ?, assigned_agent = ?, file_path = ?, blocked_reason = ?, execution_order = ?, context_data = ?, size = ?
		WHERE id = ?
	`

	result, err := r.db.ExecContext(ctx, query,
		task.Title,
		task.Description,
		task.Status,
		task.AgentType,
		task.Priority,
		task.DependsOn,
		task.AssignedAgent,
		task.FilePath,
		task.BlockedReason,
		task.ExecutionOrder,
		task.ContextData,
		task.Size,
		task.ID,
	)
	if err != nil {
		return fmt.Errorf("failed to update task: %w", err)
	}

	rows, err := result.RowsAffected()
	if err != nil {
		return fmt.Errorf("failed to get rows affected: %w", err)
	}
	if rows == 0 {
		return fmt.Errorf("task not found with id %d: %w", task.ID, repoerr.ErrNotFound)
	}

	return nil
}

// updateWithTx performs the task update within a caller-provided transaction.
// The needsCascade flag indicates whether execution_order cascade is required.
// Validation must be performed by the caller before invoking this method.
func (r *TaskRepository) updateWithTx(ctx context.Context, tx *sql.Tx, task *models.Task, needsCascade bool) error {
	// If cascade is needed, get all tasks BEFORE updating, then resequence ALL tasks
	if needsCascade {
		return r.updateWithTxCascade(ctx, tx, task)
	}
	return r.updateWithTxPlain(ctx, tx, task)
}

// updateWithTxCascade resequences every task in the feature, then updates the
// task's remaining fields (execution_order is already written by the cascade).
func (r *TaskRepository) updateWithTxCascade(ctx context.Context, tx *sql.Tx, task *models.Task) error {
	if err := r.cascadeExecutionOrders(ctx, tx, task); err != nil {
		return err
	}

	// Now update the main task's other fields (execution_order already updated above)
	query := `
		UPDATE tasks
		SET title = ?, description = ?, status = ?, agent_type = ?, priority = ?,
		    depends_on = ?, assigned_agent = ?, file_path = ?, blocked_reason = ?, context_data = ?, size = ?
		WHERE id = ?
	`

	result, err := tx.ExecContext(ctx, query,
		task.Title,
		task.Description,
		task.Status,
		task.AgentType,
		task.Priority,
		task.DependsOn,
		task.AssignedAgent,
		task.FilePath,
		task.BlockedReason,
		task.ContextData,
		task.Size,
		task.ID,
	)
	if err != nil {
		return fmt.Errorf("failed to update task: %w", err)
	}

	rows, err := result.RowsAffected()
	if err != nil {
		return fmt.Errorf("failed to get rows affected: %w", err)
	}
	if rows == 0 {
		return fmt.Errorf("task not found with id %d", task.ID)
	}
	return nil
}

// cascadeExecutionOrders resequences every task in the feature around the
// task's new execution_order, inside the caller's transaction.
func (r *TaskRepository) cascadeExecutionOrders(ctx context.Context, tx *sql.Tx, task *models.Task) error {
	// Get all tasks in the same feature (before any updates)
	allTasks, err := r.listByFeatureInTx(ctx, tx, task.FeatureID)
	if err != nil {
		return fmt.Errorf("failed to list tasks for cascade: %w", err)
	}

	// Convert to repoutil.OrderedItem format
	var items []repoutil.OrderedItem
	for _, t := range allTasks {
		items = append(items, repoutil.OrderedItem{
			ID:             t.ID,
			ExecutionOrder: t.ExecutionOrder,
		})
	}

	// Resequence
	resequenced := repoutil.ResequenceOrders(items, task.ID, task.ExecutionOrder)

	// Update ALL tasks with new orders
	updateQuery := "UPDATE tasks SET execution_order = ? WHERE id = ?"
	for _, item := range resequenced {
		_, err := tx.ExecContext(ctx, updateQuery, item.ExecutionOrder, item.ID)
		if err != nil {
			return fmt.Errorf("failed to cascade update order for task %d: %w", item.ID, err)
		}
	}
	return nil
}

// clearRequested reports whether the optional variadic flag asks to clear
// dependency relationships.
func clearRequested(flags []bool) bool {
	return len(flags) > 0 && flags[0]
}

// updateWithTxPlain updates the task row without an execution_order cascade.
func (r *TaskRepository) updateWithTxPlain(ctx context.Context, tx *sql.Tx, task *models.Task) error {
	// No cascade needed, just update the task normally
	query := `
		UPDATE tasks
		SET title = ?, description = ?, status = ?, agent_type = ?, priority = ?,
		    depends_on = ?, assigned_agent = ?, file_path = ?, blocked_reason = ?, execution_order = ?, context_data = ?, size = ?
		WHERE id = ?
	`

	result, err := tx.ExecContext(ctx, query,
		task.Title,
		task.Description,
		task.Status,
		task.AgentType,
		task.Priority,
		task.DependsOn,
		task.AssignedAgent,
		task.FilePath,
		task.BlockedReason,
		task.ExecutionOrder,
		task.ContextData,
		task.Size,
		task.ID,
	)
	if err != nil {
		return fmt.Errorf("failed to update task: %w", err)
	}

	rows, err := result.RowsAffected()
	if err != nil {
		return fmt.Errorf("failed to get rows affected: %w", err)
	}
	if rows == 0 {
		return fmt.Errorf("task not found with id %d", task.ID)
	}
	return nil
}

// listByFeatureInTx lists tasks by feature within a transaction
func (r *TaskRepository) listByFeatureInTx(ctx context.Context, tx *sql.Tx, featureID int64) ([]*models.Task, error) {
	query := `
		SELECT id, feature_id, key, title, slug, description, status, agent_type, priority,
		       depends_on, assigned_agent, file_path, blocked_reason, execution_order,
		       created_at, updated_at, context_data, size
		FROM tasks
		WHERE feature_id = ?
		ORDER BY execution_order ASC
	`

	rows, err := tx.QueryContext(ctx, query, featureID)
	if err != nil {
		return nil, fmt.Errorf("failed to query tasks: %w", err)
	}
	defer rows.Close()

	var tasks []*models.Task
	for rows.Next() {
		task := &models.Task{}
		err := rows.Scan(
			&task.ID,
			&task.FeatureID,
			&task.Key,
			&task.Title,
			&task.Slug,
			&task.Description,
			&task.Status,
			&task.AgentType,
			&task.Priority,
			&task.DependsOn,
			&task.AssignedAgent,
			&task.FilePath,
			&task.BlockedReason,
			&task.ExecutionOrder,
			&task.CreatedAt,
			&task.UpdatedAt,
			&task.ContextData,
			&task.Size,
		)
		if err != nil {
			return nil, fmt.Errorf("failed to scan task: %w", err)
		}
		tasks = append(tasks, task)
	}

	if err = rows.Err(); err != nil {
		return nil, fmt.Errorf("error iterating tasks: %w", err)
	}

	return tasks, nil
}

// UpdateKey updates the key of a task
func (r *TaskRepository) UpdateKey(ctx context.Context, oldKey string, newKey string) error {
	// Validate new key doesn't already exist
	existing, err := r.GetByKey(ctx, newKey)
	if err == nil && existing != nil {
		return fmt.Errorf("task with key %s already exists", newKey)
	}

	query := `
		UPDATE tasks
		SET key = ?, updated_at = CURRENT_TIMESTAMP
		WHERE key = ?
	`

	result, err := r.db.ExecContext(ctx, query, newKey, oldKey)
	if err != nil {
		return fmt.Errorf("update task key: %w", err)
	}

	rows, err := result.RowsAffected()
	if err != nil {
		return fmt.Errorf("failed to get rows affected: %w", err)
	}
	if rows == 0 {
		return fmt.Errorf("task not found: %s", oldKey)
	}

	return nil
}
