package sprint

import (
	"context"
	"database/sql"
	"fmt"
	"strings"

	"github.com/jwwelbor/shark-task-manager/internal/models"
)

type backlogSubSelect struct {
	typeLabel     string
	tableName     string
	alias         string
	agentTypeExpr string
	priorityExpr  string
	execOrderExpr string
}

var backlogSubSelects = []backlogSubSelect{
	{"bug", "bugs", "b", "NULL", "NULL", "NULL"},
	{"change_card", "change_cards", "cc", "NULL", "cc.priority", "NULL"},
	{"epic", "epics", "e", "NULL", "NULL", "NULL"},
	{"feature", "features", "f", "NULL", "NULL", "f.execution_order"},
	{"task", "tasks", "t", "t.agent_type", "t.priority", "t.execution_order"},
	{"tech_debt", "tech_debts", "td", "NULL", "NULL", "NULL"},
}

// ListBacklog returns BacklogItem rows for all active assignments in a sprint.
func (r *SprintRepository) ListBacklog(ctx context.Context, sprintID int64, entityType *string, blockedOnly bool, blockedStatuses ...string) ([]*BacklogItem, error) {
	query, args := buildBacklogQuery(sprintID, entityType, blockedOnly, blockedStatuses)
	if query == "" {
		return []*BacklogItem{}, nil
	}

	rows, err := r.db.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, fmt.Errorf("failed to query backlog: %w", err)
	}
	defer rows.Close()

	return scanBacklogItems(rows)
}

func buildBacklogQuery(sprintID int64, entityType *string, blockedOnly bool, blockedStatuses []string) (string, []interface{}) {
	var blockedClause string
	if blockedOnly && len(blockedStatuses) > 0 {
		placeholders := strings.TrimSuffix(strings.Repeat("?,", len(blockedStatuses)), ",")
		blockedClause = fmt.Sprintf("AND %%s.status IN (%s)", placeholders)
	}

	var parts []string
	var args []interface{}
	for _, ss := range backlogSubSelects {
		if entityType != nil && *entityType != ss.typeLabel {
			continue
		}
		var statusFilter string
		if blockedClause != "" {
			statusFilter = fmt.Sprintf(blockedClause, ss.alias)
		}
		//nolint:gosec // tableName and alias come from the hardcoded backlogSubSelects slice; no user input
		part := fmt.Sprintf(`
			SELECT sa.id, sa.sprint_id, '%s' AS entity_type, sa.entity_id,
			       %s.key, %s.title, %s.status,
			       %s AS agent_type, %s AS priority, %s AS execution_order, %s.size, sa.assigned_at,
			       sa.sprint_order
			FROM sprint_assignments sa
			JOIN %s %s ON %s.id = sa.entity_id
			WHERE sa.sprint_id = ? AND sa.removed_at IS NULL AND sa.entity_type = '%s'%s`,
			ss.typeLabel,
			ss.alias, ss.alias, ss.alias,
			ss.agentTypeExpr, ss.priorityExpr, ss.execOrderExpr, ss.alias,
			ss.tableName, ss.alias, ss.alias,
			ss.typeLabel, statusFilter,
		)
		parts = append(parts, part)
		args = append(args, sprintID)
		if blockedClause != "" {
			for _, s := range blockedStatuses {
				args = append(args, s)
			}
		}
	}
	if len(parts) == 0 {
		return "", nil
	}
	return strings.Join(parts, "\n\nUNION ALL\n\n") + "\n\nORDER BY entity_type, priority DESC", args
}

func scanBacklogItems(rows *sql.Rows) ([]*BacklogItem, error) {
	var items []*BacklogItem
	for rows.Next() {
		item, err := scanBacklogItemRow(rows)
		if err != nil {
			return nil, err
		}
		items = append(items, item)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("error iterating backlog items: %w", err)
	}
	return items, nil
}

func scanBacklogItemRow(rows *sql.Rows) (*BacklogItem, error) {
	item := &BacklogItem{}
	var agentType sql.NullString
	var priority, execOrder, size, sprintOrder sql.NullInt64
	if err := rows.Scan(
		&item.AssignmentID, &item.SprintID, &item.EntityType, &item.EntityID,
		&item.EntityKey, &item.Title, &item.Status,
		&agentType, &priority, &execOrder, &size, &item.AssignedAt, &sprintOrder,
	); err != nil {
		return nil, fmt.Errorf("failed to scan backlog item: %w", err)
	}
	item.Key = item.EntityKey
	if agentType.Valid {
		s := agentType.String
		item.AgentType = &s
	}
	if priority.Valid {
		item.Priority = int(priority.Int64)
	}
	if execOrder.Valid {
		v := int(execOrder.Int64)
		item.ExecutionOrder = &v
	}
	if size.Valid {
		s := int(size.Int64)
		item.Size = &s
	}
	if sprintOrder.Valid {
		v := int(sprintOrder.Int64)
		item.SprintOrder = &v
	}
	return item, nil
}

