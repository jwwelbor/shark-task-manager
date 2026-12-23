package services

import (
	"context"
	"database/sql"
	"fmt"
	"sort"

	"github.com/jwwelbor/shark-task-manager/internal/models"
)

type featureCompletionSnapshotRepository interface {
	featureAggregateTxRepository
	ListTasksForCompletionTx(context.Context, *sql.Tx, int64) ([]*models.Task, error)
	CascadeStatusToTasksObservedWithTx(context.Context, *sql.Tx, int64, models.TaskStatus, []models.TaskStatus, int) error
}

type featureBatchDependencies interface {
	ApplyTaskDependencyTransitionsWithTx(context.Context, *sql.Tx, []models.TaskStatusTransition, []string, models.TaskDependencyStatusPolicy) (models.TaskDependencyMutation, error)
}

func (s *FeatureService) completeFeatureAtomically(ctx context.Context, feature *models.Feature, force bool, repo featureCompletionSnapshotRepository) (*FeatureCompleteResult, error) {
	deps, ok := s.taskRepo.(featureBatchDependencies)
	if !ok {
		return nil, fmt.Errorf("task repository does not support feature completion dependency transactions")
	}
	tx, err := repo.BeginTx(ctx)
	if err != nil {
		return nil, fmt.Errorf("begin feature completion: %w", err)
	}
	defer rollbackAfterAggregateMutation(tx)
	tasks, err := repo.ListTasksForCompletionTx(ctx, tx, feature.ID)
	if err != nil {
		return nil, err
	}
	if len(tasks) == 0 {
		return s.completeEmptyFeatureInTx(ctx, tx, repo, feature, force)
	}
	breakdown := make(map[models.TaskStatus]int)
	for _, task := range tasks {
		breakdown[task.Status]++
	}
	targets, err := resolveTaskCompletionTargets(s.entitySvc.GetWorkflowService())
	if err != nil {
		return nil, err
	}
	result := featureCompletionResult(feature.Key, tasks, breakdown, force, targets)
	if result.RequiresForce {
		return result, nil
	}
	if err := s.applyFeatureCompletion(ctx, tx, repo, deps, feature, tasks, targets); err != nil {
		return nil, err
	}
	return result, nil
}

func (s *FeatureService) completeEmptyFeatureInTx(ctx context.Context, tx *sql.Tx, repo featureCompletionSnapshotRepository, feature *models.Feature, force bool) (*FeatureCompleteResult, error) {
	if err := s.requireFeatureCompletionRoute(feature, force); err != nil {
		return nil, err
	}
	featureStatus, err := resolveFeatureCompletionTarget(s.entitySvc.GetWorkflowService())
	if err != nil {
		return nil, err
	}
	if err := repo.UpdateStatusTx(ctx, tx, feature.ID, string(featureStatus), nil, nil); err != nil {
		return nil, err
	}
	trigger := cascadeTrigger{triggerKey: feature.Key, triggerKind: "completion", triggerType: models.EntityTypeFeature, startLeg: cascadeLegEpic, epicID: feature.EpicID}
	if err := s.aggregateCoordinator.RefreshEpicStatus(ctx, tx, feature.EpicID, trigger); err != nil {
		return nil, err
	}
	if err := tx.Commit(); err != nil {
		return nil, err
	}
	return &FeatureCompleteResult{FeatureKey: feature.Key, AffectedTasks: []string{}, StatusBreakdown: map[string]int{}}, nil
}

func completionTransitions(tasks []*models.Task, targets completionTargets) ([]models.TaskStatusTransition, []string) {
	transitions := make([]models.TaskStatusTransition, 0, len(tasks))
	protected := make([]string, 0, len(tasks))
	for _, task := range tasks {
		protected = append(protected, task.Key)
		if !targets.isTaskCompleted(task.Status) {
			transitions = append(transitions, models.TaskStatusTransition{TaskID: task.ID, TaskKey: task.Key, FeatureID: task.FeatureID, From: task.Status, To: targets.taskStatus})
		}
	}
	return transitions, protected
}

