package task

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"

	"github.com/jwwelbor/shark-task-manager/internal/models"
)

// getTaskDependentsInTx returns all tasks that depend on the given task within a transaction.
// It checks both the legacy depends_on JSON field and the entity_relationships table.
func (r *TaskRepository) getTaskDependentsInTx(ctx context.Context, tx *sql.Tx, taskKey string) ([]*models.Task, error) {
	// Get the task's id and feature_id
	var taskID, featureID int64
	err := tx.QueryRowContext(ctx, "SELECT id, feature_id FROM tasks WHERE key = ?", taskKey).Scan(&taskID, &featureID)
	if err != nil {
		return nil, fmt.Errorf("failed to get task info: %w", err)
	}

	allTasks, err := tasksForDependentLookup(ctx, tx, featureID, taskKey)
	if err != nil {
		return nil, err
	}

	taskByID := make(map[int64]*models.Task)
	for _, t := range allTasks {
		taskByID[t.ID] = t
	}

	seen := make(map[string]bool)
	// Keep legacy matches first and use the same keys to deduplicate relationship matches.
	dependents := legacyDependentsOfTask(allTasks, taskKey, seen)
	return appendRelationshipDependents(ctx, tx, taskID, taskKey, taskByID, seen, dependents)
}

func tasksForDependentLookup(ctx context.Context, tx *sql.Tx, featureID int64, taskKey string) ([]*models.Task, error) {
	query := `
		SELECT id, feature_id, key, title, description, status, agent_type, priority,
		       depends_on, assigned_agent, file_path, blocked_reason, execution_order,
		       created_at, started_at, completed_at, blocked_at, updated_at,
		       completed_by, completion_notes, files_changed, tests_passed,
		       verification_status, time_spent_minutes, context_data
		FROM tasks
		WHERE feature_id IN (
			SELECT id FROM features WHERE epic_id = (SELECT epic_id FROM features WHERE id = ?)
		)
	`

	rows, err := tx.QueryContext(ctx, query, featureID)
	if err != nil {
		return nil, fmt.Errorf("failed to query tasks: %w", err)
	}
	defer rows.Close()

	var allTasks []*models.Task
	for rows.Next() {
		task := &models.Task{}
		err := rows.Scan(
			&task.ID, &task.FeatureID, &task.Key, &task.Title, &task.Description,
			&task.Status, &task.AgentType, &task.Priority, &task.DependsOn,
			&task.AssignedAgent, &task.FilePath, &task.BlockedReason, &task.ExecutionOrder,
			&task.CreatedAt, &task.StartedAt, &task.CompletedAt, &task.BlockedAt, &task.UpdatedAt,
			&task.CompletedBy, &task.CompletionNotes, &task.FilesChanged, &task.TestsPassed,
			&task.VerificationStatus, &task.TimeSpentMinutes, &task.ContextData,
		)
		if err != nil {
			return nil, fmt.Errorf("failed to scan task: %w", err)
		}
		allTasks = append(allTasks, task)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("error iterating tasks for dependents of %s: %w", taskKey, err)
	}
	return allTasks, nil
}

func legacyDependentsOfTask(allTasks []*models.Task, taskKey string, seen map[string]bool) []*models.Task {
	dependents := []*models.Task{}

	for _, t := range allTasks {
		if t.DependsOn == nil || *t.DependsOn == "" || *t.DependsOn == "[]" {
			continue
		}

		var deps []string
		if err := json.Unmarshal([]byte(*t.DependsOn), &deps); err != nil {
			continue
		}

		for _, dep := range deps {
			if dep == taskKey && !seen[t.Key] {
				dependents = append(dependents, t)
				seen[t.Key] = true
				break
			}
		}
	}
	return dependents
}

func appendRelationshipDependents(ctx context.Context, tx *sql.Tx, taskID int64, taskKey string, taskByID map[int64]*models.Task, seen map[string]bool, dependents []*models.Task) ([]*models.Task, error) {
	relQuery := `
		SELECT from_entity_id FROM entity_relationships
		WHERE to_entity_type = 'task' AND to_entity_id = ?
		  AND from_entity_type = 'task'
		  AND relationship_type = 'depends_on'
	`
	relRows, err := tx.QueryContext(ctx, relQuery, taskID)
	if err != nil {
		return nil, fmt.Errorf("failed to query entity_relationships for dependents: %w", err)
	}
	defer relRows.Close()

	for relRows.Next() {
		var fromTaskID int64
		if err := relRows.Scan(&fromTaskID); err != nil {
			return nil, fmt.Errorf("failed to scan relationship: %w", err)
		}

		if t, ok := taskByID[fromTaskID]; ok && !seen[t.Key] {
			dependents = append(dependents, t)
			seen[t.Key] = true
		}
	}
	if err := relRows.Err(); err != nil {
		return nil, fmt.Errorf("error iterating relationship dependents for %s: %w", taskKey, err)
	}

	return dependents, nil
}
