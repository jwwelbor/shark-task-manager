package sprint

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/jwwelbor/shark-task-manager/internal/repository/dbconn"
)

// SprintAnalyticsRepository provides read-only aggregate queries over
// sprint_assignments joined to entity tables (tasks, bugs, change_cards,
// tech_debts) and entity_history. It satisfies the SprintAnalyticsRepository
// interface defined in internal/services/sprint_analytics_dto.go.
//
// All queries use parameterized ? placeholders — no string interpolation.
// Errors are wrapped with fmt.Errorf("failed to ...: %w", err).
type SprintAnalyticsRepository struct {
	db *dbconn.DB
}

// NewSprintAnalyticsRepository creates a SprintAnalyticsRepository backed by db.
func NewSprintAnalyticsRepository(db *dbconn.DB) *SprintAnalyticsRepository {
	return &SprintAnalyticsRepository{db: db}
}

// ListVelocitySprints returns the last limit sprints whose persisted status is
// one of the workflow-derived successful done-phase statuses supplied by the
// service layer. The repository deliberately does not decide which statuses
// represent successful delivery.
func (r *SprintAnalyticsRepository) ListVelocitySprints(ctx context.Context, limit int, statuses []string) ([]VelocitySprint, error) {
	if limit <= 0 || len(statuses) == 0 {
		return []VelocitySprint{}, nil
	}

	placeholders := "?"
	args := make([]interface{}, 0, len(statuses)+1)
	for i, status := range statuses {
		if i > 0 {
			placeholders += ", ?"
		}
		args = append(args, strings.ToLower(status))
	}
	args = append(args, limit)

	query := `
		WITH recent_done AS (
			SELECT id, key, name, end_date
			FROM sprints
			WHERE LOWER(status) IN (` + placeholders + `)
			ORDER BY end_date DESC
			LIMIT ?
		)
		SELECT id, key, name
		FROM recent_done
		ORDER BY end_date ASC
	`

	rows, err := r.db.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, fmt.Errorf("failed to list velocity sprints: %w", err)
	}
	defer rows.Close()

	var result []VelocitySprint
	for rows.Next() {
		var row VelocitySprint
		if err := rows.Scan(&row.ID, &row.Key, &row.Name); err != nil {
			return nil, fmt.Errorf("failed to scan velocity sprint: %w", err)
		}
		result = append(result, row)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("failed to iterate velocity sprints: %w", err)
	}
	if result == nil {
		return []VelocitySprint{}, nil
	}
	return result, nil
}

// GetVelocityData returns the last `limit` completed sprints ordered oldest-first
// (ascending end_date). For each sprint it aggregates:
//   - CompletedSize: Σ COALESCE(entity.size, 0) across all assigned entities.
//   - UnsizedCompleted: count of assigned entities where size IS NULL.
//
// Only sprints with status = 'completed' are included.
//
// When limit <= 0 the function returns an empty slice without hitting the database.
//
// Query design (TC-NF-02): the UNION ALL CTE approach gives SQLite one
// sub-query per entity type, each joined to sprint_assignments on
// (sprint_id, entity_type, entity_id). The outer aggregate groups by sprint.
// The idx_sprint_assignments_sprint index on sprint_assignments(sprint_id) is
// used in the join; EXPLAIN QUERY PLAN shows SEARCH TABLE sprint_assignments
// USING INDEX idx_sprint_assignments_sprint.
// velocityDataQuery uses UNION ALL rather than a single LEFT JOIN with CASE
// so SQLite can use the entity-type index on each sub-query independently.
const velocityDataQuery = `
	WITH entity_sizes AS (
		SELECT sa.sprint_id,
		       COALESCE(t.size, 0)  AS sz,
		       CASE WHEN t.size IS NULL THEN 1 ELSE 0 END AS is_unsized
		FROM sprint_assignments sa
		JOIN tasks t ON t.id = sa.entity_id AND sa.entity_type = 'task'

		UNION ALL

		SELECT sa.sprint_id,
		       COALESCE(b.size, 0)  AS sz,
		       CASE WHEN b.size IS NULL THEN 1 ELSE 0 END AS is_unsized
		FROM sprint_assignments sa
		JOIN bugs b ON b.id = sa.entity_id AND sa.entity_type = 'bug'

		UNION ALL

		SELECT sa.sprint_id,
		       COALESCE(cc.size, 0) AS sz,
		       CASE WHEN cc.size IS NULL THEN 1 ELSE 0 END AS is_unsized
		FROM sprint_assignments sa
		JOIN change_cards cc ON cc.id = sa.entity_id AND sa.entity_type = 'change_card'

		UNION ALL

		SELECT sa.sprint_id,
		       COALESCE(td.size, 0) AS sz,
		       CASE WHEN td.size IS NULL THEN 1 ELSE 0 END AS is_unsized
		FROM sprint_assignments sa
		JOIN tech_debts td ON td.id = sa.entity_id AND sa.entity_type = 'tech_debt'
	),
	-- Identify the last N completed sprints (newest first), then sort oldest-first.
	recent_completed AS (
		SELECT id, key, name
		FROM sprints
		WHERE status = 'completed'
		ORDER BY end_date DESC
		LIMIT ?
	)
	SELECT rc.key, rc.name,
	       COALESCE(SUM(es.sz),          0) AS completed_size,
	       COALESCE(SUM(es.is_unsized),   0) AS unsized_completed
	FROM recent_completed rc
	LEFT JOIN entity_sizes es ON es.sprint_id = rc.id
	GROUP BY rc.id, rc.key, rc.name
	ORDER BY (
		SELECT end_date FROM sprints WHERE id = rc.id
	) ASC
`

