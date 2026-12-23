package task

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"
	"time"

	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/trace"

	"github.com/jwwelbor/shark-task-manager/internal/models"
	"github.com/jwwelbor/shark-task-manager/internal/repository/dbconn"
	"github.com/jwwelbor/shark-task-manager/internal/repository/repoutil"
)

// UpdateStatus atomically updates task status, timestamps, and creates history record
func (r *TaskRepository) UpdateStatus(ctx context.Context, taskID int64, newStatus models.TaskStatus, agent *string, notes *string) (retErr error) {
	ctx, span := tracer.Start(ctx, "TaskRepository.UpdateStatus",
		trace.WithAttributes(
			attribute.String("db.system", "sqlite"),
			attribute.String("db.operation", "UPDATE"),
			attribute.String("db.table", "tasks"),
			attribute.Int64("db.id", taskID),
			attribute.String("db.new_status", string(newStatus)),
		))
	defer func() { repoutil.RecordSpanError(span, retErr); span.End() }()

	// For backward transitions, use notes as rejection reason if provided
	// This maintains API compatibility while supporting the rejection reason requirement
	return r.UpdateStatusForced(ctx, taskID, newStatus, agent, notes, notes, nil, false)
}

// UpdateStatusIfCurrent atomically updates task status only when the current
// stored status still matches expectedStatus (case-insensitive), preserving the
// entity_history side effects of the normal status-update path.
func (r *TaskRepository) UpdateStatusIfCurrent(ctx context.Context, taskID int64, expectedStatus models.TaskStatus, newStatus models.TaskStatus) (bool, error) {
	tx, err := r.db.BeginTxContext(ctx)
	if err != nil {
		return false, fmt.Errorf("failed to begin transaction: %w", err)
	}
	defer func() { _ = tx.Rollback() }()

	updated, err := r.UpdateStatusIfCurrentTx(ctx, tx, taskID, expectedStatus, newStatus)
	if err != nil || !updated {
		return updated, err
	}

	if err := tx.Commit(); err != nil {
		return false, fmt.Errorf("failed to commit transaction: %w", err)
	}
	return true, nil
}

// UpdateStatusIfCurrentTx atomically updates task status inside tx only when the
// stored status still matches expectedStatus (case-insensitive).
func (r *TaskRepository) UpdateStatusIfCurrentTx(ctx context.Context, tx *sql.Tx, taskID int64, expectedStatus models.TaskStatus, newStatus models.TaskStatus) (bool, error) {
	if tx == nil {
		return false, fmt.Errorf("conditionally update task status: transaction is required")
	}

	// This SELECT fetches ancillary fields only (key, timestamps) — it is NOT
	// the compare-and-swap guard. The guard is enforced atomically by the
	// `Guarded: true` UPDATE below.
	var currentStatus string
	var taskKey string
	var startedAt, completedAt, blockedAt sql.NullTime
	err := tx.QueryRowContext(ctx, "SELECT key, status, started_at, completed_at, blocked_at FROM tasks WHERE id = ?", taskID).
		Scan(&taskKey, &currentStatus, &startedAt, &completedAt, &blockedAt)
	if err == sql.ErrNoRows {
		return false, nil
	}
	if err != nil {
		return false, fmt.Errorf("failed to get current task status: %w", err)
	}

	_, err = r.StatusUpdateRawWithTx(ctx, tx, models.StatusUpdateParams{
		TaskID:      taskID,
		NewStatus:   newStatus,
		OldStatus:   string(expectedStatus),
		TaskKey:     taskKey,
		StartedAt:   startedAt,
		CompletedAt: completedAt,
		BlockedAt:   blockedAt,
		Guarded:     true,
	})
	if errors.Is(err, ErrGuardedUpdateStale) {
		return false, nil
	}
	if err != nil {
		return false, fmt.Errorf("failed to conditionally update task status: %w", err)
	}
	return true, nil
}

// UpdateStatusTx updates a task's status, timestamps, and history inside tx.
func (r *TaskRepository) UpdateStatusTx(ctx context.Context, tx *sql.Tx, taskID int64, newStatus models.TaskStatus, agent *string, notes *string) error {
	if tx == nil {
		return fmt.Errorf("update task status: transaction is required")
	}
	_, err := r.updateStatusForcedInternalWithTx(ctx, tx, taskID, newStatus, agent, notes, notes, nil, false)
	return err
}

