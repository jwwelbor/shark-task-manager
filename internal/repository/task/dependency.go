package task

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"

	"github.com/jwwelbor/shark-task-manager/internal/dependency"
	"github.com/jwwelbor/shark-task-manager/internal/models"
)

// ValidateTaskDependencies validates that adding a task with given dependencies
// would not create circular dependencies. This should be called before creating
// or updating a task with dependencies.
//
// Scope contract: dependency existence and cycle detection are both scoped to
// task.FeatureID — the depends_on JSON field only supports same-feature
// dependencies. This is intentional: cross-feature dependencies are supported
// via the entity_relationships table instead (see EntityRelationshipService,
// `shark task link --depends-on`), which is unaffected by this method.
func (r *TaskRepository) ValidateTaskDependencies(ctx context.Context, task *models.Task) error {
	if task.DependsOn == nil || *task.DependsOn == "" || *task.DependsOn == "[]" {
		return nil
	}

	// Parse dependencies JSON
	var dependencies []string
	if err := json.Unmarshal([]byte(*task.DependsOn), &dependencies); err != nil {
		return fmt.Errorf("invalid dependencies JSON: %w", err)
	}

	detector := dependency.NewDetector()
	// Get all tasks in the feature
	allTasks, err := r.ListByFeature(ctx, task.FeatureID)
	if err != nil {
		return fmt.Errorf("failed to list tasks for validation: %w", err)
	}

	addExistingDependencyEdges(detector, allTasks, task.Key)
	if err := r.validateDependencyKeys(ctx, allTasks, task.Key, dependencies); err != nil {
		return err
	}

	// Validate each new dependency for circular references
	for _, dep := range dependencies {
		if err := detector.ValidateDependency(ctx, task.Key, dep); err != nil {
			return err
		}
	}

	return nil
}

func addExistingDependencyEdges(detector *dependency.Detector, allTasks []*models.Task, taskKey string) {
	for _, t := range allTasks {
		// Skip the task we're validating if it already exists
		if t.Key == taskKey {
			continue
		}

		if t.DependsOn != nil && *t.DependsOn != "" && *t.DependsOn != "[]" {
			var deps []string
			if err := json.Unmarshal([]byte(*t.DependsOn), &deps); err != nil {
				continue
			}
			for _, dep := range deps {
				detector.AddDependency(t.Key, dep)
			}
		}
	}
}

func (r *TaskRepository) validateDependencyKeys(ctx context.Context, allTasks []*models.Task, taskKey string, dependencies []string) error {
	existingKeys := make(map[string]bool)
	for _, t := range allTasks {
		existingKeys[t.Key] = true
	}

	for _, dep := range dependencies {
		if dep == taskKey {
			return fmt.Errorf("task cannot depend on itself: %s", taskKey)
		}
		if !existingKeys[dep] {
			return r.dependencyNotFoundError(ctx, dep)
		}
	}

	return nil
}

// dependencyNotFoundError builds the error returned when a dependency key is
// absent from the task's own feature. A key that exists in another feature
// gets a distinct, accurate message instead of the misleading "does not
// exist" — the depends_on JSON field simply doesn't support cross-feature
// dependencies (see ValidateTaskDependencies doc comment), so the message
// points the caller at the supported alternative.
func (r *TaskRepository) dependencyNotFoundError(ctx context.Context, dep string) error {
	_, err := r.GetByKey(ctx, dep)
	return classifyDependencyLookupError(dep, err)
}

func classifyDependencyLookupError(dep string, err error) error {
	if err == nil {
		return fmt.Errorf("dependency %s exists in a different feature: depends_on only supports same-feature dependencies; use 'shark task link --depends-on' to create a cross-feature dependency", dep)
	}
	if errors.Is(err, sql.ErrNoRows) {
		return fmt.Errorf("dependency does not exist: %s", dep)
	}
	// GetByKey failed for a reason other than not-found (e.g. a transient DB
	// error) — propagate it instead of claiming the dependency doesn't exist.
	return fmt.Errorf("dependency does not exist: %s (existence check failed: %w)", dep, err)
}

// BuildDependencyGraphForFeature builds a dependency graph for all tasks in a feature.
// This can be used to analyze dependencies, detect cycles, or find dependency chains.
func (r *TaskRepository) BuildDependencyGraphForFeature(ctx context.Context, featureID int64) (*dependency.Detector, error) {
	detector := dependency.NewDetector()

	tasks, err := r.ListByFeature(ctx, featureID)
	if err != nil {
		return nil, fmt.Errorf("failed to list tasks: %w", err)
	}

	for _, task := range tasks {
		if task.DependsOn != nil && *task.DependsOn != "" && *task.DependsOn != "[]" {
			var deps []string
			if err := json.Unmarshal([]byte(*task.DependsOn), &deps); err != nil {
				continue
			}
			for _, dep := range deps {
				detector.AddDependency(task.Key, dep)
			}
		}
	}

	return detector, nil
}

