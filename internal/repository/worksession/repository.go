package worksession

import (
	"context"
	"database/sql"
	"fmt"
	"strings"
	"time"

	"github.com/jwwelbor/shark-task-manager/internal/models"
	"github.com/jwwelbor/shark-task-manager/internal/repository/dbconn"
	repoerr "github.com/jwwelbor/shark-task-manager/internal/repository/repoerr"
)

// WorkSessionRepository handles CRUD operations for work sessions
type WorkSessionRepository struct {
	db *dbconn.DB
}

// NewWorkSessionRepository creates a new WorkSessionRepository
func NewWorkSessionRepository(db *dbconn.DB) *WorkSessionRepository {
	return &WorkSessionRepository{db: db}
}

// Open inserts a new session row for a leased entity. Timestamps are bound
// as canonical text (dbconn.FormatTime) so the stored value is parseable and
// identical across drivers. Callers are expected to close any prior open
// session for the entity first (see CloseOpenForEntity) — Open itself does
// not guard, so a claim-steal can hand over cleanly.
func (r *WorkSessionRepository) Open(ctx context.Context, session *models.WorkSession) error {
	entityType := strings.TrimSpace(session.EntityType)
	if entityType == "" && session.TaskID != 0 {
		entityType = string(models.EntityTypeTask)
	}
	session.EntityType = entityType

	if err := session.Validate(); err != nil {
		return fmt.Errorf("validation failed: %w", err)
	}

	var taskID interface{}
	if session.TaskID != 0 {
		taskID = session.TaskID
	}

	query := `
		INSERT INTO work_sessions (
			entity_type, entity_key, task_id, agent_id, session_id, started_at
		)
		VALUES (?, ?, ?, ?, ?, ?)
	`
	result, err := r.db.ExecContext(ctx, query,
		entityType,
		session.EntityKey,
		taskID,
		session.AgentID,
		session.SessionID,
		dbconn.FormatTime(session.StartedAt),
	)
	if err != nil {
		return fmt.Errorf("failed to open work session: %w", err)
	}

	id, err := result.LastInsertId()
	if err != nil {
		return fmt.Errorf("failed to get last insert id: %w", err)
	}
	session.ID = id
	return nil
}

// CloseOpenForEntity ends every open session for an entity, stamping the
// given outcome and end time. Returns the number of sessions closed (0 when
// none were open — callers treat that as a no-op, not an error).
func (r *WorkSessionRepository) CloseOpenForEntity(ctx context.Context, entityType, entityKey, outcome string, endedAt time.Time) (int64, error) {
	if err := models.ValidateSessionOutcome(outcome); err != nil {
		return 0, err
	}
	query := `
		UPDATE work_sessions
		SET ended_at = ?, outcome = ?
		WHERE entity_type = ? AND entity_key = ? AND ended_at IS NULL
	`
	result, err := r.db.ExecContext(ctx, query, dbconn.FormatTime(endedAt), outcome, entityType, entityKey)
	if err != nil {
		return 0, fmt.Errorf("failed to close work sessions for %s %s: %w", entityType, entityKey, err)
	}
	n, err := result.RowsAffected()
	if err != nil {
		return 0, fmt.Errorf("failed to read rows affected: %w", err)
	}
	return n, nil
}

// Create creates a new work session
func (r *WorkSessionRepository) Create(ctx context.Context, session *models.WorkSession) error {
	if err := session.Validate(); err != nil {
		return fmt.Errorf("validation failed: %w", err)
	}

	// Check if there's already an active session for this task
	activeSession, err := r.GetActiveSessionByTaskID(ctx, session.TaskID)
	if err != nil && err != sql.ErrNoRows {
		return fmt.Errorf("failed to check for active session: %w", err)
	}
	if activeSession != nil {
		return fmt.Errorf("task already has an active work session started at %s", activeSession.StartedAt.Format(time.RFC3339))
	}

	query := `
		INSERT INTO work_sessions (
			task_id, agent_id, started_at, ended_at, outcome, session_notes, context_snapshot
		)
		VALUES (?, ?, ?, ?, ?, ?, ?)
	`

	result, err := r.db.ExecContext(ctx, query,
		session.TaskID,
		session.AgentID,
		dbconn.FormatTime(session.StartedAt),
		nullFormattedTime(session.EndedAt),
		session.Outcome,
		session.SessionNotes,
		session.ContextSnapshot,
	)
	if err != nil {
		return fmt.Errorf("failed to create work session: %w", err)
	}

	id, err := result.LastInsertId()
	if err != nil {
		return fmt.Errorf("failed to get last insert id: %w", err)
	}

	session.ID = id
	return nil
}

// GetByID retrieves a work session by its ID
func (r *WorkSessionRepository) GetByID(ctx context.Context, id int64) (*models.WorkSession, error) {
	query := `
		SELECT id, task_id, agent_id, started_at, ended_at, outcome, session_notes, context_snapshot, created_at
		FROM work_sessions
		WHERE id = ?
	`

	session := &models.WorkSession{}
	var scannedTaskID sql.NullInt64
	err := r.db.QueryRowContext(ctx, query, id).Scan(
		&session.ID,
		&scannedTaskID,
		&session.AgentID,
		&session.StartedAt,
		&session.EndedAt,
		&session.Outcome,
		&session.SessionNotes,
		&session.ContextSnapshot,
		&session.CreatedAt,
	)

	if err == sql.ErrNoRows {
		return nil, fmt.Errorf("work session not found with id %d: %w", id, repoerr.ErrNotFound)
	}
	if err != nil {
		return nil, fmt.Errorf("failed to get work session: %w", err)
	}
	if scannedTaskID.Valid {
		session.TaskID = scannedTaskID.Int64
	}

	return session, nil
}