// sprintAssignedEntitiesQuery uses UNION ALL per entity type so the query
// planner can use the (entity_type, entity_id) composite index on each branch.
const sprintAssignedEntitiesQuery = `
	SELECT t.key, sa.entity_type, sa.entity_id, t.status, sa.assigned_at, sa.removed_at, t.size
	FROM sprint_assignments sa
	JOIN tasks t ON t.id = sa.entity_id
	WHERE sa.sprint_id = ? AND sa.entity_type = 'task'

	UNION ALL

	SELECT b.key, sa.entity_type, sa.entity_id, b.status, sa.assigned_at, sa.removed_at, b.size
	FROM sprint_assignments sa
	JOIN bugs b ON b.id = sa.entity_id
	WHERE sa.sprint_id = ? AND sa.entity_type = 'bug'

	UNION ALL

	SELECT cc.key, sa.entity_type, sa.entity_id, cc.status, sa.assigned_at, sa.removed_at, cc.size
	FROM sprint_assignments sa
	JOIN change_cards cc ON cc.id = sa.entity_id
	WHERE sa.sprint_id = ? AND sa.entity_type = 'change_card'

	UNION ALL

	SELECT td.key, sa.entity_type, sa.entity_id, td.status, sa.assigned_at, sa.removed_at, td.size
	FROM sprint_assignments sa
	JOIN tech_debts td ON td.id = sa.entity_id
	WHERE sa.sprint_id = ? AND sa.entity_type = 'tech_debt'
`

func (r *SprintAnalyticsRepository) GetVelocityData(ctx context.Context, limit int) ([]VelocityRow, error) {
	if limit <= 0 {
		return []VelocityRow{}, nil
	}

	rows, err := r.db.QueryContext(ctx, velocityDataQuery, limit)
	if err != nil {
		return nil, fmt.Errorf("failed to get velocity data: %w", err)
	}
	defer rows.Close()

	var result []VelocityRow
	for rows.Next() {
		var row VelocityRow
		if err := rows.Scan(&row.SprintKey, &row.SprintName, &row.CompletedSize, &row.UnsizedCompleted); err != nil {
			return nil, fmt.Errorf("failed to scan velocity row: %w", err)
		}
		result = append(result, row)
	}

	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("failed to iterate velocity rows: %w", err)
	}

	if result == nil {
		return []VelocityRow{}, nil
	}
	return result, nil
}

