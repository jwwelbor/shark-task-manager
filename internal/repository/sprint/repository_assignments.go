package sprint

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/jwwelbor/shark-task-manager/internal/keys"
	"github.com/jwwelbor/shark-task-manager/internal/models"
	repoerr "github.com/jwwelbor/shark-task-manager/internal/repository/repoerr"
)

// BacklogItem is a read-only projection returned by ListBacklog (assigned items)
// and ListUnassignedBacklog (unassigned items).
//
// Key and EntityKey carry the same value — both field names are supported for
// backward compatibility (EntityKey was introduced in T-E19-F03; Key was added
// in T-E19-F05 to match the service-layer interface spec).
type BacklogItem struct {
	AssignmentID   int64     `json:"assignment_id,omitempty"`
	SprintID       int64     `json:"sprint_id,omitempty"`
	EntityType     string    `json:"entity_type"`
	EntityID       int64     `json:"entity_id"`
	EntityKey      string    `json:"entity_key"`
	Key            string    `json:"key"` // alias for EntityKey; populated from the same DB column
	Title          string    `json:"title"`
	Status         string    `json:"status,omitempty"`
	AgentType      *string   `json:"agent_type,omitempty"`
	Priority       int       `json:"priority,omitempty"`
	ExecutionOrder *int      `json:"execution_order,omitempty"`
	Size           *int      `json:"size,omitempty"`
	AssignedAt     time.Time `json:"assigned_at,omitempty"`
	SprintOrder    *int      `json:"sprint_order,omitempty"` // nullable; nil = unordered
}

// AssignmentWithSize joins sprint_assignments with entity size data.
// Used by the service layer to compute capacity allocation and readiness scores.
// Title is included so the service can populate UnsizedEntities/OversizedEntities
// lists without an extra query. DependsOn is included for task dependency checking
// (Factor 2 of the readiness score). Non-task entities always have empty DependsOn.
type AssignmentWithSize struct {
	EntityType string
	EntityID   int64
	Key        string
	Title      string
	AgentType  *string
	Size       *int
	DependsOn  string // JSON array string from tasks.depends_on; empty for non-task entities
}

// AddAssignment inserts a sprint_assignments row for the given entity.
// Returns an error if the entity already has an active assignment (partial
// unique index idx_sprint_assignments_active_one fires at DB level).
// If assignment.SprintOrder is non-nil, its value is written to the
// sprint_order column; otherwise the column is left NULL (unordered).
func (r *SprintRepository) AddAssignment(ctx context.Context, assignment *models.SprintAssignment) error {
	if err := assignment.Validate(); err != nil {
		return fmt.Errorf("invalid assignment: %w", err)
	}
	if assignment.AssignedAt.IsZero() {
		assignment.AssignedAt = time.Now().UTC()
	}

	query := `
		INSERT INTO sprint_assignments (sprint_id, entity_type, entity_id, assigned_at, sprint_order)
		VALUES (?, ?, ?, ?, ?)
	`
	result, err := r.db.ExecContext(ctx, query,
		assignment.SprintID,
		assignment.EntityType,
		assignment.EntityID,
		assignment.AssignedAt,
		assignment.SprintOrder, // nil → SQL NULL
	)
	if err != nil {
		return fmt.Errorf("failed to add assignment: %w", err)
	}

	id, err := result.LastInsertId()
	if err != nil {
		return fmt.Errorf("failed to get last insert id: %w", err)
	}
	assignment.ID = id
	return nil
}

// AddAssignmentTx inserts an assignment in the caller-owned transaction.
func (r *SprintRepository) AddAssignmentTx(ctx context.Context, tx *sql.Tx, assignment *models.SprintAssignment) error {
	if err := assignment.Validate(); err != nil {
		return fmt.Errorf("invalid assignment: %w", err)
	}
	if assignment.AssignedAt.IsZero() {
		assignment.AssignedAt = time.Now().UTC()
	}
	result, err := tx.ExecContext(ctx,
		"INSERT INTO sprint_assignments (sprint_id, entity_type, entity_id, assigned_at, sprint_order) VALUES (?, ?, ?, ?, ?)",
		assignment.SprintID, assignment.EntityType, assignment.EntityID,
		assignment.AssignedAt, assignment.SprintOrder)
	if err != nil {
		return fmt.Errorf("failed to add assignment: %w", err)
	}
	id, err := result.LastInsertId()
	if err != nil {
		return fmt.Errorf("failed to get assignment insert id: %w", err)
	}
	assignment.ID = id
	return nil
}