func (s *FeatureService) refreshCompletionAggregates(ctx context.Context, tx *sql.Tx, feature *models.Feature, transitions []models.TaskStatusTransition, changes []models.TaskDependencyChange, policy models.TaskDependencyStatusPolicy) ([]taskAggregateIndexChange, error) {
	root := cascadeTrigger{triggerKey: feature.Key, triggerKind: "completion", triggerType: models.EntityTypeFeature, startLeg: cascadeLegFeature, featureID: feature.ID}
	epic := completionEpicTrigger(root, feature, transitions, policy)
	triggers := map[int64]cascadeTrigger{feature.ID: root}
	for _, change := range changes {
		if change.FeatureID == feature.ID {
			continue
		}
		current, exists := triggers[change.FeatureID]
		if exists && current.triggerKey <= change.TaskKey {
			continue
		}
		kind := "transition"
		if change.Kind == models.TaskDependencyBlocked {
			kind = "regression"
		}
		triggers[change.FeatureID] = cascadeTrigger{triggerKey: change.TaskKey, triggerKind: kind, triggerType: models.EntityTypeTask, startLeg: cascadeLegFeature, featureID: change.FeatureID}
	}
	ids := make([]int64, 0, len(triggers))
	for id := range triggers {
		ids = append(ids, id)
	}
	sort.Slice(ids, func(i, j int) bool { return ids[i] < ids[j] })
	return s.aggregateCoordinator.refreshDependencyFeatureSet(ctx, tx, ids, triggers, epic)
}

func (s *FeatureService) indexCompletionChanges(ctx context.Context, transitions []models.TaskStatusTransition, changes []models.TaskDependencyChange, aggregates []taskAggregateIndexChange) {
	items := append([]taskAggregateIndexChange(nil), aggregates...)
	for _, t := range transitions {
		items = append(items, taskAggregateIndexChange{models.EntityTypeTask, t.TaskID})
	}
	for _, c := range changes {
		items = append(items, taskAggregateIndexChange{models.EntityTypeTask, c.TaskID})
	}
	sort.Slice(items, func(i, j int) bool {
		if items[i].entityType != items[j].entityType {
			return items[i].entityType < items[j].entityType
		}
		return items[i].id < items[j].id
	})
	seen := map[taskAggregateIndexChange]bool{}
	for _, item := range items {
		if !seen[item] {
			_ = indexEntityIfConfigured(ctx, s.searchIndexer, item.entityType, item.id)
			seen[item] = true
		}
	}
}

func (s *FeatureService) applyFeatureCompletion(ctx context.Context, tx *sql.Tx, repo featureCompletionSnapshotRepository, deps featureBatchDependencies, feature *models.Feature, tasks []*models.Task, targets completionTargets) error {
	transitions, protected := completionTransitions(tasks, targets)
	if len(transitions) > 0 {
		if err := repo.CascadeStatusToTasksObservedWithTx(ctx, tx, feature.ID, targets.taskStatus, targets.completedTaskStatuses, len(transitions)); err != nil {
			return fmt.Errorf("complete feature tasks: %w", err)
		}
	}
	policy := resolveTaskDependencyPolicy(s.entitySvc.GetWorkflowService())
	mutation, err := deps.ApplyTaskDependencyTransitionsWithTx(ctx, tx, transitions, protected, policy)
	if err != nil {
		return fmt.Errorf("maintain feature completion dependencies: %w", err)
	}
	aggregates, err := s.refreshCompletionAggregates(ctx, tx, feature, transitions, mutation.Changes, policy)
	if err != nil {
		return fmt.Errorf("maintain feature aggregates: %w", err)
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("commit feature completion: %w", err)
	}
	s.indexCompletionChanges(ctx, transitions, mutation.Changes, aggregates)
	return nil
}

func completionEpicTrigger(root cascadeTrigger, feature *models.Feature, transitions []models.TaskStatusTransition, policy models.TaskDependencyStatusPolicy) cascadeTrigger {
	epic := root
	for _, t := range transitions {
		if taskTerminalStatusMatches(policy.TerminalStatuses, string(t.From)) && !taskTerminalStatusMatches(policy.TerminalStatuses, string(t.To)) && (epic.triggerType != models.EntityTypeTask || t.TaskKey < epic.triggerKey) {
			epic = cascadeTrigger{triggerKey: t.TaskKey, triggerKind: "regression", triggerType: models.EntityTypeTask, startLeg: cascadeLegEpic, epicID: feature.EpicID}
		}
	}
	return epic
}
