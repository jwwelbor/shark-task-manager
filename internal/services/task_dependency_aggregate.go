package services

import (
	"context"
	"database/sql"
	"fmt"
	"sort"

	"github.com/jwwelbor/shark-task-manager/internal/models"
	"github.com/jwwelbor/shark-task-manager/internal/workflow"
)

type taskAggregateIndexChange struct {
	entityType models.EntityType
	id         int64
}

// refreshTaskAffectedAggregates refreshes each touched feature before deriving
// the epic once. The root trigger wins for its own feature; other features use
// the lowest changed task key as deterministic provenance.
func (s *TaskService) refreshTaskAffectedAggregates(ctx context.Context, tx *sql.Tx, root *models.Task, result *TransitionResult, changes []models.TaskDependencyChange) ([]taskAggregateIndexChange, error) {
	kind := "transition"
	if result.Transitioned && s.taskTransitionRegresses(result) {
		kind = "regression"
	}
	rootTrigger := cascadeTrigger{triggerKey: root.Key, triggerKind: kind, triggerType: models.EntityTypeTask, startLeg: cascadeLegFeature, featureID: root.FeatureID}
	triggers := map[int64]cascadeTrigger{root.FeatureID: rootTrigger}
	for _, change := range changes {
		if change.FeatureID == root.FeatureID {
			continue
		}
		current, exists := triggers[change.FeatureID]
		if exists && current.triggerKey <= change.TaskKey {
			continue
		}
		changeKind := "transition"
		if change.Kind == models.TaskDependencyBlocked {
			changeKind = "regression"
		}
		triggers[change.FeatureID] = cascadeTrigger{triggerKey: change.TaskKey, triggerKind: changeKind, triggerType: models.EntityTypeTask, startLeg: cascadeLegFeature, featureID: change.FeatureID}
	}
	ids := make([]int64, 0, len(triggers))
	for id := range triggers {
		ids = append(ids, id)
	}
	sort.Slice(ids, func(i, j int) bool { return ids[i] < ids[j] })
	return s.aggregateCoordinator.refreshDependencyFeatureSet(ctx, tx, ids, triggers, rootTrigger)
}

func (c *AggregateMutationCoordinator) refreshDependencyFeatureSet(ctx context.Context, tx *sql.Tx, ids []int64, triggers map[int64]cascadeTrigger, epicTrigger cascadeTrigger) ([]taskAggregateIndexChange, error) {
	var epicID int64
	var changed []taskAggregateIndexChange
	reopened := false
	for _, id := range ids {
		feature, err := c.refreshOneDependencyFeature(ctx, tx, id, triggers[id])
		if err != nil {
			return nil, err
		}
		if epicID == 0 {
			epicID = feature.epicID
		} else if epicID != feature.epicID {
			return nil, fmt.Errorf("affected feature %s belongs to another epic", feature.key)
		}
		if feature.changed {
			changed = append(changed, taskAggregateIndexChange{models.EntityTypeFeature, id})
		}
		epicTrigger, reopened = selectTaskEpicTrigger(epicTrigger, reopened, feature)
	}
	if epicID == 0 {
		return changed, nil
	}
	epicChanged, err := c.refreshDependencyEpic(ctx, tx, epicID, epicTrigger)
	if err != nil {
		return nil, err
	}
	if epicChanged {
		changed = append(changed, taskAggregateIndexChange{models.EntityTypeEpic, epicID})
	}
	return changed, nil
}

func selectTaskEpicTrigger(current cascadeTrigger, selected bool, feature taskFeatureRefresh) (cascadeTrigger, bool) {
	if !feature.reopened || (selected && current.triggerKey <= feature.key) {
		return current, selected
	}
	return cascadeTrigger{triggerKey: feature.key, triggerKind: "regression", triggerType: models.EntityTypeFeature, startLeg: cascadeLegEpic, epicID: feature.epicID}, true
}

type taskFeatureRefresh struct {
	key      string
	epicID   int64
	changed  bool
	reopened bool
}

func (c *AggregateMutationCoordinator) refreshOneDependencyFeature(ctx context.Context, tx *sql.Tx, id int64, trigger cascadeTrigger) (taskFeatureRefresh, error) {
	var result taskFeatureRefresh
	coordinator := c
	before, err := coordinator.repo.GetFeatureForProgressTx(ctx, tx, id)
	if err != nil {
		return result, fmt.Errorf("load affected feature %d: %w", id, err)
	}
	result.key, result.epicID = before.Key, before.EpicID
	beforeStatus := before.Status
	if err := coordinator.RefreshFeature(ctx, tx, id, trigger); err != nil {
		return result, err
	}
	after, err := coordinator.repo.GetFeatureForProgressTx(ctx, tx, id)
	if err != nil {
		return result, fmt.Errorf("reload affected feature %d: %w", id, err)
	}
	result.changed = beforeStatus != after.Status
	wf := coordinator.workflowSvc.ForLevel(workflow.LevelFeature)
	result.reopened = result.changed && wf.IsTerminalStatus(string(beforeStatus)) && !wf.IsTerminalStatus(string(after.Status))
	return result, nil
}

func (c *AggregateMutationCoordinator) refreshDependencyEpic(ctx context.Context, tx *sql.Tx, epicID int64, trigger cascadeTrigger) (bool, error) {
	coordinator := c
	before, err := coordinator.repo.GetEpicForStatusTx(ctx, tx, epicID)
	if err != nil {
		return false, fmt.Errorf("load affected epic %d: %w", epicID, err)
	}
	beforeStatus := before.Status
	if err := coordinator.RefreshEpicStatus(ctx, tx, epicID, trigger); err != nil {
		return false, err
	}
	after, err := coordinator.repo.GetEpicForStatusTx(ctx, tx, epicID)
	if err != nil {
		return false, fmt.Errorf("reload affected epic %d: %w", epicID, err)
	}
	return beforeStatus != after.Status, nil
}

func (s *TaskService) refreshLegacyTaskDependents(ctx context.Context, root *models.Task, changes []models.TaskDependencyChange) {
	seen := map[int64]bool{}
	if root != nil {
		seen[root.FeatureID] = true
	}
	for _, change := range changes {
		if seen[change.FeatureID] {
			continue
		}
		seen[change.FeatureID] = true
		s.recalculateFeatureProgress(ctx, change.FeatureID)
		if change.Kind == models.TaskDependencyBlocked && s.cascadeEnabled() {
			cascadeParentReopens(ctx, s.cascadeDepsBundle(), cascadeTrigger{
				triggerKey: change.TaskKey, triggerKind: "regression", triggerType: models.EntityTypeTask,
				startLeg: cascadeLegFeature, featureID: change.FeatureID,
			})
		}
	}
}

func (s *TaskService) indexTaskDependencyChanges(ctx context.Context, rootID int64, changes []models.TaskDependencyChange, aggregates []taskAggregateIndexChange) {
	items := append([]taskAggregateIndexChange(nil), aggregates...)
	for _, change := range changes {
		if change.TaskID != rootID {
			items = append(items, taskAggregateIndexChange{models.EntityTypeTask, change.TaskID})
		}
	}
	sort.Slice(items, func(i, j int) bool {
		if items[i].entityType != items[j].entityType {
			return items[i].entityType < items[j].entityType
		}
		return items[i].id < items[j].id
	})
	var last taskAggregateIndexChange
	for i, item := range items {
		if i == 0 || item != last {
			_ = indexEntityIfConfigured(ctx, s.searchIndexer, item.entityType, item.id)
		}
		last = item
	}
}
