package sprint

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"

	"github.com/jwwelbor/shark-task-manager/internal/models"
	"github.com/jwwelbor/shark-task-manager/internal/repository/dbconn"
	repoerr "github.com/jwwelbor/shark-task-manager/internal/repository/repoerr"
)

// RenumberOp describes a single assignment → new-position mapping used by
// RenumberAssignmentsTx. A nil NewPosition sets sprint_order to NULL
// (used by the carryover-to-backlog path to clear ordering).
type RenumberOp struct {
	AssignmentID int64
	NewPosition  *int // nil → set sprint_order = NULL
}

// SetSprintOrderTx assigns sprint_order = newPosition for the given assignment
// ID within the caller-supplied transaction. Pass nil to clear (set NULL).
func (r *SprintRepository) SetSprintOrderTx(ctx context.Context, tx *sql.Tx, assignmentID int64, newPosition *int) error {
	var err error
	if tx != nil {
		_, err = tx.ExecContext(ctx,
			`UPDATE sprint_assignments SET sprint_order = ? WHERE id = ?`,
			newPosition, assignmentID,
		)
	} else {
		_, err = r.db.ExecContext(ctx,
			`UPDATE sprint_assignments SET sprint_order = ? WHERE id = ?`,
			newPosition, assignmentID,
		)
	}
	if err != nil {
		return fmt.Errorf("failed to set sprint_order for assignment %d: %w", assignmentID, err)
	}
	return nil
}

// RenumberAssignmentsTx applies a slice of (assignment_id, new_position) pairs
// in a single CASE WHEN UPDATE statement.
func (r *SprintRepository) RenumberAssignmentsTx(ctx context.Context, tx *sql.Tx, sprintID int64, ops []RenumberOp) error {
	if len(ops) == 0 {
		return nil
	}

	caseClause := strings.Builder{}
	caseClause.WriteString("CASE id")

	var args []interface{}
	ids := make([]string, 0, len(ops))
	for _, op := range ops {
		caseClause.WriteString(" WHEN ? THEN ?")
		args = append(args, op.AssignmentID, op.NewPosition)
		ids = append(ids, "?")
	}
	caseClause.WriteString(" END")

	inClause := strings.Join(ids, ",")
	query := fmt.Sprintf(
		`UPDATE sprint_assignments SET sprint_order = %s WHERE sprint_id = ? AND id IN (%s)`,
		caseClause.String(), inClause,
	)

	args = append(args, sprintID)
	for _, op := range ops {
		args = append(args, op.AssignmentID)
	}

	var err error
	if tx != nil {
		_, err = tx.ExecContext(ctx, query, args...)
	} else {
		_, err = r.db.ExecContext(ctx, query, args...)
	}
	if err != nil {
		return fmt.Errorf("failed to renumber sprint_assignments for sprint %d: %w", sprintID, err)
	}
	return nil
}

// MaxSprintOrder returns the current maximum sprint_order value for active
// (removed_at IS NULL) assignments in the sprint, or 0 if no ordered items exist.
func (r *SprintRepository) MaxSprintOrder(ctx context.Context, sprintID int64) (int, error) {
	return r.maxSprintOrderWithExec(ctx, r.db, sprintID)
}

// MaxSprintOrderTx returns the current maximum sprint_order value for active
// assignments in the sprint inside tx, or 0 if no ordered items exist.
func (r *SprintRepository) MaxSprintOrderTx(ctx context.Context, tx *sql.Tx, sprintID int64) (int, error) {
	if tx == nil {
		return 0, fmt.Errorf("get max sprint_order: transaction is required")
	}
	return r.maxSprintOrderWithExec(ctx, tx, sprintID)
}

func (r *SprintRepository) maxSprintOrderWithExec(ctx context.Context, exec dbconn.QueryExecutor, sprintID int64) (int, error) {
	var max sql.NullInt64
	err := exec.QueryRowContext(ctx,
		`SELECT MAX(sprint_order) FROM sprint_assignments
		 WHERE sprint_id = ? AND removed_at IS NULL AND sprint_order IS NOT NULL`,
		sprintID,
	).Scan(&max)
	if err != nil {
		return 0, fmt.Errorf("failed to get max sprint_order for sprint %d: %w", sprintID, err)
	}
	if !max.Valid {
		return 0, nil
	}
	return int(max.Int64), nil
}