// GetSprintAssignedEntities returns ALL assignment rows for the given sprint,
// including soft-deleted rows (removed_at IS NOT NULL). The Size field is
// populated from the corresponding entity table and is nil when the entity has
// no size set (size IS NULL in the entity table).
//
// Used by the service layer for burndown reconstruction and sprint summary
// calculations. The caller is responsible for filtering active vs. removed
// assignments using the RemovedAt field.
//
// Query design (TC-NF-02): filters on sprint_assignments.sprint_id which is
// covered by idx_sprint_assignments_sprint.
func (r *SprintAnalyticsRepository) GetSprintAssignedEntities(ctx context.Context, sprintID int64) ([]AssignedEntity, error) {
	rows, err := r.db.QueryContext(ctx, sprintAssignedEntitiesQuery, sprintID, sprintID, sprintID, sprintID)
	if err != nil {
		return nil, fmt.Errorf("failed to get sprint assigned entities: %w", err)
	}
	defer rows.Close()

	var result []AssignedEntity
	for rows.Next() {
		var e AssignedEntity
		if err := rows.Scan(
			&e.Key,
			&e.EntityType,
			&e.EntityID,
			&e.Status,
			flexTime{&e.AssignedAt},
			flexNullTime{&e.RemovedAt},
			&e.Size,
		); err != nil {
			return nil, fmt.Errorf("failed to scan assigned entity: %w", err)
		}
		result = append(result, e)
	}

	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("failed to iterate assigned entity rows: %w", err)
	}

	if result == nil {
		return []AssignedEntity{}, nil
	}
	return result, nil
}

// epochMillisExpr normalizes mixed SQLite/libSQL timestamp layouts
// (dbconn.FormatTime, CURRENT_TIMESTAMP, legacy "+0000 UTC") to integer UTC
// milliseconds, matching internal/db/history_reconcile.go without importing
// internal/db.
func epochMillisExpr(col string) string {
	return "CAST(round(unixepoch(replace(CAST(" + col + " AS TEXT), ' +0000 UTC', 'Z'), 'subsec') * 1000.0) AS INTEGER)"
}

// CompletionEventsSQL returns the production query used by GetCompletionEvents.
func CompletionEventsSQL() string { return completionEventsQuery() }

// CycleTimeByPhaseSQL returns the production query used by GetCycleTimeByPhase.
func CycleTimeByPhaseSQL() string { return cycleTimeByPhaseQuery() }

func completionEventsQuery() string {
	changedMS := epochMillisExpr("eh.changed_at")
	boundMS := epochMillisExpr("?")
	return `
		WITH sprint_items AS (
			SELECT DISTINCT
				sa.entity_type AS sa_type,
				CASE WHEN sa.entity_type = 'change_card' THEN 'change' ELSE sa.entity_type END AS eh_type,
				sa.entity_id
			FROM sprint_assignments sa
			WHERE sa.sprint_id = ?
			  AND sa.entity_type IN ('task', 'bug', 'change_card', 'tech_debt')
		)
		SELECT eh.entity_id, si.sa_type, eh.to_status, eh.changed_at
		FROM sprint_items si
		JOIN entity_history eh
		  ON eh.entity_type = si.eh_type
		 AND eh.entity_id = si.entity_id
		WHERE ` + changedMS + ` >= ` + boundMS + `
		  AND ` + changedMS + ` <= ` + boundMS + `
		ORDER BY ` + changedMS + ` ASC, eh.id ASC
	`
}

// GetCompletionEvents returns entity_history rows representing status
// transitions for all sprint-eligible entities assigned to the sprint
// (task, bug, change_card, tech_debt), filtered to events whose normalized UTC
// timestamp falls within [startDate, endDate] (inclusive).
//
// In entity_history, change_card rows are stored with entity_type = 'change';
// this query maps 'change_card' -> 'change' for the join predicate and emits
// sa.entity_type so callers always observe 'change_card'.
//
// The NewStatus field is returned so the service layer can apply its own
// workflow-config-driven definition of terminal statuses.
//
// Query design (NFR-001): idx_sprint_assignments_sprint covers sa.sprint_id,
// and idx_entity_history_lookup or idx_entity_history_entity_time covers the
// (entity_type, entity_id) seek on entity_history.
func (r *SprintAnalyticsRepository) GetCompletionEvents(
	ctx context.Context,
	sprintID int64,
	startDate, endDate time.Time,
) ([]TaskCompletionEvent, error) {
	rows, err := r.db.QueryContext(
		ctx,
		completionEventsQuery(),
		sprintID,
		dbconn.FormatTime(startDate),
		dbconn.FormatTime(endDate),
	)
	if err != nil {
		return nil, fmt.Errorf("failed to get completion events: %w", err)
	}
	defer rows.Close()

	var result []TaskCompletionEvent
	for rows.Next() {
		var ev TaskCompletionEvent
		if err := rows.Scan(
			&ev.EntityID,
			&ev.EntityType,
			&ev.NewStatus,
			flexTime{&ev.Timestamp},
		); err != nil {
			return nil, fmt.Errorf("failed to scan completion event: %w", err)
		}
		result = append(result, ev)
	}

	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("failed to iterate completion event rows: %w", err)
	}

	if result == nil {
		return []TaskCompletionEvent{}, nil
	}
	return result, nil
}