// RemoveAssignment soft-deletes an active assignment by setting removed_at to now.
// Returns an error if no active assignment exists.
func (r *SprintRepository) RemoveAssignment(ctx context.Context, sprintID int64, entityType string, entityID int64) error {
	query := `
		UPDATE sprint_assignments
		SET removed_at = ?
		WHERE sprint_id = ? AND entity_type = ? AND entity_id = ? AND removed_at IS NULL
	`
	result, err := r.db.ExecContext(ctx, query, time.Now().UTC(), sprintID, entityType, entityID)
	if err != nil {
		return fmt.Errorf("failed to remove assignment: %w", err)
	}

	rows, err := result.RowsAffected()
	if err != nil {
		return fmt.Errorf("failed to get rows affected: %w", err)
	}
	if rows == 0 {
		return fmt.Errorf("no active assignment found for entity_type=%q entity_id=%d in sprint %d",
			entityType, entityID, sprintID)
	}
	return nil
}

// GetActiveAssignment returns the active (non-removed) assignment for an entity,
// or nil if no active assignment exists.
func (r *SprintRepository) GetActiveAssignment(ctx context.Context, entityType string, entityID int64) (*models.SprintAssignment, error) {
	query := `
		SELECT id, sprint_id, entity_type, entity_id, assigned_at, removed_at, sprint_order
		FROM sprint_assignments
		WHERE entity_type = ? AND entity_id = ? AND removed_at IS NULL
		LIMIT 1
	`
	row := r.db.QueryRowContext(ctx, query, entityType, entityID)
	a := &models.SprintAssignment{}
	var sprintOrder sql.NullInt64
	err := row.Scan(&a.ID, &a.SprintID, &a.EntityType, &a.EntityID, flexTime{&a.AssignedAt}, flexNullTime{&a.RemovedAt}, &sprintOrder)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("failed to get active assignment: %w", err)
	}
	if sprintOrder.Valid {
		v := int(sprintOrder.Int64)
		a.SprintOrder = &v
	}
	return a, nil
}

// ListAssignments returns all active (non-removed) assignments for a sprint.
// If entityType is non-nil, results are limited to that entity type.
func (r *SprintRepository) ListAssignments(ctx context.Context, sprintID int64, entityType *string) ([]*models.SprintAssignment, error) {
	query := `
		SELECT id, sprint_id, entity_type, entity_id, assigned_at, removed_at, sprint_order
		FROM sprint_assignments
		WHERE sprint_id = ? AND removed_at IS NULL
	`
	args := []interface{}{sprintID}
	if entityType != nil {
		query += " AND entity_type = ?"
		args = append(args, *entityType)
	}
	query += " ORDER BY assigned_at"

	rows, err := r.db.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, fmt.Errorf("failed to list assignments: %w", err)
	}
	defer rows.Close()

	var assignments []*models.SprintAssignment
	for rows.Next() {
		a := &models.SprintAssignment{}
		var sprintOrder sql.NullInt64
		if err := rows.Scan(&a.ID, &a.SprintID, &a.EntityType, &a.EntityID, flexTime{&a.AssignedAt}, flexNullTime{&a.RemovedAt}, &sprintOrder); err != nil {
			return nil, fmt.Errorf("failed to scan assignment: %w", err)
		}
		if sprintOrder.Valid {
			v := int(sprintOrder.Int64)
			a.SprintOrder = &v
		}
		assignments = append(assignments, a)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("error iterating assignments: %w", err)
	}
	return assignments, nil
}

// GetTaskIDByKey resolves a task key to its database ID.
// Returns an error if the key does not exist.
func (r *SprintRepository) GetTaskIDByKey(ctx context.Context, key string) (int64, error) {
	var id int64
	err := r.db.QueryRowContext(ctx,
		`SELECT id FROM tasks WHERE UPPER(key) = UPPER(?)`, key,
	).Scan(&id)
	if errors.Is(err, sql.ErrNoRows) {
		return 0, fmt.Errorf("task not found with key %q: %w", key, repoerr.ErrNotFound)
	}
	if err != nil {
		return 0, fmt.Errorf("failed to get task id by key: %w", err)
	}
	return id, nil
}

// GetBugIDByKey resolves a bug key to its database ID.
// Returns an error if the key does not exist.
func (r *SprintRepository) GetBugIDByKey(ctx context.Context, key string) (int64, error) {
	var id int64
	err := r.db.QueryRowContext(ctx,
		`SELECT id FROM bugs WHERE UPPER(key) = UPPER(?)`, key,
	).Scan(&id)
	if errors.Is(err, sql.ErrNoRows) {
		return 0, fmt.Errorf("bug not found with key %q: %w", key, repoerr.ErrNotFound)
	}
	if err != nil {
		return 0, fmt.Errorf("failed to get bug id by key: %w", err)
	}
	return id, nil
}