// ListAssignmentsForCarryover returns all active assignments for a sprint where
// the entity is NOT in completedStatuses.
func (r *SprintRepository) ListAssignmentsForCarryover(ctx context.Context, sprintID int64, completedStatuses ...string) ([]*models.SprintAssignment, error) {
	query, args := buildCarryoverQuery(sprintID, completedStatuses)
	rows, err := r.db.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, fmt.Errorf("failed to query assignments for carryover: %w", err)
	}
	defer rows.Close()

	return scanCarryoverAssignments(rows)
}

func buildCarryoverQuery(sprintID int64, completedStatuses []string) (string, []interface{}) {
	var completedFilter string
	var filterArgs []interface{}
	if len(completedStatuses) > 0 {
		placeholders := strings.TrimSuffix(strings.Repeat("?,", len(completedStatuses)), ",")
		for _, s := range completedStatuses {
			filterArgs = append(filterArgs, s)
		}
		completedFilter = fmt.Sprintf(" AND %%s.status NOT IN (%s)", placeholders)
	}
	tables := []struct{ typeLabel, tableName, alias string }{
		{"bug", "bugs", "b"},
		{"change_card", "change_cards", "cc"},
		{"task", "tasks", "t"},
		{"tech_debt", "tech_debts", "td"},
	}

	var parts []string
	var args []interface{}
	for _, tbl := range tables {
		var statusExclude string
		if completedFilter != "" {
			statusExclude = fmt.Sprintf(completedFilter, tbl.alias)
		}
		//nolint:gosec // tbl fields come from the hardcoded tables slice; no user input
		parts = append(parts, fmt.Sprintf(`
			SELECT sa.id, sa.sprint_id, '%s' AS entity_type, sa.entity_id, sa.assigned_at, sa.sprint_order
			FROM sprint_assignments sa
			JOIN %s %s ON %s.id = sa.entity_id
			WHERE sa.sprint_id = ? AND sa.removed_at IS NULL AND sa.entity_type = '%s'%s`,
			tbl.typeLabel, tbl.tableName, tbl.alias, tbl.alias, tbl.typeLabel, statusExclude,
		))
		args = append(args, sprintID)
		args = append(args, filterArgs...)
	}
	return strings.Join(parts, "\n\nUNION ALL\n\n"), args
}

func scanCarryoverAssignments(rows *sql.Rows) ([]*models.SprintAssignment, error) {
	var assignments []*models.SprintAssignment
	for rows.Next() {
		a := &models.SprintAssignment{}
		var sprintOrder sql.NullInt64
		if err := rows.Scan(&a.ID, &a.SprintID, &a.EntityType, &a.EntityID, flexTime{&a.AssignedAt}, &sprintOrder); err != nil {
			return nil, fmt.Errorf("failed to scan carryover assignment: %w", err)
		}
		if sprintOrder.Valid {
			v := int(sprintOrder.Int64)
			a.SprintOrder = &v
		}
		assignments = append(assignments, a)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("error iterating carryover assignments: %w", err)
	}
	return assignments, nil
}

// GetCapacity returns all sprint_capacity rows for a sprint, ordered by agent_type.
func (r *SprintRepository) GetCapacity(ctx context.Context, sprintID int64) ([]*models.SprintCapacity, error) {
	query := `
		SELECT id, sprint_id, agent_type, capacity_points, created_at, updated_at
		FROM sprint_capacity
		WHERE sprint_id = ?
		ORDER BY agent_type
	`
	rows, err := r.db.QueryContext(ctx, query, sprintID)
	if err != nil {
		return nil, fmt.Errorf("failed to get sprint capacity: %w", err)
	}
	defer rows.Close()

	result := make([]*models.SprintCapacity, 0)
	for rows.Next() {
		c := &models.SprintCapacity{}
		if err := rows.Scan(&c.ID, &c.SprintID, &c.AgentType, &c.CapacityPoints, flexTime{&c.CreatedAt}, flexTime{&c.UpdatedAt}); err != nil {
			return nil, fmt.Errorf("failed to scan sprint capacity: %w", err)
		}
		result = append(result, c)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("error iterating sprint capacity: %w", err)
	}
	return result, nil
}

