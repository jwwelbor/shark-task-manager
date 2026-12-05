package feature

import (
	"context"
	"database/sql"
	"fmt"

	"github.com/jwwelbor/shark-task-manager/internal/models"
)

// ListTasksForCompletionTx obtains the child identities and stored statuses in
// the completion transaction, in the same order as task ListByFeature.
func (r *FeatureRepository) ListTasksForCompletionTx(ctx context.Context, tx *sql.Tx, featureID int64) ([]*models.Task, error) {
	rows, err := tx.QueryContext(ctx, `SELECT id, key, status FROM tasks WHERE feature_id = ?
		ORDER BY execution_order NULLS LAST, priority ASC, created_at ASC, key ASC`, featureID)
	if err != nil {
		return nil, fmt.Errorf("list feature completion tasks: %w", err)
	}
	defer rows.Close()
	var tasks []*models.Task
	for rows.Next() {
		task := &models.Task{FeatureID: featureID}
		if err := rows.Scan(&task.ID, &task.Key, &task.Status); err != nil {
			return nil, fmt.Errorf("scan feature completion task: %w", err)
		}
		tasks = append(tasks, task)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate feature completion tasks: %w", err)
	}
	return tasks, nil
}
