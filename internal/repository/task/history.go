package task

import (
	"context"
	"database/sql"
	"fmt"
	"strings"
	"time"

	"github.com/jwwelbor/shark-task-manager/internal/models"
	"github.com/jwwelbor/shark-task-manager/internal/repository/dbconn"
)

// Deprecated: Use EntityHistoryFilters instead.
// HistoryFilters defines filters for querying task history.
type HistoryFilters struct {
	Agent      *string    // Filter by agent ID
	Since      *time.Time // Filter by timestamp (>= since)
	EpicKey    *string    // Filter by epic key
	FeatureKey *string    // Filter by feature key
	OldStatus  *string    // Filter by old status
	NewStatus  *string    // Filter by new status
	Limit      int        // Maximum number of records to return (default 50)
	Offset     int        // Number of records to skip for pagination
}

// Deprecated: Use EntityHistoryRepository instead.
// TaskHistoryRepository handles CRUD operations for task history.
type TaskHistoryRepository struct {
	db *dbconn.DB
}

// Deprecated: Use NewEntityHistoryRepository instead.
// NewTaskHistoryRepository creates a new TaskHistoryRepository.
func NewTaskHistoryRepository(db *dbconn.DB) *TaskHistoryRepository {
	return &TaskHistoryRepository{db: db}
}

// Deprecated: Use EntityHistoryRepository.Create instead.
// Create creates a new task history record in entity_history (entity_type = 'task').
func (r *TaskHistoryRepository) Create(ctx context.Context, history *models.TaskHistory) error {
	if err := history.Validate(); err != nil {
		return fmt.Errorf("validation failed: %w", err)
	}

	ts := history.Timestamp
	if ts.IsZero() {
		ts = time.Now().UTC()
	}

	query := `
		INSERT INTO entity_history (entity_type, entity_id, from_status, to_status, changed_by, notes, rejection_reason, forced, changed_at)
		VALUES ('task', ?, ?, ?, ?, ?, ?, ?, ?)
	`

	result, err := r.db.ExecContext(ctx, query,
		history.TaskID,
		history.OldStatus,
		history.NewStatus,
		history.Agent,
		history.Notes,
		history.RejectionReason,
		history.Forced,
		dbconn.FormatTime(ts),
	)
	if err != nil {
		return fmt.Errorf("failed to create task history: %w", err)
	}

	id, err := result.LastInsertId()
	if err != nil {
		return fmt.Errorf("failed to get last insert id: %w", err)
	}

	history.ID = id
	if history.Timestamp.IsZero() {
		history.Timestamp = ts
	}
	return nil
}

// Deprecated: Use EntityHistoryRepository.ListByEntity instead.
// ListByTask retrieves all history records for a task from entity_history in
// canonical causal order (id DESC, matching startup reconciliation).
func (r *TaskHistoryRepository) ListByTask(ctx context.Context, taskID int64) ([]*models.TaskHistory, error) {
	query := `
		SELECT id, entity_id, from_status, to_status, changed_by, notes, rejection_reason, forced, changed_at
		FROM entity_history
		WHERE entity_type = 'task' AND entity_id = ?
		ORDER BY id DESC
	`

	rows, err := r.db.QueryContext(ctx, query, taskID)
	if err != nil {
		return nil, fmt.Errorf("failed to list task history: %w", err)
	}
	defer rows.Close()

	return scanTaskHistoryRows(rows, "failed to scan task history", "error iterating task history")
}

