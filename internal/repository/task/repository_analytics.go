package task

import (
	"context"
	"database/sql"
	"fmt"
	"strings"
	"time"

	"github.com/jwwelbor/shark-task-manager/internal/models"
)

// GetStatusBreakdownMapBatch returns status counts as maps for multiple features in a single query.
// This method avoids N+1 query problems when fetching breakdowns for many features.
func (r *TaskRepository) GetStatusBreakdownMapBatch(ctx context.Context, featureIDs []int64) (map[int64]map[models.TaskStatus]int, error) {
	if len(featureIDs) == 0 {
		return make(map[int64]map[models.TaskStatus]int), nil
	}

	// Build the query with IN clause
	placeholders := make([]string, len(featureIDs))
	args := make([]interface{}, len(featureIDs))
	for i, id := range featureIDs {
		placeholders[i] = "?"
		args[i] = id
	}

	query := fmt.Sprintf(`
		SELECT feature_id, status, COUNT(*) as count
		FROM tasks
		WHERE feature_id IN (%s)
		GROUP BY feature_id, status
	`, strings.Join(placeholders, ","))

	rows, err := r.db.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, fmt.Errorf("failed to get batch status breakdown: %w", err)
	}
	defer rows.Close()

	// Initialize result map with empty maps for each feature
	result := make(map[int64]map[models.TaskStatus]int)
	for _, featureID := range featureIDs {
		result[featureID] = make(map[models.TaskStatus]int)
	}

	// Fill in actual counts from query
	for rows.Next() {
		var featureID int64
		var status models.TaskStatus
		var count int

		if err := rows.Scan(&featureID, &status, &count); err != nil {
			return nil, fmt.Errorf("failed to scan batch status breakdown: %w", err)
		}

		result[featureID][status] = count
	}

	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("error iterating batch status breakdown: %w", err)
	}

	return result, nil
}

// GetTaskCountForFeature returns the total number of tasks for a given feature
func (r *TaskRepository) GetTaskCountForFeature(ctx context.Context, featureID int64) (int, error) {
	query := `SELECT COUNT(*) FROM tasks WHERE feature_id = ?`

	var count int
	err := r.db.QueryRowContext(ctx, query, featureID).Scan(&count)
	if err != nil {
		return 0, fmt.Errorf("failed to get task count for feature: %w", err)
	}

	return count, nil
}

// GetRejectionCounts returns rejection counts and last rejection timestamps for given tasks
// Uses efficient LEFT JOIN with COUNT aggregation to avoid N+1 queries
// Returns two maps: taskID -> rejection count and taskID -> last rejection time
func (r *TaskRepository) GetRejectionCounts(ctx context.Context, taskIDs []int64) (map[int64]int, map[int64]*time.Time, error) {
	if len(taskIDs) == 0 {
		return make(map[int64]int), make(map[int64]*time.Time), nil
	}

	// Build placeholders for IN clause
	placeholders := make([]string, len(taskIDs))
	args := make([]interface{}, len(taskIDs))
	for i, id := range taskIDs {
		placeholders[i] = "?"
		args[i] = id
	}

	query := `
		SELECT
			t.id,
			COALESCE(COUNT(tn.id), 0) as rejection_count,
			datetime(MAX(tn.created_at)) as last_rejection_at
		FROM tasks t
		LEFT JOIN entity_notes tn ON t.id = tn.entity_id AND tn.entity_type = 'task' AND tn.note_type = 'rejection'
		WHERE t.id IN (` + strings.Join(placeholders, ",") + `)
		GROUP BY t.id
	`

	rows, err := r.db.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, nil, fmt.Errorf("failed to query rejection counts: %w", err)
	}
	defer rows.Close()

	counts := make(map[int64]int)
	lastTimes := make(map[int64]*time.Time)

	for rows.Next() {
		if err := scanRejectionCountRow(rows, counts, lastTimes); err != nil {
			return nil, nil, err
		}
	}

	if err := rows.Err(); err != nil {
		return nil, nil, fmt.Errorf("error iterating rejection counts: %w", err)
	}

	// Ensure all requested task IDs are in the result maps (even if 0 rejections)
	for _, taskID := range taskIDs {
		if _, ok := counts[taskID]; !ok {
			counts[taskID] = 0
		}
	}

	return counts, lastTimes, nil
}

// scanRejectionCountRow scans one rejection-count row into counts and lastTimes.
func scanRejectionCountRow(rows *sql.Rows, counts map[int64]int, lastTimes map[int64]*time.Time) error {
	var taskID int64
	var rejectionCount int
	var lastRejectionAtStr sql.NullString

	if err := rows.Scan(&taskID, &rejectionCount, &lastRejectionAtStr); err != nil {
		return fmt.Errorf("failed to scan rejection counts: %w", err)
	}

	counts[taskID] = rejectionCount
	if lastRejectionAtStr.Valid {
		// Parse the timestamp string
		parsedTime, err := time.Parse("2006-01-02 15:04:05", lastRejectionAtStr.String)
		if err != nil {
			return fmt.Errorf("failed to parse last_rejection_at: %w", err)
		}
		lastTimes[taskID] = &parsedTime
	}
	return nil
}

