// Package steprun provides SQLite/Turso persistence for the Schema v38
// step_runs provenance table.
package steprun

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"time"

	"github.com/jwwelbor/shark-task-manager/internal/models"
	"github.com/jwwelbor/shark-task-manager/internal/repository/dbconn"
	"github.com/jwwelbor/shark-task-manager/internal/repository/repoerr"
)

// OutcomeRouteUnavailable is the reserved shark release outcome that closes
// claim-recorded step_runs rows as prework_failed (REQ-F-018).
const OutcomeRouteUnavailable = "route_unavailable"

// Repository handles CRUD and guarded lifecycle transitions for step_runs.
type Repository struct {
	db *dbconn.DB
}

// NewRepository creates a new step_runs Repository.
func NewRepository(db *dbconn.DB) *Repository {
	return &Repository{db: db}
}

// Insert validates and inserts a step_runs row, normalizing entity_key to
// canonical uppercase (TD-299) and returning the assigned row ID.
func (r *Repository) Insert(ctx context.Context, run *models.StepRun) (int64, error) {
	if err := prepareStepRunForInsert(run); err != nil {
		return 0, fmt.Errorf("insert step_run: %w", err)
	}
	const query = `
		INSERT INTO step_runs (
			entity_type, entity_key, step, attempt, launcher,
			requested_model, reported_model, model_class, route_source,
			recorded_by, session_id, run_id, result, failure_class,
			output_tokens, independence, override_reason, started_at, ended_at
		) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
	`
	res, err := r.db.ExecContext(ctx, query,
		string(run.EntityType), run.EntityKey, run.Step, run.Attempt, run.Launcher,
		run.RequestedModel, run.ReportedModel, run.ModelClass, run.RouteSource,
		string(run.RecordedBy), run.SessionID, run.RunID, string(run.Result),
		run.FailureClass, nullIntArg(run.OutputTokens), string(run.Independence),
		run.OverrideReason, dbconn.FormatTime(run.StartedAt), nullTimeArg(run.EndedAt),
	)
	if err != nil {
		return 0, fmt.Errorf("insert step_run: %w", err)
	}
	id, err := res.LastInsertId()
	if err != nil {
		return 0, fmt.Errorf("insert step_run last insert id: %w", err)
	}
	run.ID = id
	return id, nil
}

func prepareStepRunForInsert(run *models.StepRun) error {
	if run == nil {
		return fmt.Errorf("step run is required")
	}
	run.EntityKey = strings.ToUpper(strings.TrimSpace(run.EntityKey))
	if run.Independence == "" {
		run.Independence = models.StepRunIndependenceNotRequired
	}
	if run.StartedAt.IsZero() {
		run.StartedAt = time.Now().UTC()
	}
	return run.Validate()
}

// Finish performs a guarded terminal transition (`WHERE id = ? AND result = 'running'`).
// Non-terminal target states are rejected. When zero rows match the guard, Finish logs
// at DEBUG level and returns (false, nil) without modifying the terminal row (spec §1.3).
func (r *Repository) Finish(
	ctx context.Context,
	id int64,
	result models.StepRunResult,
	failureClass string,
	outputTokens *int,
	reportedModel string,
) (bool, error) {
	if !result.IsTerminal() {
		return false, fmt.Errorf("finish step_run %d: result %q is not a terminal state", id, result)
	}
	const query = `
		UPDATE step_runs
		SET result = ?,
			failure_class = ?,
			output_tokens = ?,
			reported_model = CASE WHEN ? != '' THEN ? ELSE reported_model END,
			ended_at = ?
		WHERE id = ? AND result = 'running'
	`
	res, err := r.db.ExecContext(ctx, query,
		string(result),
		failureClass,
		nullIntArg(outputTokens),
		reportedModel,
		reportedModel,
		dbconn.FormatTime(time.Now().UTC()),
		id,
	)
	if err != nil {
		return false, fmt.Errorf("finish step_run %d: %w", id, err)
	}
	n, err := res.RowsAffected()
	if err != nil {
		return false, fmt.Errorf("finish step_run %d rows affected: %w", id, err)
	}
	if n == 0 {
		slog.DebugContext(ctx, "step_runs guarded finish no-op",
			"id", id,
			"target_result", string(result),
		)
		return false, nil
	}
	return true, nil
}