// Deprecated: Use EntityHistoryRepository.ListRecent instead.
// ListRecent retrieves recent history records across all tasks from entity_history.
func (r *TaskHistoryRepository) ListRecent(ctx context.Context, limit int) ([]*models.TaskHistory, error) {
	query := `
		SELECT id, entity_id, from_status, to_status, changed_by, notes, forced, changed_at
		FROM entity_history
		WHERE entity_type = 'task'
		ORDER BY ` + historyEpochMillisExpr("changed_at") + ` DESC, id DESC
		LIMIT ?
	`

	rows, err := r.db.QueryContext(ctx, query, limit)
	if err != nil {
		return nil, fmt.Errorf("failed to list recent history: %w", err)
	}
	defer rows.Close()

	var histories []*models.TaskHistory
	for rows.Next() {
		history := &models.TaskHistory{}
		err := rows.Scan(
			&history.ID,
			&history.TaskID,
			&history.OldStatus,
			&history.NewStatus,
			&history.Agent,
			&history.Notes,
			&history.Forced,
			&history.Timestamp,
		)
		if err != nil {
			return nil, fmt.Errorf("failed to scan task history: %w", err)
		}
		histories = append(histories, history)
	}

	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("error iterating task history: %w", err)
	}

	return histories, nil
}

func historyEpochMillisExpr(expr string) string {
	return "CAST(round(unixepoch(replace(CAST(" + expr + " AS TEXT), ' +0000 UTC', 'Z'), 'subsec') * 1000.0) AS INTEGER)"
}

func appendHistoryFilterJoins(filters HistoryFilters) []string {
	var joins []string
	if filters.EpicKey != nil || filters.FeatureKey != nil {
		joins = append(joins, "INNER JOIN tasks t ON eh.entity_id = t.id")
	}
	if filters.EpicKey != nil {
		joins = append(joins, "INNER JOIN features f ON t.feature_id = f.id")
	}
	return joins
}

func appendHistoryScopeFilters(filters HistoryFilters, conditions []string, args []interface{}) ([]string, []interface{}) {
	if filters.EpicKey != nil {
		conditions = append(conditions, "f.key LIKE ?")
		args = append(args, *filters.EpicKey+"%")
	}
	if filters.FeatureKey != nil {
		conditions = append(conditions, "t.feature_id IN (SELECT id FROM features WHERE key = ?)")
		args = append(args, *filters.FeatureKey)
	}
	return conditions, args
}

func appendHistoryAttributeFilters(filters HistoryFilters, conditions []string, args []interface{}) ([]string, []interface{}) {
	if filters.Agent != nil {
		conditions = append(conditions, "eh.changed_by = ?")
		args = append(args, *filters.Agent)
	}
	if filters.Since != nil {
		conditions = append(conditions, historyEpochMillisExpr("eh.changed_at")+" >= "+historyEpochMillisExpr("?"))
		args = append(args, dbconn.FormatTime(*filters.Since))
	}
	if filters.OldStatus != nil {
		conditions = append(conditions, "eh.from_status = ?")
		args = append(args, *filters.OldStatus)
	}
	if filters.NewStatus != nil {
		conditions = append(conditions, "eh.to_status = ?")
		args = append(args, *filters.NewStatus)
	}
	return conditions, args
}

func buildListWithFiltersQuery(filters HistoryFilters) (string, []interface{}) {
	if filters.Limit <= 0 {
		filters.Limit = 50
	}

	query := `
		SELECT DISTINCT eh.id, eh.entity_id, eh.from_status, eh.to_status, eh.changed_by, eh.notes, eh.rejection_reason, eh.forced, eh.changed_at
		FROM entity_history eh
	`
	if joins := appendHistoryFilterJoins(filters); len(joins) > 0 {
		query += "\n" + strings.Join(joins, "\n")
	}

	conditions := []string{"eh.entity_type = 'task'"}
	var args []interface{}
	conditions, args = appendHistoryAttributeFilters(filters, conditions, args)
	conditions, args = appendHistoryScopeFilters(filters, conditions, args)

	query += "\nWHERE " + strings.Join(conditions, " AND ")
	query += "\nORDER BY " + historyEpochMillisExpr("eh.changed_at") + " DESC, eh.id DESC"
	query += "\nLIMIT ? OFFSET ?"
	args = append(args, filters.Limit, filters.Offset)
	return query, args
}