// SetCapacity upserts a capacity row for (sprint_id, agent_type).
func (r *SprintRepository) SetCapacity(ctx context.Context, c *models.SprintCapacity) error {
	query := `
		INSERT INTO sprint_capacity (sprint_id, agent_type, capacity_points)
		VALUES (?, ?, ?)
		ON CONFLICT(sprint_id, agent_type)
		DO UPDATE SET capacity_points = excluded.capacity_points,
		              updated_at = CURRENT_TIMESTAMP
	`
	result, err := r.db.ExecContext(ctx, query, c.SprintID, c.AgentType, c.CapacityPoints)
	if err != nil {
		return fmt.Errorf("failed to set sprint capacity: %w", err)
	}

	id, err := result.LastInsertId()
	if err != nil {
		return fmt.Errorf("failed to get last insert id for sprint capacity: %w", err)
	}
	if id > 0 {
		c.ID = id
	}
	return nil
}

// BulkAssign inserts multiple sprint_assignments in a single transaction.
func (r *SprintRepository) BulkAssign(ctx context.Context, sprintID int64, assignments []models.SprintAssignment) (int, error) {
	if len(assignments) == 0 {
		return 0, nil
	}

	tx, err := r.db.BeginTxContext(ctx)
	if err != nil {
		return 0, fmt.Errorf("failed to begin transaction for bulk assign: %w", err)
	}
	defer tx.Rollback() //nolint:errcheck

	inserted := 0
	for _, a := range assignments {
		result, err := tx.ExecContext(ctx,
			`INSERT OR IGNORE INTO sprint_assignments (sprint_id, entity_type, entity_id, assigned_at, sprint_order)
			 VALUES (?, ?, ?, CURRENT_TIMESTAMP, ?)`,
			sprintID, a.EntityType, a.EntityID, a.SprintOrder,
		)
		if err != nil {
			return 0, fmt.Errorf("failed to insert sprint assignment for entity_type=%q entity_id=%d: %w",
				a.EntityType, a.EntityID, err)
		}
		n, err := result.RowsAffected()
		if err != nil {
			return 0, fmt.Errorf("failed to get rows affected for assignment: %w", err)
		}
		inserted += int(n)
	}

	if err := tx.Commit(); err != nil {
		return 0, fmt.Errorf("failed to commit bulk assign transaction: %w", err)
	}
	return inserted, nil
}

type unassignedSubSelectSpec struct {
	typeLabel     string
	tableName     string
	alias         string
	priorityExpr  string
	agentTypeExpr string
	execOrderExpr string
}

var unassignedSubSelectSpecs = []unassignedSubSelectSpec{
	{"task", "tasks", "t", "COALESCE(t.priority, 5)", "t.agent_type", "t.execution_order"},
	{"bug", "bugs", "b", "5", "NULL", "NULL"},
	{"change_card", "change_cards", "cc", "COALESCE(cc.priority, 5)", "NULL", "NULL"},
	{"tech_debt", "tech_debts", "td", "5", "NULL", "NULL"},
}

// ListUnassignedBacklog returns entities eligible for sprint assignment that are
// not already in any planning, research, or active sprint.
func (r *SprintRepository) ListUnassignedBacklog(ctx context.Context, entityTypes []string, assignedSprintStatuses ...string) ([]BacklogItem, error) {
	query, args := buildUnassignedBacklogQuery(entityTypes, assignedSprintStatuses)
	if query == "" {
		return []BacklogItem{}, nil
	}

	rows, err := r.db.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, fmt.Errorf("failed to query unassigned backlog: %w", err)
	}
	defer rows.Close()

	return scanUnassignedBacklogItems(rows)
}

func buildUnassignedBacklogQuery(entityTypes []string, assignedSprintStatuses []string) (string, []interface{}) {
	wantType := make(map[string]bool, len(entityTypes))
	for _, et := range entityTypes {
		wantType[et] = true
	}
	includeAll := len(entityTypes) == 0
	if len(assignedSprintStatuses) == 0 {
		assignedSprintStatuses = []string{"planning", "research", "active"}
	}
	placeholders := strings.TrimSuffix(strings.Repeat("?,", len(assignedSprintStatuses)), ",")

	var parts []string
	var args []interface{}
	for _, spec := range unassignedSubSelectSpecs {
		if !includeAll && !wantType[spec.typeLabel] {
			continue
		}
		//nolint:gosec // spec fields are static constants
		parts = append(parts, fmt.Sprintf(`
			SELECT '%s' AS entity_type, %s.id AS entity_id, %s.key, %s.title, %s.status,
			       %s AS priority, %s.size, %s AS agent_type, %s AS execution_order
			FROM %s %s
			WHERE NOT EXISTS (
			      SELECT 1 FROM sprint_assignments sa
			      JOIN sprints s ON s.id = sa.sprint_id
			      WHERE sa.entity_type = '%s' AND sa.entity_id = %s.id
			        AND sa.removed_at IS NULL AND s.status IN (%s)
			  )`,
			spec.typeLabel, spec.alias, spec.alias, spec.alias, spec.alias,
			spec.priorityExpr, spec.alias, spec.agentTypeExpr, spec.execOrderExpr,
			spec.tableName, spec.alias, spec.typeLabel, spec.alias, placeholders,
		))
		for _, status := range assignedSprintStatuses {
			args = append(args, status)
		}
	}
	if len(parts) == 0 {
		return "", nil
	}
	return strings.Join(parts, "\nUNION ALL\n") + "\nORDER BY priority DESC, execution_order ASC NULLS LAST", args
}