func cycleTimeByPhaseQuery() string {
	return `
		WITH sprint_items AS (
			SELECT DISTINCT
				CASE WHEN sa.entity_type = 'change_card' THEN 'change' ELSE sa.entity_type END AS eh_type,
				sa.entity_id
			FROM sprint_assignments sa
			WHERE sa.sprint_id = ?
			  AND sa.entity_type IN ('task', 'bug', 'change_card', 'tech_debt')
		),
		scoped_history AS MATERIALIZED (
			SELECT
				eh.entity_type,
				eh.entity_id,
				eh.from_status,
				` + epochMillisExpr("eh.changed_at") + ` AS changed_ms
			FROM sprint_items si
			JOIN entity_history eh
			  ON eh.entity_type = si.eh_type
			 AND eh.entity_id = si.entity_id
		),
		history_pairs AS (
			SELECT
				eh1.from_status AS phase,
				(eh2.changed_ms - eh1.changed_ms) / 86400000.0 AS days_elapsed
			FROM scoped_history eh1
			JOIN scoped_history eh2
			  ON eh2.entity_type = eh1.entity_type
			 AND eh2.entity_id = eh1.entity_id
			 AND eh2.changed_ms = (
			       SELECT MIN(eh3.changed_ms)
			       FROM scoped_history eh3
			       WHERE eh3.entity_type = eh1.entity_type
			         AND eh3.entity_id = eh1.entity_id
			         AND eh3.changed_ms > eh1.changed_ms
			     )
			WHERE NULLIF(eh1.from_status, '') IS NOT NULL
		)
		SELECT phase,
		       AVG(days_elapsed) AS average_days
		FROM history_pairs
		GROUP BY phase
		ORDER BY phase
	`
}

// GetCycleTimeByPhase returns the average time (in days) spent in each workflow
// phase across all sprint-eligible entities (task, bug, change_card mapped to
// 'change', tech_debt), computed from consecutive entity_history transitions
// paired strictly per (entity_type, entity_id).
//
// When no paired transitions exist, the function returns an empty slice — not
// an error. The service layer translates an empty slice into CycleTimeByPhase = nil.
func (r *SprintAnalyticsRepository) GetCycleTimeByPhase(ctx context.Context, sprintID int64) ([]PhaseTimeRow, error) {
	rows, err := r.db.QueryContext(ctx, cycleTimeByPhaseQuery(), sprintID)
	if err != nil {
		return nil, fmt.Errorf("failed to get cycle time by phase: %w", err)
	}
	defer rows.Close()

	var result []PhaseTimeRow
	for rows.Next() {
		var row PhaseTimeRow
		// average_days may be NULL when AVG produces no non-NULL rows (e.g.,
		// when history events exist but the self-join produces no pairs). Use
		// a *float64 to handle the NULL case gracefully and skip rows with
		// no meaningful average.
		var avgDays *float64
		if err := rows.Scan(&row.Phase, &avgDays); err != nil {
			return nil, fmt.Errorf("failed to scan cycle time row: %w", err)
		}
		if avgDays != nil {
			row.AverageDays = *avgDays
		}
		result = append(result, row)
	}

	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("failed to iterate cycle time rows: %w", err)
	}

	// Return empty slice (not nil) when no history exists — the service layer
	// distinguishes empty from nil to set CycleTimeByPhase correctly (TC-S-06).
	if result == nil {
		return []PhaseTimeRow{}, nil
	}
	return result, nil
}