// GetChangeCardIDByKey resolves a change-card key to its database ID.
// Returns an error if the key does not exist.
func (r *SprintRepository) GetChangeCardIDByKey(ctx context.Context, key string) (int64, error) {
	lookupKeys := []string{key}
	if canonical, err := keys.NormalizeChangeKey(key); err == nil {
		lookupKeys = []string{canonical}
		if !strings.EqualFold(canonical, key) {
			lookupKeys = append(lookupKeys, key)
		}
	}

	for _, lookupKey := range lookupKeys {
		var id int64
		err := r.db.QueryRowContext(ctx,
			`SELECT id FROM change_cards WHERE UPPER(key) = UPPER(?)`, lookupKey,
		).Scan(&id)
		if err == nil {
			return id, nil
		}
		if !errors.Is(err, sql.ErrNoRows) {
			return 0, fmt.Errorf("failed to get change_card id by key: %w", err)
		}
	}
	return 0, fmt.Errorf("change_card not found with key %q: %w", key, repoerr.ErrNotFound)
}

// GetTechDebtIDByKey resolves a tech-debt key to its database ID.
// Returns an error if the key does not exist.
func (r *SprintRepository) GetTechDebtIDByKey(ctx context.Context, key string) (int64, error) {
	var id int64
	err := r.db.QueryRowContext(ctx,
		`SELECT id FROM tech_debts WHERE UPPER(key) = UPPER(?)`, key,
	).Scan(&id)
	if errors.Is(err, sql.ErrNoRows) {
		return 0, fmt.Errorf("tech_debt not found with key %q: %w", key, repoerr.ErrNotFound)
	}
	if err != nil {
		return 0, fmt.Errorf("failed to get tech_debt id by key: %w", err)
	}
	return id, nil
}

// GetEpicIDByKey resolves an epic key (e.g. "E19") to its database ID.
func (r *SprintRepository) GetEpicIDByKey(ctx context.Context, key string) (int64, error) {
	var id int64
	err := r.db.QueryRowContext(ctx,
		`SELECT id FROM epics WHERE UPPER(key) = UPPER(?)`, key,
	).Scan(&id)
	if errors.Is(err, sql.ErrNoRows) {
		return 0, fmt.Errorf("epic not found with key %q: %w", key, repoerr.ErrNotFound)
	}
	if err != nil {
		return 0, fmt.Errorf("failed to get epic id by key: %w", err)
	}
	return id, nil
}

// GetFeatureIDByKey resolves a fully-qualified feature key (e.g. "E19-F09")
// to its database ID. Returns an error if the key does not exist.
func (r *SprintRepository) GetFeatureIDByKey(ctx context.Context, key string) (int64, error) {
	var id int64
	err := r.db.QueryRowContext(ctx,
		`SELECT id FROM features WHERE UPPER(key) = UPPER(?)`, key,
	).Scan(&id)
	if errors.Is(err, sql.ErrNoRows) {
		return 0, fmt.Errorf("feature not found with key %q: %w", key, repoerr.ErrNotFound)
	}
	if err != nil {
		return 0, fmt.Errorf("failed to get feature id by key: %w", err)
	}
	return id, nil
}

// ReassignToSprintTx updates the sprint_id on a set of active sprint_assignments
// rows to newSprintID and clears sprint_order in the same UPDATE.
func (r *SprintRepository) ReassignToSprintTx(ctx context.Context, tx *sql.Tx, assignmentIDs []int64, newSprintID int64) error {
	if len(assignmentIDs) == 0 {
		return nil
	}

	placeholders := strings.TrimSuffix(strings.Repeat("?,", len(assignmentIDs)), ",")
	query := fmt.Sprintf(
		`UPDATE sprint_assignments SET sprint_id = ?, sprint_order = NULL WHERE id IN (%s)`,
		placeholders,
	)

	args := make([]interface{}, 0, 1+len(assignmentIDs))
	args = append(args, newSprintID)
	for _, id := range assignmentIDs {
		args = append(args, id)
	}

	if _, err := tx.ExecContext(ctx, query, args...); err != nil {
		return fmt.Errorf("failed to reassign assignments to sprint %d: %w", newSprintID, err)
	}
	return nil
}

// DropAssignmentsTx soft-deletes a set of sprint_assignments by setting
// removed_at = NOW() AND sprint_order = NULL in the same UPDATE statement.
func (r *SprintRepository) DropAssignmentsTx(ctx context.Context, tx *sql.Tx, assignmentIDs []int64) error {
	if len(assignmentIDs) == 0 {
		return nil
	}

	placeholders := strings.TrimSuffix(strings.Repeat("?,", len(assignmentIDs)), ",")
	query := fmt.Sprintf(
		`UPDATE sprint_assignments SET removed_at = ?, sprint_order = NULL WHERE id IN (%s)`,
		placeholders,
	)

	args := make([]interface{}, 0, 1+len(assignmentIDs))
	args = append(args, time.Now().UTC())
	for _, id := range assignmentIDs {
		args = append(args, id)
	}

	if _, err := tx.ExecContext(ctx, query, args...); err != nil {
		return fmt.Errorf("failed to drop assignments: %w", err)
	}
	return nil
}
