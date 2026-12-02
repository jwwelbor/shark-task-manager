// Package repository provides data access layer with context support.
//
// All repository methods accept context.Context as the first parameter to support:
// - Request cancellation
// - Timeout management
// - Distributed tracing
// - Request-scoped values
//
// Callers should create contexts appropriately:
// - HTTP handlers: Use r.Context() from http.Request
// - CLI commands: Use context.WithTimeout(context.Background(), timeout)
// - Tests: Use context.Background() or context.WithTimeout()
//
// Example:
//
//	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
//	defer cancel()
//
//	task, err := repo.GetByID(ctx, taskID)
//	if err != nil {
//	    return err
//	}
package task

import (
	"context"
	"database/sql"
	"fmt"

	"github.com/jwwelbor/shark-task-manager/internal/config"
	"github.com/jwwelbor/shark-task-manager/internal/models"
	"github.com/jwwelbor/shark-task-manager/internal/repository/dbconn"
	"github.com/jwwelbor/shark-task-manager/internal/repository/repoutil"
)

var tracer = repoutil.NewTracer("internal/repository/task")

// ErrGuardedUpdateStale re-exports models.ErrGuardedUpdateStale for callers
// within this package; see models.ErrGuardedUpdateStale for the contract.
var ErrGuardedUpdateStale = models.ErrGuardedUpdateStale

// NoteCreator is a minimal interface for creating rejection notes within a transaction.
// It is defined here (in the task package scope) to avoid an import cycle between
// the task repository and the note repository sub-packages.
//
// EntityNoteRepository satisfies this interface; callers can inject it via
// NewTaskRepositoryWithNoteCreator or via the root-package NewTaskRepository wrapper
// in aliases.go which wires note.EntityNoteRepository as the NoteCreator.
type NoteCreator interface {
	CreateRejectionNoteWithTx(ctx context.Context, tx *sql.Tx,
		entityType models.EntityType, entityID int64, historyID int64,
		fromStatus, toStatus, reason, rejectedBy string, documentPath *string,
	) (*models.EntityNote, error)
}

// TaskRepository handles CRUD operations for tasks
type TaskRepository struct {
	db          *dbconn.DB
	noteCreator NoteCreator // optional; nil means rejection notes are silently skipped
}

// NewTaskRepository creates a TaskRepository without rejection note support.
// This is the simple constructor for use within the task package and tests.
// For full rejection note support, use NewTaskRepositoryWithNoteCreator or
// the root package NewTaskRepository (defined in aliases.go).
func NewTaskRepository(db *dbconn.DB) *TaskRepository {
	return &TaskRepository{db: db}
}

// NewTaskRepositoryWithNoteCreator creates a TaskRepository with explicit rejection note support.
// When noteCreator is non-nil, rejection notes are created on forced status updates.
// When noteCreator is nil, rejection note creation is silently skipped (graceful degradation).
// Most callers should use the root package NewTaskRepository (defined in aliases.go) which
// automatically wires note.EntityNoteRepository as the NoteCreator.
func NewTaskRepositoryWithNoteCreator(db *dbconn.DB, noteCreator NoteCreator) *TaskRepository {
	return &TaskRepository{db: db, noteCreator: noteCreator}
}

// NewTaskRepositoryWithWorkflow creates a new TaskRepository.
// Deprecated: The workflow parameter is ignored. Use NewTaskRepository instead.
// This constructor is kept temporarily for backward compatibility with callers
// that pass a workflow config. It will be removed in a future cleanup.
func NewTaskRepositoryWithWorkflow(db *dbconn.DB, _ *config.WorkflowConfig) *TaskRepository {
	return &TaskRepository{db: db}
}

// BeginTx starts a new database transaction for use by the service layer.
// Services own transaction boundaries per Standard 8; repositories participate
// in service-owned transactions by accepting *sql.Tx parameters.
func (r *TaskRepository) BeginTx(ctx context.Context) (*sql.Tx, error) {
	return r.db.BeginTxContext(ctx)
}

// queryTasks is a helper function to execute task queries
func (r *TaskRepository) queryTasks(ctx context.Context, query string, args ...interface{}) ([]*models.Task, error) {
	rows, err := r.db.QueryContext(ctx, query, args...)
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
			&task.StartedAt,
			&task.CompletedAt,
			&task.BlockedAt,
			&task.UpdatedAt,
			&task.CompletedBy,
			&task.CompletionNotes,
			&task.FilesChanged,
			&task.TestsPassed,
			&task.VerificationStatus,
			&task.TimeSpentMinutes,
			&task.ContextData,
			&task.Size,
		)
		if err != nil {
			return nil, fmt.Errorf("failed to scan task: %w", err)
		}
		tasks = append(tasks, task)
	}

	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("error iterating tasks: %w", err)
	}

	return tasks, nil
}

// taskScanDests returns the scan destinations for the full task column list
// shared by the single-task SELECT queries.
func taskScanDests(task *models.Task) []any {
	return []any{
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
		&task.StartedAt,
		&task.CompletedAt,
		&task.BlockedAt,
		&task.UpdatedAt,
		&task.CompletedBy,
		&task.CompletionNotes,
		&task.FilesChanged,
		&task.TestsPassed,
		&task.VerificationStatus,
		&task.TimeSpentMinutes,
		&task.ContextData,
		&task.Size,
	}
}