// GetTaskDependents returns all tasks that depend on the given task.
// This is useful for cascading operations like auto-blocking.
func (r *TaskRepository) GetTaskDependents(ctx context.Context, taskKey string) ([]*models.Task, error) {
	// First get the task to find its feature
	task, err := r.GetByKey(ctx, taskKey)
	if err != nil {
		return nil, err
	}

	// Get all tasks in the feature
	allTasks, err := r.ListByFeature(ctx, task.FeatureID)
	if err != nil {
		return nil, fmt.Errorf("failed to list tasks: %w", err)
	}

	// Find tasks that depend on this task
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
			if dep == taskKey {
				dependents = append(dependents, t)
				break
			}
		}
	}

	return dependents, nil
}

// GetTaskDependencies returns all tasks that the given task depends on.
// This is the prerequisite-facing companion to GetTaskDependents and is used
// for dispatch validation before work starts.
func (r *TaskRepository) GetTaskDependencies(ctx context.Context, taskKey string) ([]*models.Task, error) {
	task, err := r.GetByKey(ctx, taskKey)
	if err != nil {
		return nil, err
	}

	seen := make(map[string]bool)
	dependencies, err := r.getLegacyTaskDependencies(ctx, task, seen)
	if err != nil {
		return nil, err
	}

	relQuery := `
		SELECT er.to_entity_id, t.id, t.feature_id, t.key, t.title, t.description, t.status
		FROM entity_relationships er
		LEFT JOIN tasks t ON t.id = er.to_entity_id
		WHERE er.from_entity_type = 'task' AND er.from_entity_id = ?
		  AND er.to_entity_type = 'task'
		  AND er.relationship_type = 'depends_on'
	`
	rows, err := r.db.QueryContext(ctx, relQuery, task.ID)
	if err != nil {
		return nil, fmt.Errorf("failed to query entity_relationships for dependencies: %w", err)
	}
	defer rows.Close()

	if err := appendRelationshipDependencies(rows, task.Key, seen, &dependencies); err != nil {
		return nil, err
	}

	return dependencies, nil
}

func (r *TaskRepository) getLegacyTaskDependencies(ctx context.Context, task *models.Task, seen map[string]bool) ([]*models.Task, error) {
	dependencies := []*models.Task{}
	if task.DependsOn == nil || *task.DependsOn == "" || *task.DependsOn == "[]" {
		return dependencies, nil
	}

	var deps []string
	if err := json.Unmarshal([]byte(*task.DependsOn), &deps); err != nil {
		return nil, fmt.Errorf("invalid depends_on JSON for %s: %w", task.Key, err)
	}
	if deps == nil {
		return nil, fmt.Errorf("invalid depends_on JSON for %s: expected array", task.Key)
	}

	for _, depKey := range deps {
		if seen[depKey] {
			continue
		}
		dep, err := r.GetByKey(ctx, depKey)
		if err != nil {
			return nil, fmt.Errorf("failed to get dependency %s for %s: %w", depKey, task.Key, err)
		}
		dependencies = append(dependencies, dep)
		seen[dep.Key] = true
	}
	return dependencies, nil
}

func appendRelationshipDependencies(rows *sql.Rows, taskKey string, seen map[string]bool, dependencies *[]*models.Task) error {
	for rows.Next() {
		dep := &models.Task{}
		var targetID int64
		var id, featureID sql.NullInt64
		var key, title, description, status sql.NullString
		if err := rows.Scan(&targetID, &id, &featureID, &key, &title, &description, &status); err != nil {
			return fmt.Errorf("failed to scan relationship dependency: %w", err)
		}
		if !id.Valid {
			return fmt.Errorf("missing task dependency id %d for %s", targetID, taskKey)
		}
		dep.ID, dep.FeatureID, dep.Key, dep.Title, dep.Status = id.Int64, featureID.Int64, key.String, title.String, models.TaskStatus(status.String)
		if description.Valid {
			dep.Description = &description.String
		}
		if seen[dep.Key] {
			continue
		}
		*dependencies = append(*dependencies, dep)
		seen[dep.Key] = true
	}
	if err := rows.Err(); err != nil {
		return fmt.Errorf("error iterating relationship dependencies for %s: %w", taskKey, err)
	}

	return nil
}