// CountNullSprintOrder returns the count of active assignments where sprint_order IS NULL.
func (r *SprintRepository) CountNullSprintOrder(ctx context.Context, sprintID int64) (int, error) {
	var count int
	err := r.db.QueryRowContext(ctx,
		`SELECT COUNT(*) FROM sprint_assignments
		 WHERE sprint_id = ? AND removed_at IS NULL AND sprint_order IS NULL`,
		sprintID,
	).Scan(&count)
	if err != nil {
		return 0, fmt.Errorf("failed to count null sprint_order for sprint %d: %w", sprintID, err)
	}
	return count, nil
}

// ListOrderedAssignments returns all active assignments for a sprint sorted by
// sprint_order ASC NULLS LAST, then assigned_at ASC.
func (r *SprintRepository) ListOrderedAssignments(ctx context.Context, sprintID int64) ([]*models.SprintAssignment, error) {
	query := `
		SELECT id, sprint_id, entity_type, entity_id, assigned_at, removed_at, sprint_order
		FROM sprint_assignments
		WHERE sprint_id = ? AND removed_at IS NULL
		ORDER BY sprint_order ASC NULLS LAST, assigned_at ASC
	`
	rows, err := r.db.QueryContext(ctx, query, sprintID)
	if err != nil {
		return nil, fmt.Errorf("failed to list ordered assignments for sprint %d: %w", sprintID, err)
	}
	defer rows.Close()

	var assignments []*models.SprintAssignment
	for rows.Next() {
		a := &models.SprintAssignment{}
		var sprintOrder sql.NullInt64
		if err := rows.Scan(&a.ID, &a.SprintID, &a.EntityType, &a.EntityID,
			flexTime{&a.AssignedAt}, flexNullTime{&a.RemovedAt}, &sprintOrder); err != nil {
			return nil, fmt.Errorf("failed to scan ordered assignment: %w", err)
		}
		if sprintOrder.Valid {
			v := int(sprintOrder.Int64)
			a.SprintOrder = &v
		}
		assignments = append(assignments, a)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("error iterating ordered assignments: %w", err)
	}
	return assignments, nil
}

// CreateCompletionTx inserts a sprint_completions row within the provided transaction.
func (r *SprintRepository) CreateCompletionTx(ctx context.Context, tx *sql.Tx, completion *models.SprintCompletion) error {
	query := `
		INSERT INTO sprint_completions (
			sprint_id, completed_at, planned_entity_count, completed_entity_count,
			carried_over_count, dropped_count, planned_size_sum, completed_size_sum,
			carryover_mode, next_sprint_id
		) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
	`

	result, err := tx.ExecContext(ctx, query,
		completion.SprintID,
		completion.CompletedAt,
		completion.PlannedEntityCount,
		completion.CompletedEntityCount,
		completion.CarriedOverCount,
		completion.DroppedCount,
		completion.PlannedSizeSum,
		completion.CompletedSizeSum,
		completion.CarryoverMode,
		completion.NextSprintID,
	)
	if err != nil {
		return fmt.Errorf("failed to create sprint_completions record for sprint %d: %w", completion.SprintID, err)
	}

	id, err := result.LastInsertId()
	if err != nil {
		return fmt.Errorf("failed to get sprint_completions insert id: %w", err)
	}

	completion.ID = id
	return nil
}

func (r *SprintRepository) CreateAdmissionOverrideTx(ctx context.Context, tx *sql.Tx, override *models.SprintAdmissionOverride) error {
	err := tx.QueryRowContext(ctx, `
		INSERT INTO sprint_admission_overrides
			(sprint_id, entity_type, entity_id, reason, requested_by, reason_code)
		VALUES (?, ?, ?, ?, ?, ?)
		ON CONFLICT(sprint_id, entity_type, entity_id) DO UPDATE SET
			reason = excluded.reason,
			requested_by = excluded.requested_by,
			reason_code = excluded.reason_code,
			created_at = CURRENT_TIMESTAMP
		RETURNING id`,
		override.SprintID, override.EntityType, override.EntityID, override.Reason,
		override.RequestedBy, override.ReasonCode).Scan(&override.ID)
	if err != nil {
		return fmt.Errorf("failed to create sprint admission override: %w", err)
	}
	return nil
}