// FinishBySession closes all open claim-recorded step_runs rows for sessionID.
// Outcome "route_unavailable" closes them as prework_failed; any other outcome
// closes them as succeeded (REQ-F-018).
func (r *Repository) FinishBySession(ctx context.Context, sessionID, outcome string) (int64, error) {
	sessionID = strings.TrimSpace(sessionID)
	if sessionID == "" {
		return 0, fmt.Errorf("finish step_runs by session: session_id is required")
	}
	target := models.StepRunResultSucceeded
	if outcome == OutcomeRouteUnavailable {
		target = models.StepRunResultPreworkFailed
	}
	const query = `
		UPDATE step_runs
		SET result = ?, ended_at = ?
		WHERE session_id = ? AND recorded_by = 'claim' AND result = 'running'
	`
	res, err := r.db.ExecContext(ctx, query,
		string(target),
		dbconn.FormatTime(time.Now().UTC()),
		sessionID,
	)
	if err != nil {
		return 0, fmt.Errorf("finish step_runs by session %q: %w", sessionID, err)
	}
	n, err := res.RowsAffected()
	if err != nil {
		return 0, fmt.Errorf("finish step_runs by session %q rows affected: %w", sessionID, err)
	}
	if n == 0 {
		slog.DebugContext(ctx, "step_runs guarded finish-by-session no-op",
			"session_id", sessionID,
			"target_result", string(target),
		)
	}
	return n, nil
}

// GetByID retrieves a step_runs row by ID, wrapping sql.ErrNoRows with repoerr.ErrNotFound.
func (r *Repository) GetByID(ctx context.Context, id int64) (*models.StepRun, error) {
	const query = `
		SELECT
			id, entity_type, entity_key, step, attempt, launcher,
			requested_model, reported_model, model_class, route_source,
			recorded_by, session_id, run_id, result, failure_class,
			output_tokens, independence, override_reason, started_at, ended_at
		FROM step_runs
		WHERE id = ?
	`
	sr, err := scanStepRun(r.db.QueryRowContext(ctx, query, id))
	if errors.Is(err, sql.ErrNoRows) {
		return nil, fmt.Errorf("step_run %d not found: %w", id, repoerr.ErrNotFound)
	}
	if err != nil {
		return nil, fmt.Errorf("get step_run %d: %w", id, err)
	}
	return sr, nil
}

func scanStepRun(row *sql.Row) (*models.StepRun, error) {
	var (
		sr           models.StepRun
		entityType   string
		recordedBy   string
		result       string
		independence string
		outputTokens sql.NullInt64
		startedRaw   any
		endedRaw     any
	)
	err := row.Scan(
		&sr.ID, &entityType, &sr.EntityKey, &sr.Step, &sr.Attempt, &sr.Launcher,
		&sr.RequestedModel, &sr.ReportedModel, &sr.ModelClass, &sr.RouteSource,
		&recordedBy, &sr.SessionID, &sr.RunID, &result, &sr.FailureClass,
		&outputTokens, &independence, &sr.OverrideReason, &startedRaw, &endedRaw,
	)
	if err != nil {
		return nil, err
	}
	return hydrateStepRun(&sr, entityType, recordedBy, result, independence, outputTokens, startedRaw, endedRaw)
}

func hydrateStepRun(
	sr *models.StepRun,
	entityType, recordedBy, result, independence string,
	outputTokens sql.NullInt64,
	startedRaw, endedRaw any,
) (*models.StepRun, error) {
	sr.EntityType = models.EntityType(entityType)
	sr.RecordedBy = models.StepRunRecordedBy(recordedBy)
	sr.Result = models.StepRunResult(result)
	sr.Independence = models.StepRunIndependence(independence)
	if outputTokens.Valid {
		v := int(outputTokens.Int64)
		sr.OutputTokens = &v
	}
	startedAt, err := parseScannedTime(startedRaw)
	if err != nil {
		return nil, fmt.Errorf("parse started_at: %w", err)
	}
	sr.StartedAt = startedAt
	if endedRaw != nil {
		endedAt, err := parseScannedTime(endedRaw)
		if err != nil {
			return nil, fmt.Errorf("parse ended_at: %w", err)
		}
		sr.EndedAt = &endedAt
	}
	return sr, nil
}

func parseScannedTime(raw any) (time.Time, error) {
	switch v := raw.(type) {
	case time.Time:
		return v.UTC(), nil
	case string:
		return parseTimeString(v)
	case []byte:
		return parseTimeString(string(v))
	default:
		return time.Time{}, fmt.Errorf("unsupported timestamp type %T", raw)
	}
}

func parseTimeString(s string) (time.Time, error) {
	layouts := []string{
		dbconn.TimeFormat,
		time.RFC3339Nano,
		time.RFC3339,
		"2006-01-02 15:04:05",
		"2006-01-02T15:04:05",
	}
	for _, layout := range layouts {
		if t, err := time.Parse(layout, s); err == nil {
			return t.UTC(), nil
		}
	}
	return time.Time{}, fmt.Errorf("unrecognized timestamp format %q", s)
}

func nullIntArg(v *int) any {
	if v == nil {
		return nil
	}
	return *v
}

func nullTimeArg(t *time.Time) any {
	if t == nil {
		return nil
	}
	return dbconn.FormatTime(*t)
}