func scanUnassignedBacklogItems(rows *sql.Rows) ([]BacklogItem, error) {
	items := make([]BacklogItem, 0)
	for rows.Next() {
		var item BacklogItem
		var agentType sql.NullString
		var size, execOrder sql.NullInt64
		if err := rows.Scan(
			&item.EntityType, &item.EntityID, &item.EntityKey, &item.Title,
			&item.Status, &item.Priority, &size, &agentType, &execOrder,
		); err != nil {
			return nil, fmt.Errorf("failed to scan unassigned backlog item: %w", err)
		}
		item.Key = item.EntityKey
		if agentType.Valid {
			s := agentType.String
			item.AgentType = &s
		}
		if size.Valid {
			s := int(size.Int64)
			item.Size = &s
		}
		items = append(items, item)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("error iterating unassigned backlog: %w", err)
	}
	return items, nil
}

// GetAssignmentsWithSize returns all active assignments for a sprint with size,
// agent_type, title, and depends_on data joined from the appropriate entity table.
func (r *SprintRepository) GetAssignmentsWithSize(ctx context.Context, sprintID int64) ([]AssignmentWithSize, error) {
	query := `
		SELECT sa.entity_type, sa.entity_id, t.key, COALESCE(t.title,''), t.size, t.agent_type, COALESCE(t.depends_on, '[]')
		FROM sprint_assignments sa JOIN tasks t ON sa.entity_id = t.id
		WHERE sa.sprint_id = ? AND sa.removed_at IS NULL AND sa.entity_type = 'task'
		UNION ALL
		SELECT sa.entity_type, sa.entity_id, b.key, COALESCE(b.title,''), b.size, NULL AS agent_type, '[]' AS depends_on
		FROM sprint_assignments sa JOIN bugs b ON sa.entity_id = b.id
		WHERE sa.sprint_id = ? AND sa.removed_at IS NULL AND sa.entity_type = 'bug'
		UNION ALL
		SELECT sa.entity_type, sa.entity_id, cc.key, COALESCE(cc.title,''), cc.size, NULL AS agent_type, '[]' AS depends_on
		FROM sprint_assignments sa JOIN change_cards cc ON sa.entity_id = cc.id
		WHERE sa.sprint_id = ? AND sa.removed_at IS NULL AND sa.entity_type = 'change_card'
		UNION ALL
		SELECT sa.entity_type, sa.entity_id, td.key, COALESCE(td.title,''), td.size, NULL AS agent_type, '[]' AS depends_on
		FROM sprint_assignments sa JOIN tech_debts td ON sa.entity_id = td.id
		WHERE sa.sprint_id = ? AND sa.removed_at IS NULL AND sa.entity_type = 'tech_debt'
	`
	rows, err := r.db.QueryContext(ctx, query, sprintID, sprintID, sprintID, sprintID)
	if err != nil {
		return nil, fmt.Errorf("failed to get assignments with size: %w", err)
	}
	defer rows.Close()

	return scanAssignmentsWithSize(rows)
}

func scanAssignmentsWithSize(rows *sql.Rows) ([]AssignmentWithSize, error) {
	result := make([]AssignmentWithSize, 0)
	for rows.Next() {
		var a AssignmentWithSize
		var agentType sql.NullString
		var size sql.NullInt64
		if err := rows.Scan(&a.EntityType, &a.EntityID, &a.Key, &a.Title, &size, &agentType, &a.DependsOn); err != nil {
			return nil, fmt.Errorf("failed to scan assignment with size: %w", err)
		}
		if agentType.Valid {
			s := agentType.String
			a.AgentType = &s
		}
		if size.Valid {
			s := int(size.Int64)
			a.Size = &s
		}
		result = append(result, a)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("error iterating assignments with size: %w", err)
	}
	return result, nil
}