func scanTaskHistoryRows(rows *sql.Rows, scanErrLabel, iterErrLabel string) ([]*models.TaskHistory, error) {
	var histories []*models.TaskHistory
	for rows.Next() {
		history := &models.TaskHistory{}
		err := rows.Scan(
			&history.ID,
			&history.TaskID,
			&history.OldStatus,
			&history.NewStatus,
			&history.Agent,
			&history.Notes,
			&history.RejectionReason,
			&history.Forced,
			&history.Timestamp,
		)
		if err != nil {
			return nil, fmt.Errorf("%s: %w", scanErrLabel, err)
		}
		histories = append(histories, history)
	}

	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("%s: %w", iterErrLabel, err)
	}

	return histories, nil
}

// Deprecated: Use EntityHistoryRepository.ListWithFilters instead.
// ListWithFilters retrieves task history records from entity_history with optional filters.
func (r *TaskHistoryRepository) ListWithFilters(ctx context.Context, filters HistoryFilters) ([]*models.TaskHistory, error) {
	query, args := buildListWithFiltersQuery(filters)
	rows, err := r.db.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, fmt.Errorf("failed to list history with filters: %w", err)
	}
	defer rows.Close()

	return scanTaskHistoryRows(rows, "failed to scan task history", "error iterating task history")
}

// Deprecated: Use EntityHistoryRepository.ListByEntity instead.
// GetHistoryByTaskKey retrieves all history records for a task by its key from
// entity_history in canonical causal order (id ASC, matching startup reconciliation).
func (r *TaskHistoryRepository) GetHistoryByTaskKey(ctx context.Context, taskKey string) ([]*models.TaskHistory, error) {
	query := `
		SELECT eh.id, eh.entity_id, eh.from_status, eh.to_status, eh.changed_by, eh.notes, eh.rejection_reason, eh.forced, eh.changed_at
		FROM entity_history eh
		INNER JOIN tasks t ON eh.entity_id = t.id
		WHERE eh.entity_type = 'task' AND t.key = ?
		ORDER BY eh.id ASC
	`

	rows, err := r.db.QueryContext(ctx, query, taskKey)
	if err != nil {
		return nil, fmt.Errorf("failed to get history by task key: %w", err)
	}
	defer rows.Close()

	return scanTaskHistoryRows(rows, "failed to scan task history", "error iterating task history")
}

// Deprecated: Use EntityHistoryRepository instead.
// GetByID retrieves a single task history record by ID from entity_history.
func (r *TaskHistoryRepository) GetByID(ctx context.Context, id int64) (*models.TaskHistory, error) {
	query := `
		SELECT id, entity_id, from_status, to_status, changed_by, notes, rejection_reason, forced, changed_at
		FROM entity_history
		WHERE entity_type = 'task' AND id = ?
	`

	history := &models.TaskHistory{}
	err := r.db.QueryRowContext(ctx, query, id).Scan(
		&history.ID,
		&history.TaskID,
		&history.OldStatus,
		&history.NewStatus,
		&history.Agent,
		&history.Notes,
		&history.RejectionReason,
		&history.Forced,
		&history.Timestamp,
	)
	if err != nil {
		return nil, fmt.Errorf("failed to get task history by id: %w", err)
	}

	return history, nil
}

// Deprecated: Use EntityHistoryRepository instead.
// GetRejectionHistoryForTask retrieves all rejection records (records with rejection_reason)
// for a task from entity_history in canonical causal order (id DESC).
func (r *TaskHistoryRepository) GetRejectionHistoryForTask(ctx context.Context, taskID int64) ([]*models.TaskHistory, error) {
	query := `
		SELECT id, entity_id, from_status, to_status, changed_by, notes, rejection_reason, forced, changed_at
		FROM entity_history
		WHERE entity_type = 'task' AND entity_id = ? AND rejection_reason IS NOT NULL
		ORDER BY id DESC
	`

	rows, err := r.db.QueryContext(ctx, query, taskID)
	if err != nil {
		return nil, fmt.Errorf("failed to get rejection history for task: %w", err)
	}
	defer rows.Close()

	return scanTaskHistoryRows(rows, "failed to scan rejection history", "error iterating rejection history")
}