// UpdateStatusForced atomically updates task status with optional validation bypass
func (r *TaskRepository) UpdateStatusForced(ctx context.Context, taskID int64, newStatus models.TaskStatus, agent *string, notes *string, rejectionReason *string, documentPath *string, force bool) (retErr error) {
	ctx, span := tracer.Start(ctx, "TaskRepository.UpdateStatusForced",
		trace.WithAttributes(
			attribute.String("db.system", "sqlite"),
			attribute.String("db.operation", "UPDATE"),
			attribute.String("db.table", "tasks"),
			attribute.Int64("db.id", taskID),
			attribute.String("db.new_status", string(newStatus)),
		))
	defer func() { repoutil.RecordSpanError(span, retErr); span.End() }()

	_, err := r.updateStatusForcedInternal(ctx, taskID, newStatus, agent, notes, rejectionReason, documentPath, force)
	return err
}

// UpdateStatusForcedWithUnblock atomically updates task status and, when the new
// status is completed or archived, auto-unblocks dependent tasks whose dependencies
// are all satisfied. Returns the keys of auto-unblocked tasks.
func (r *TaskRepository) UpdateStatusForcedWithUnblock(ctx context.Context, taskID int64, newStatus models.TaskStatus, agent *string, notes *string, rejectionReason *string, documentPath *string, force bool) ([]string, error) {
	return r.updateStatusForcedInternal(ctx, taskID, newStatus, agent, notes, rejectionReason, documentPath, force)
}

// updateStatusForcedInternal is the shared implementation for UpdateStatusForced
// and UpdateStatusForcedWithUnblock. It performs the status update and auto-unblock
// in a single transaction, returning any auto-unblocked task keys.
func (r *TaskRepository) updateStatusForcedInternal(ctx context.Context, taskID int64, newStatus models.TaskStatus, agent *string, notes *string, rejectionReason *string, documentPath *string, force bool) ([]string, error) {
	// NOTE: All workflow validation (status enum, transition validity, backward transition checks)
	// is now handled by the service layer via executeStatusTransition() -> StatusUpdateRaw().
	// This method performs the raw database update without business-logic validation.
	// The force parameter is kept for backward compatibility but no longer affects behavior
	// since validation has been removed from this layer.

	// Start transaction
	tx, err := r.db.BeginTxContext(ctx)
	if err != nil {
		return nil, fmt.Errorf("failed to begin transaction: %w", err)
	}
	defer func() { _ = tx.Rollback() }()

	unblockedKeys, err := r.updateStatusForcedInternalWithTx(ctx, tx, taskID, newStatus, agent, notes, rejectionReason, documentPath, force)
	if err != nil {
		return nil, err
	}

	// Commit transaction
	if err := tx.Commit(); err != nil {
		return nil, fmt.Errorf("failed to commit transaction: %w", err)
	}

	return unblockedKeys, nil
}

