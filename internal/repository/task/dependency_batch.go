package task

import (
	"context"
	"database/sql"
	"fmt"
	"sort"

	"github.com/jwwelbor/shark-task-manager/internal/models"
)

// ApplyTaskDependencyTransitionsWithTx applies dependency effects for an
// already-written feature batch. The epic graph is read once and reused, while
// every explicit batch child is protected from a second status mutation.
func (r *TaskRepository) ApplyTaskDependencyTransitionsWithTx(ctx context.Context, tx *sql.Tx, transitions []models.TaskStatusTransition, protectedKeys []string, policy models.TaskDependencyStatusPolicy) (models.TaskDependencyMutation, error) {
	var result models.TaskDependencyMutation
	if len(transitions) == 0 {
		return result, nil
	}
	for _, transition := range transitions[1:] {
		if transition.To != transitions[0].To {
			return result, fmt.Errorf("feature dependency batch has mixed destination statuses")
		}
	}
	ordered := append([]models.TaskStatusTransition(nil), transitions...)
	sort.Slice(ordered, func(i, j int) bool { return ordered[i].TaskKey < ordered[j].TaskKey })
	graph, err := loadDependencyGraph(ctx, tx, ordered[0].TaskKey)
	if err != nil {
		return result, fmt.Errorf("load dependency graph for feature batch: %w", err)
	}
	return r.applyBatchDependencyGraph(ctx, tx, graph, ordered, protectedKeys, policy)
}

func (r *TaskRepository) applyOneBatchDependencyTransition(ctx context.Context, tx *sql.Tx, graph *dependencyGraph, transition models.TaskStatusTransition, policy models.TaskDependencyStatusPolicy, excluded, visited, checked map[string]bool) (models.TaskDependencyMutation, error) {
	var result models.TaskDependencyMutation
	oldTerminal := isTerminalTaskStatus(policy.TerminalStatuses, transition.From)
	newTerminal := isTerminalTaskStatus(policy.TerminalStatuses, transition.To)
	if oldTerminal && !newTerminal {
		changes, err := r.blockDependentsFromGraph(ctx, tx, graph, transition.TaskKey, policy, excluded, visited)
		if err != nil {
			return result, fmt.Errorf("block dependents of %s: %w", transition.TaskKey, err)
		}
		result.Changes = changes
	} else if newTerminal {
		var err error
		result, err = r.autoUnblockFromGraph(ctx, tx, graph, transition.TaskKey, policy, excluded, checked)
		if err != nil {
			return models.TaskDependencyMutation{}, fmt.Errorf("release dependents of %s: %w", transition.TaskKey, err)
		}
	}
	return result, nil
}

func (r *TaskRepository) applyBatchDependencyGraph(ctx context.Context, tx *sql.Tx, graph *dependencyGraph, ordered []models.TaskStatusTransition, protectedKeys []string, policy models.TaskDependencyStatusPolicy) (models.TaskDependencyMutation, error) {
	var result models.TaskDependencyMutation
	excluded := make(map[string]bool, len(protectedKeys))
	for _, key := range protectedKeys {
		excluded[key] = true
	}
	// A feature batch has one destination, so it cannot mix releases with
	// regressions; shared visited state preserves the first regressed root.
	visited := make(map[string]bool)
	checked := make(map[string]bool)
	for _, transition := range ordered {
		task := graph.byKey[transition.TaskKey]
		if task == nil || task.ID != transition.TaskID || task.FeatureID != transition.FeatureID || task.Status != transition.To {
			return models.TaskDependencyMutation{}, fmt.Errorf("batch task %s does not match the transaction snapshot", transition.TaskKey)
		}
		mutation, err := r.applyOneBatchDependencyTransition(ctx, tx, graph, transition, policy, excluded, visited, checked)
		if err != nil {
			return models.TaskDependencyMutation{}, err
		}
		result.UnblockedKeys = append(result.UnblockedKeys, mutation.UnblockedKeys...)
		result.Changes = append(result.Changes, mutation.Changes...)
	}
	return result, nil
}
