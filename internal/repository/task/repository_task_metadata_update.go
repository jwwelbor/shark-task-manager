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

// UpdateTaskMetadata persists a task edit without writing lifecycle fields.
// The returned task is the persisted snapshot, including the live hold fields.
func (r *TaskRepository) UpdateTaskMetadata(ctx context.Context, task *models.Task, skipResequence, clearDependencies bool) (_ *models.Task, retErr error) {
	ctx, span := tracer.Start(ctx, "TaskRepository.UpdateTaskMetadata",
		trace.WithAttributes(attribute.String("db.key", task.Key)))
	defer func() { repoutil.RecordSpanError(span, retErr); span.End() }()

	if err := r.validateTaskForUpdate(ctx, task); err != nil {
		return nil, err
	}
	if skipResequence && !clearDependencies {
		return writeTaskMetadata(ctx, r.db, task, false)
	}
	return r.updateTaskMetadataInTx(ctx, task, clearDependencies)
}

func (r *TaskRepository) updateTaskMetadataInTx(ctx context.Context, task *models.Task, clearDependencies bool) (*models.Task, error) {
	needsCascade, err := r.executionOrderChanged(ctx, task)
	if err != nil {
		return nil, err
	}
	tx, err := r.db.BeginTxContext(ctx)
	if err != nil {
		return nil, fmt.Errorf("failed to begin transaction: %w", err)
	}
	defer func() { _ = tx.Rollback() }()

	if needsCascade {
		if err := r.cascadeExecutionOrders(ctx, tx, task); err != nil {
			return nil, err
		}
	}
	persisted, err := writeTaskMetadata(ctx, tx, task, needsCascade)
	if err != nil {
		return nil, err
	}
	if clearDependencies {
		if err := clearTaskDependencyRelationships(ctx, tx, task.ID); err != nil {
			return nil, err
		}
	}
	if err := tx.Commit(); err != nil {
		return nil, fmt.Errorf("failed to commit transaction: %w", err)
	}
	return persisted, nil
}

type taskMetadataWriter interface {
	QueryRowContext(ctx context.Context, query string, args ...interface{}) *sql.Row
}

func writeTaskMetadata(ctx context.Context, writer taskMetadataWriter, task *models.Task, resequenced bool) (*models.Task, error) {
	// Set updated_at explicitly so RETURNING reflects the same timestamp the
	// AFTER UPDATE trigger writes.
	query := `UPDATE tasks
		SET title = ?, description = ?, agent_type = ?, priority = ?, depends_on = ?,
		    assigned_agent = ?, file_path = ?, size = ?, updated_at = CURRENT_TIMESTAMP`
	args := []interface{}{
		task.Title, task.Description, task.AgentType, task.Priority, task.DependsOn,
		task.AssignedAgent, task.FilePath, task.Size,
	}
	if !resequenced {
		query += ", execution_order = ?"
		args = append(args, task.ExecutionOrder)
	}
	query += ` WHERE id = ?
		RETURNING id, feature_id, key, title, slug, description, status, agent_type, priority,
		          depends_on, assigned_agent, file_path, blocked_reason, execution_order,
		          created_at, started_at, completed_at, blocked_at, updated_at,
		          completed_by, completion_notes, files_changed, tests_passed,
		          verification_status, time_spent_minutes, context_data, size`
	persisted := &models.Task{}
	err := writer.QueryRowContext(ctx, query, append(args, task.ID)...).Scan(taskScanDests(persisted)...)
	if err == sql.ErrNoRows {
		return nil, fmt.Errorf("task not found with id %d: %w", task.ID, repoerr.ErrNotFound)
	}
	if err != nil {
		return nil, fmt.Errorf("failed to update task: %w", err)
	}
	return persisted, nil
}