// updateStatusForcedInternalWithTx performs the forced status update within a caller-provided
// transaction. All validation must be performed by the caller before invoking this method.
func (r *TaskRepository) updateStatusForcedInternalWithTx(ctx context.Context, tx *sql.Tx, taskID int64, newStatus models.TaskStatus, agent *string, notes *string, rejectionReason *string, documentPath *string, force bool) ([]string, error) {
	// Get current task state
	var currentStatus string
	var taskKey string
	var startedAt, completedAt, blockedAt sql.NullTime
	err := tx.QueryRowContext(ctx, "SELECT key, status, started_at, completed_at, blocked_at FROM tasks WHERE id = ?", taskID).
		Scan(&taskKey, &currentStatus, &startedAt, &completedAt, &blockedAt)
	if err == sql.ErrNoRows {
		return nil, fmt.Errorf("task not found with id %d", taskID)
	}
	if err != nil {
		return nil, fmt.Errorf("failed to get current task status: %w", err)
	}

	if force {
		// Log warning when force is used
		fmt.Printf("WARNING: Forced status update from %s to %s (taskID=%d)\n", currentStatus, newStatus, taskID)
	}

	// Update status and timestamps
	query, args := forcedStatusUpdateQuery(newStatus, startedAt, completedAt, blockedAt)

	query += " WHERE id = ?"
	args = append(args, taskID)

	_, err = tx.ExecContext(ctx, query, args...)
	if err != nil {
		return nil, fmt.Errorf("failed to update task status: %w", err)
	}

	// Create history record with rejection reason support
	historyID, err := insertStatusHistory(ctx, tx, taskID, currentStatus, newStatus, agent, notes, rejectionReason, force)
	if err != nil {
		return nil, err
	}

	// Create rejection note if rejection reason is provided and NoteCreator is available
	if err := r.createRejectionNote(ctx, tx, taskID, historyID, currentStatus, newStatus, rejectionReason, agent, documentPath); err != nil {
		return nil, err
	}

	// Auto-unblock dependents when transitioning into a terminal status.
	//
	// FOLLOW-UP: this positional path (UpdateStatusForced /
	// UpdateStatusForcedWithUnblock, 8 exported args) has no channel for the
	// service-resolved terminal-status list, so it uses the documented
	// defaultTaskTerminalStatuses fallback. Giving it config-driven terminality
	// means adding a 9th argument to two exported repository methods and their
	// service callers; the params-based path (StatusUpdateRawWithTx) is the
	// primary transition route and is already config-driven.
	var unblockedKeys []string
	if isTerminalTaskStatus(nil, newStatus) {
		unblockedKeys, err = r.AutoUnblockDependents(ctx, tx, taskKey, nil)
		if err != nil {
			return nil, fmt.Errorf("failed to auto-unblock dependents: %w", err)
		}
	}

	return unblockedKeys, nil
}

// forcedStatusUpdateQuery builds the status UPDATE (without the WHERE clause)
// for the positional forced path, which uses the documented default status
// classifications.
func forcedStatusUpdateQuery(newStatus models.TaskStatus, startedAt, completedAt, blockedAt sql.NullTime) (string, []interface{}) {
	now := time.Now()
	query := "UPDATE tasks SET status = ?"
	args := []interface{}{newStatus}

	// Set appropriate timestamp based on new status
	if isExecutionTaskStatus(nil, newStatus) && !startedAt.Valid {
		query += ", started_at = ?"
		args = append(args, now)
	} else if isTerminalTaskStatus(nil, newStatus) && !completedAt.Valid {
		query += ", completed_at = ?"
		args = append(args, now)
	} else if isBlockedTaskStatus(nil, newStatus) && !blockedAt.Valid {
		query += ", blocked_at = ?"
		args = append(args, now)
	}
	return query, args
}

// insertStatusHistory writes the entity_history row for a task status change
// and returns its ID.
func insertStatusHistory(ctx context.Context, tx *sql.Tx, taskID int64, oldStatus string, newStatus models.TaskStatus, agent, notes, rejectionReason *string, force bool) (int64, error) {
	historyQuery := `
		INSERT INTO entity_history (entity_type, entity_id, from_status, to_status, changed_by, notes, rejection_reason, forced, changed_at)
		VALUES ('task', ?, ?, ?, ?, ?, ?, ?, ?)
	`
	result, err := tx.ExecContext(ctx, historyQuery, taskID, oldStatus, newStatus, agent, notes, rejectionReason, force, dbconn.FormatTime(time.Now()))
	if err != nil {
		return 0, fmt.Errorf("failed to create history record: %w", err)
	}

	historyID, err := result.LastInsertId()
	if err != nil {
		return 0, fmt.Errorf("failed to get history record id: %w", err)
	}
	return historyID, nil
}

// createRejectionNote records a rejection note when a rejection reason is
// present and a NoteCreator is configured; otherwise it does nothing.
func (r *TaskRepository) createRejectionNote(ctx context.Context, tx *sql.Tx, taskID, historyID int64, oldStatus string, newStatus models.TaskStatus, rejectionReason, agent, documentPath *string) error {
	if rejectionReason == nil || strings.TrimSpace(*rejectionReason) == "" || r.noteCreator == nil {
		return nil
	}
	rejectedBy := "system"
	if agent != nil && *agent != "" {
		rejectedBy = *agent
	}

	_, err := r.noteCreator.CreateRejectionNoteWithTx(
		ctx, tx, models.EntityTypeTask, taskID, historyID,
		oldStatus, string(newStatus),
		*rejectionReason, rejectedBy, documentPath,
	)
	if err != nil {
		return fmt.Errorf("failed to create rejection note: %w", err)
	}
	return nil
}