// GetByTaskID retrieves all work sessions for a task
func (r *WorkSessionRepository) GetByTaskID(ctx context.Context, taskID int64) ([]*models.WorkSession, error) {
	query := `
		SELECT id, task_id, agent_id, started_at, ended_at, outcome, session_notes, context_snapshot, created_at
		FROM work_sessions
		WHERE task_id = ?
		ORDER BY started_at DESC
	`

	rows, err := r.db.QueryContext(ctx, query, taskID)
	if err != nil {
		return nil, fmt.Errorf("failed to query work sessions: %w", err)
	}
	defer rows.Close()

	var sessions []*models.WorkSession
	for rows.Next() {
		session := &models.WorkSession{}
		var scannedTaskID sql.NullInt64
		err := rows.Scan(
			&session.ID,
			&scannedTaskID,
			&session.AgentID,
			&session.StartedAt,
			&session.EndedAt,
			&session.Outcome,
			&session.SessionNotes,
			&session.ContextSnapshot,
			&session.CreatedAt,
		)
		if err != nil {
			return nil, fmt.Errorf("failed to scan work session: %w", err)
		}
		if scannedTaskID.Valid {
			session.TaskID = scannedTaskID.Int64
		}
		sessions = append(sessions, session)
	}

	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("error iterating work sessions: %w", err)
	}

	return sessions, nil
}

// GetActiveSessionByTaskID retrieves the active session for a task (ended_at IS NULL)
func (r *WorkSessionRepository) GetActiveSessionByTaskID(ctx context.Context, taskID int64) (*models.WorkSession, error) {
	query := `
		SELECT id, task_id, agent_id, started_at, ended_at, outcome, session_notes, context_snapshot, created_at
		FROM work_sessions
		WHERE task_id = ? AND ended_at IS NULL
		LIMIT 1
	`

	session := &models.WorkSession{}
	var scannedTaskID sql.NullInt64
	err := r.db.QueryRowContext(ctx, query, taskID).Scan(
		&session.ID,
		&scannedTaskID,
		&session.AgentID,
		&session.StartedAt,
		&session.EndedAt,
		&session.Outcome,
		&session.SessionNotes,
		&session.ContextSnapshot,
		&session.CreatedAt,
	)

	if err == sql.ErrNoRows {
		return nil, sql.ErrNoRows
	}
	if err != nil {
		return nil, fmt.Errorf("failed to get active work session: %w", err)
	}
	if scannedTaskID.Valid {
		session.TaskID = scannedTaskID.Int64
	}

	return session, nil
}

// EndSession ends an active work session with outcome and notes
func (r *WorkSessionRepository) EndSession(ctx context.Context, sessionID int64, outcome models.SessionOutcome, notes *string) error {
	if err := models.ValidateSessionOutcome(string(outcome)); err != nil {
		return err
	}

	query := `
		UPDATE work_sessions
		SET ended_at = ?, outcome = ?, session_notes = ?
		WHERE id = ? AND ended_at IS NULL
	`

	result, err := r.db.ExecContext(ctx, query, dbconn.FormatTime(time.Now().UTC()), outcome, notes, sessionID)
	if err != nil {
		return fmt.Errorf("failed to end work session: %w", err)
	}

	rowsAffected, err := result.RowsAffected()
	if err != nil {
		return fmt.Errorf("failed to get rows affected: %w", err)
	}

	if rowsAffected == 0 {
		return fmt.Errorf("work session %d not found or already ended: %w", sessionID, repoerr.ErrNotFound)
	}

	return nil
}

// Update updates a work session
func (r *WorkSessionRepository) Update(ctx context.Context, session *models.WorkSession) error {
	if err := session.Validate(); err != nil {
		return fmt.Errorf("validation failed: %w", err)
	}

	query := `
		UPDATE work_sessions
		SET task_id = ?, agent_id = ?, started_at = ?, ended_at = ?, outcome = ?, session_notes = ?, context_snapshot = ?
		WHERE id = ?
	`

	result, err := r.db.ExecContext(ctx, query,
		session.TaskID,
		session.AgentID,
		dbconn.FormatTime(session.StartedAt),
		nullFormattedTime(session.EndedAt),
		session.Outcome,
		session.SessionNotes,
		session.ContextSnapshot,
		session.ID,
	)
	if err != nil {
		return fmt.Errorf("failed to update work session: %w", err)
	}

	rowsAffected, err := result.RowsAffected()
	if err != nil {
		return fmt.Errorf("failed to get rows affected: %w", err)
	}

	if rowsAffected == 0 {
		return fmt.Errorf("work session not found with id %d: %w", session.ID, repoerr.ErrNotFound)
	}

	return nil
}

func nullFormattedTime(ts sql.NullTime) interface{} {
	if !ts.Valid {
		return nil
	}
	return dbconn.FormatTime(ts.Time)
}

// Delete deletes a work session
func (r *WorkSessionRepository) Delete(ctx context.Context, id int64) error {
	query := `DELETE FROM work_sessions WHERE id = ?`

	result, err := r.db.ExecContext(ctx, query, id)
	if err != nil {
		return fmt.Errorf("failed to delete work session: %w", err)
	}

	rowsAffected, err := result.RowsAffected()
	if err != nil {
		return fmt.Errorf("failed to get rows affected: %w", err)
	}

	if rowsAffected == 0 {
		return fmt.Errorf("work session not found with id %d: %w", id, repoerr.ErrNotFound)
	}

	return nil
}