// ListActiveAdmissionOverrides returns every admission override recorded for a sprint.
func (r *SprintRepository) ListActiveAdmissionOverrides(ctx context.Context, sprintID int64) (map[string]*models.SprintAdmissionOverride, error) {
	rows, err := r.db.QueryContext(ctx, `
		SELECT id, sprint_id, entity_type, entity_id, reason, requested_by, reason_code, created_at
		FROM sprint_admission_overrides
		WHERE sprint_id = ?`, sprintID)
	if err != nil {
		return nil, fmt.Errorf("failed to list sprint admission overrides: %w", err)
	}
	defer rows.Close()

	overrides := make(map[string]*models.SprintAdmissionOverride)
	for rows.Next() {
		override := &models.SprintAdmissionOverride{}
		if err := rows.Scan(
			&override.ID, &override.SprintID, &override.EntityType, &override.EntityID,
			&override.Reason, &override.RequestedBy, &override.ReasonCode, &override.CreatedAt,
		); err != nil {
			return nil, fmt.Errorf("failed to scan sprint admission override: %w", err)
		}
		overrides[AdmissionOverrideKey(override.EntityType, override.EntityID)] = override
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("failed to iterate sprint admission overrides: %w", err)
	}
	return overrides, nil
}

// AdmissionOverrideKey builds the map key ListActiveAdmissionOverrides uses.
func AdmissionOverrideKey(entityType string, entityID int64) string {
	return entityType + ":" + fmt.Sprint(entityID)
}

func (r *SprintRepository) CreateGoalReviewTx(ctx context.Context, tx *sql.Tx, review *models.SprintGoalReview) error {
	result, err := tx.ExecContext(ctx, `
		INSERT INTO sprint_goal_reviews
			(sprint_id, goal, before_result, after_result, reviewer, outcome)
		VALUES (?, ?, ?, ?, ?, ?)`,
		review.SprintID, review.Goal, review.BeforeResult, review.AfterResult,
		review.Reviewer, review.Outcome)
	if err != nil {
		return fmt.Errorf("failed to create sprint goal review: %w", err)
	}
	id, err := result.LastInsertId()
	if err != nil {
		return fmt.Errorf("failed to get sprint goal review insert id: %w", err)
	}
	review.ID = id
	return nil
}

func (r *SprintRepository) GetLatestGoalReview(ctx context.Context, sprintID int64) (*models.SprintGoalReview, error) {
	return getLatestGoalReview(ctx, r.db, sprintID)
}

// GetLatestGoalReviewTx reads close-authorizing evidence through the caller's
// transaction so the review check and completion write share one boundary.
func (r *SprintRepository) GetLatestGoalReviewTx(ctx context.Context, tx *sql.Tx, sprintID int64) (*models.SprintGoalReview, error) {
	if tx == nil {
		return nil, fmt.Errorf("get latest sprint goal review: transaction is required")
	}
	return getLatestGoalReview(ctx, tx, sprintID)
}

func getLatestGoalReview(ctx context.Context, queryer interface {
	QueryRowContext(context.Context, string, ...interface{}) *sql.Row
}, sprintID int64) (*models.SprintGoalReview, error) {
	review := &models.SprintGoalReview{}
	err := queryer.QueryRowContext(ctx, `
		SELECT id, sprint_id, goal, before_result, after_result, reviewer, outcome, reviewed_at
		FROM sprint_goal_reviews
		WHERE sprint_id = ?
		ORDER BY reviewed_at DESC, id DESC
		LIMIT 1`, sprintID).Scan(
		&review.ID, &review.SprintID, &review.Goal, &review.BeforeResult,
		&review.AfterResult, &review.Reviewer, &review.Outcome, flexTime{&review.ReviewedAt})
	if errors.Is(err, sql.ErrNoRows) {
		return nil, repoerr.ErrNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("failed to get latest sprint goal review: %w", err)
	}
	return review, nil
}