// GetTaskCountsForFeatures returns the total task count for each of the given feature IDs
// in a single batch query. This replaces N individual GetTaskCount calls with one query.
//
// Returns a map from featureID to count. Feature IDs with no tasks are not included in
// the map; callers should treat a missing key as a count of zero.
func (r *TaskRepository) GetTaskCountsForFeatures(ctx context.Context, featureIDs []int64) (map[int64]int, error) {
	if len(featureIDs) == 0 {
		return map[int64]int{}, nil
	}

	// Build parameterised IN clause
	placeholders := make([]string, len(featureIDs))
	args := make([]interface{}, len(featureIDs))
	for i, id := range featureIDs {
		placeholders[i] = "?"
		args[i] = id
	}

	query := fmt.Sprintf(
		`SELECT feature_id, COUNT(*) FROM tasks WHERE feature_id IN (%s) GROUP BY feature_id`,
		strings.Join(placeholders, ", "),
	)

	rows, err := r.db.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, fmt.Errorf("failed to get task counts for features: %w", err)
	}
	defer rows.Close()

	counts := make(map[int64]int, len(featureIDs))
	for rows.Next() {
		var featureID int64
		var count int
		if err := rows.Scan(&featureID, &count); err != nil {
			return nil, fmt.Errorf("failed to scan task count row: %w", err)
		}
		counts[featureID] = count
	}

	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("error iterating task counts: %w", err)
	}

	return counts, nil
}

// FeatureIDsForTaskIDs returns the distinct feature IDs that contain any of the
// given task IDs. Used by the viewer hierarchy endpoint (B017) to support
// tag-based filtering: when the hierarchy no longer carries task data, we still
// need to know which features have matching tagged tasks so we can keep those
// features in the pruned tree.
//
// Returns an empty map when taskIDs is empty.
func (r *TaskRepository) FeatureIDsForTaskIDs(ctx context.Context, taskIDs []int64) (map[int64]struct{}, error) {
	if len(taskIDs) == 0 {
		return map[int64]struct{}{}, nil
	}

	placeholders := make([]string, len(taskIDs))
	args := make([]interface{}, len(taskIDs))
	for i, id := range taskIDs {
		placeholders[i] = "?"
		args[i] = id
	}

	query := fmt.Sprintf(
		`SELECT DISTINCT feature_id FROM tasks WHERE id IN (%s)`,
		strings.Join(placeholders, ", "),
	)

	rows, err := r.db.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, fmt.Errorf("failed to query feature IDs for task IDs: %w", err)
	}
	defer rows.Close()

	result := make(map[int64]struct{}, len(taskIDs))
	for rows.Next() {
		var featureID int64
		if err := rows.Scan(&featureID); err != nil {
			return nil, fmt.Errorf("failed to scan feature ID: %w", err)
		}
		result[featureID] = struct{}{}
	}

	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("error iterating feature IDs for task IDs: %w", err)
	}

	return result, nil
}

// FeatureTaskCounts holds the aggregate counts of tasks for a single feature.
// Used by viewer hierarchy endpoint to satisfy lazy-load contract (B017,
// E27-F02 REQ-F-002) — full task rows are never loaded.
type FeatureTaskCounts struct {
	Total   int
	Blocked int
}

// CountsByFeature returns total task count and blocked task count per feature
// in a single aggregate query — no full task rows are loaded. Used by the
// viewer hierarchy endpoint (B017) to avoid embedding task data in the payload.
//
// A task is considered "blocked" when its blocked_reason column is non-NULL.
// Features with zero tasks are omitted from the map; callers should treat a
// missing key as {Total: 0, Blocked: 0}.
func (r *TaskRepository) CountsByFeature(ctx context.Context) (map[int64]FeatureTaskCounts, error) {
	query := `
		SELECT feature_id,
		       COUNT(*) AS total,
		       SUM(CASE WHEN blocked_reason IS NOT NULL THEN 1 ELSE 0 END) AS blocked
		FROM tasks
		GROUP BY feature_id
	`

	rows, err := r.db.QueryContext(ctx, query)
	if err != nil {
		return nil, fmt.Errorf("failed to query task counts by feature: %w", err)
	}
	defer rows.Close()

	result := make(map[int64]FeatureTaskCounts)
	for rows.Next() {
		var featureID int64
		var total int
		var blocked int
		if err := rows.Scan(&featureID, &total, &blocked); err != nil {
			return nil, fmt.Errorf("failed to scan task counts by feature row: %w", err)
		}
		result[featureID] = FeatureTaskCounts{Total: total, Blocked: blocked}
	}

	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("error iterating task counts by feature: %w", err)
	}

	return result, nil
}

// CountByStatus returns task counts grouped by status.
func (r *TaskRepository) CountByStatus(ctx context.Context) (map[string]int, error) {
	rows, err := r.db.QueryContext(ctx, `SELECT status, COUNT(*) FROM tasks GROUP BY status`)
	if err != nil {
		return nil, fmt.Errorf("failed to count tasks by status: %w", err)
	}
	defer rows.Close()

	counts := make(map[string]int)
	for rows.Next() {
		var status string
		var count int
		if err := rows.Scan(&status, &count); err != nil {
			return nil, fmt.Errorf("failed to scan task status count: %w", err)
		}
		counts[status] = count
	}
	return counts, rows.Err()
}

// CountBlocked returns the number of tasks that have a non-null blocked_reason.
func (r *TaskRepository) CountBlocked(ctx context.Context) (int, error) {
	var count int
	err := r.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM tasks WHERE blocked_reason IS NOT NULL`).Scan(&count)
	if err != nil {
		return 0, fmt.Errorf("failed to count blocked tasks: %w", err)
	}
	return count, nil
}
