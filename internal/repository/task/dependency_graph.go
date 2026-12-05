package task

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"

	"github.com/jwwelbor/shark-task-manager/internal/models"
)

// dependencyGraph is scoped to one epic and one transaction. It indexes both
// edge stores once so traversing a chain or diamond does not rescan every task.
type dependencyGraph struct {
	byKey                map[string]*models.Task
	byID                 map[int64]*models.Task
	legacyChildren       map[string][]*models.Task
	relationshipChildren map[int64][]*models.Task
	ineligible           map[int64]bool
	// examinedEdges tracks traversal work for bounded-discovery verification.
	examinedEdges int
}

func loadDependencyGraph(ctx context.Context, tx *sql.Tx, rootKey string) (*dependencyGraph, error) {
	var featureID int64
	if err := tx.QueryRowContext(ctx, "SELECT feature_id FROM tasks WHERE key = ?", rootKey).Scan(&featureID); err != nil {
		return nil, fmt.Errorf("failed to get task info: %w", err)
	}
	tasks, err := tasksForDependentLookup(ctx, tx, featureID, rootKey)
	if err != nil {
		return nil, err
	}
	g := &dependencyGraph{byKey: map[string]*models.Task{}, byID: map[int64]*models.Task{}, legacyChildren: map[string][]*models.Task{}, relationshipChildren: map[int64][]*models.Task{}, ineligible: map[int64]bool{}}
	for _, task := range tasks {
		g.byKey[task.Key] = task
		g.byID[task.ID] = task
	}
	for _, task := range tasks {
		g.indexLegacy(task)
	}
	if err := g.indexRelationships(ctx, tx, featureID); err != nil {
		return nil, err
	}
	return g, nil
}

func (g *dependencyGraph) indexLegacy(task *models.Task) {
	if task.DependsOn == nil || *task.DependsOn == "" {
		return
	}
	var keys []string
	if err := json.Unmarshal([]byte(*task.DependsOn), &keys); err != nil || keys == nil {
		g.ineligible[task.ID] = true
		return
	}
	for _, key := range keys {
		if g.byKey[key] == nil {
			g.ineligible[task.ID] = true
			continue
		}
		g.legacyChildren[key] = append(g.legacyChildren[key], task)
	}
}

func (g *dependencyGraph) indexRelationships(ctx context.Context, tx *sql.Tx, featureID int64) error {
	rows, err := tx.QueryContext(ctx, `
		SELECT er.from_entity_id, er.to_entity_id FROM entity_relationships er
		JOIN tasks dependent ON dependent.id = er.from_entity_id
		JOIN features f ON f.id = dependent.feature_id
		WHERE f.epic_id = (SELECT epic_id FROM features WHERE id = ?)
		  AND er.from_entity_type = 'task' AND er.to_entity_type = 'task'
		  AND er.relationship_type = 'depends_on'`, featureID)
	if err != nil {
		return fmt.Errorf("failed to query dependency graph relationships: %w", err)
	}
	defer rows.Close()
	for rows.Next() {
		var dependentID, prerequisiteID int64
		if err := rows.Scan(&dependentID, &prerequisiteID); err != nil {
			return fmt.Errorf("failed to scan dependency graph relationship: %w", err)
		}
		if g.byID[prerequisiteID] == nil {
			g.ineligible[dependentID] = true
			continue
		}
		g.relationshipChildren[prerequisiteID] = append(g.relationshipChildren[prerequisiteID], g.byID[dependentID])
	}
	if err := rows.Err(); err != nil {
		return fmt.Errorf("error iterating dependency graph relationships: %w", err)
	}
	return nil
}

func (g *dependencyGraph) dependents(task *models.Task) []*models.Task {
	seen := map[int64]bool{}
	var result []*models.Task
	for _, group := range [][]*models.Task{g.legacyChildren[task.Key], g.relationshipChildren[task.ID]} {
		g.examinedEdges += len(group)
		for _, dependent := range group {
			if !seen[dependent.ID] {
				seen[dependent.ID] = true
				result = append(result, dependent)
			}
		}
	}
	return result
}
