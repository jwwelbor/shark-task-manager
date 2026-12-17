package services

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"log/slog"
	"strings"

	"github.com/jwwelbor/shark-task-manager/internal/config"
	"github.com/jwwelbor/shark-task-manager/internal/models"
	"github.com/jwwelbor/shark-task-manager/internal/workflow"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/trace"
)

// TransitionStatus validates and performs a status transition on a task.
//
// Parameters:
//   - ctx: context for cancellation and timeout
//   - key: task key to transition
//   - targetStatus: desired new status
//   - opts: transition options (force, reason, agent, etc.)
//
// Returns:
//   - *TransitionResult: details of the transition including orchestrator actions
//   - error: validation errors, workflow errors, or repository errors
//
// Errors:
//   - NotFoundError: task not found
//   - WorkflowError: invalid transition (unless forced)
//   - ValidationError: missing required reason for backward transitions
//   - RepositoryError: database update failed
func (s *TaskService) TransitionStatus(ctx context.Context, key string, targetStatus string, opts TransitionOptions) (*TransitionResult, error) {
	return s.transitionStatus(ctx, key, targetStatus, opts, nil)
}

// TransitionStatusWithTx validates and performs a task status transition
// inside caller-owned tx without touching *sql.DB directly, returning post-commit
// FTS5 indexing callbacks to execute after tx.Commit().
func (s *TaskService) TransitionStatusWithTx(ctx context.Context, tx *sql.Tx, key string, targetStatus string, opts TransitionOptions) (*TransitionResult, []func(), error) {
	if tx == nil {
		return nil, nil, fmt.Errorf("transition task %s: transaction is required", key)
	}
	return s.transitionStatusWithTx(ctx, tx, key, targetStatus, opts, nil)
}

// TransitionReviewReworkWithTx applies one configured task rework route inside
// caller-owned tx, returning post-commit FTS5 indexing callbacks.
func (s *TaskService) TransitionReviewReworkWithTx(ctx context.Context, tx *sql.Tx, key, outcomeKey, targetAssertion, reason, agent string, parent ParentLeaseAuthority, verifier ParentLeaseTxVerifier) (*TransitionResult, []func(), error) {
	if tx == nil {
		return nil, nil, fmt.Errorf("review rework transition task %s: transaction is required", key)
	}
	return s.transitionStatusWithTx(ctx, tx, key, targetAssertion, TransitionOptions{
		Reason:  reason,
		Agent:   agent,
		Outcome: outcomeKey,
	}, &reviewReworkTransitionRequest{outcomeKey: outcomeKey, parent: parent, leaseVerifier: verifier})
}

func (s *TaskService) transitionStatusWithTx(ctx context.Context, tx *sql.Tx, key string, targetStatus string, opts TransitionOptions, rework *reviewReworkTransitionRequest) (*TransitionResult, []func(), error) {
	adapter := s.makeTaskEntityAdapter(opts)
	adapter.tx = tx
	adapter.readInTx = true

	features := DefaultTransitionFeatures()
	features.CreateRejectionNotes = false
	features.ResolveOrchestratorAction = false

	var result *TransitionResult
	var err error
	if rework != nil {
		result, err = s.entitySvc.TransitionReviewReworkWithTx(ctx, tx, adapter,
			models.EntityTypeTask, key, rework.outcomeKey, targetStatus, opts,
			features, nil, rework.parent, rework.leaseVerifier)
	} else {
		result, err = s.entitySvc.TransitionStatusWithTx(ctx, tx, adapter,
			models.EntityTypeTask, key, targetStatus, opts, features, nil)
	}
	if err != nil {
		return nil, nil, err
	}
	setTaskUnblockedMessage(result, adapter.unblockedKeys)

	var aggregateChanges []taskAggregateIndexChange
	if s.aggregateCoordinator != nil && result.Transitioned {
		if adapter.lastTask == nil {
			return nil, nil, fmt.Errorf("task %s was not loaded for aggregate maintenance", key)
		}
		aggregateChanges, err = s.refreshTaskAffectedAggregates(ctx, tx, adapter.lastTask, result, adapter.dependencyChanges)
		if err != nil {
			return nil, nil, fmt.Errorf("failed to maintain task aggregates: %w", err)
		}
	}

	depChanges := adapter.dependencyChanges
	entityID := result.EntityID
	postCommit := []func(){
		func() {
			_ = indexEntityIfConfigured(ctx, s.searchIndexer, models.EntityTypeTask, entityID)
			s.indexTaskDependencyChanges(ctx, entityID, depChanges, aggregateChanges)
		},
	}
	return result, postCommit, nil
}

// TransitionReviewRework applies one configured child rework route while the
// parent lease and all task status/history/aggregate writes share a DB
// transaction. targetAssertion is GateResult v1's required target_status.
func (s *TaskService) TransitionReviewRework(ctx context.Context, key, outcomeKey, targetAssertion, reason, agent string, parent ParentLeaseAuthority, verifier ParentLeaseTxVerifier) (*TransitionResult, error) {
	return s.transitionStatus(ctx, key, targetAssertion, TransitionOptions{
		Reason:  reason,
		Agent:   agent,
		Outcome: outcomeKey,
	}, &reviewReworkTransitionRequest{outcomeKey: outcomeKey, parent: parent, leaseVerifier: verifier})
}

func (s *TaskService) transitionStatus(ctx context.Context, key string, targetStatus string, opts TransitionOptions, rework *reviewReworkTransitionRequest) (*TransitionResult, error) {
	ctx, span := s.getTracer().Start(ctx, "TaskService.TransitionStatus",
		trace.WithAttributes(
			attribute.String("task.key", key),
			attribute.String("task.target_status", targetStatus),
		),
	)
	defer span.End()

	adapter := s.makeTaskEntityAdapter(opts)
	if s.aggregateCoordinator != nil {
		tx, err := s.repo.BeginTx(ctx)
		if err != nil {
			return nil, recordSpanError(span, fmt.Errorf("failed to begin task aggregate transaction: %w", err))
		}
		defer rollbackAfterAggregateMutation(tx)
		adapter.tx = tx
		adapter.readInTx = true
	} else if rework != nil {
		return nil, fmt.Errorf("review rework transition for task %s requires aggregate transaction support", key)
	}

	result, err := s.applyTaskTransition(ctx, adapter, key, targetStatus, opts, rework)
	if err != nil {
		return nil, recordSpanError(span, s.classifyTaskTransitionError(ctx, adapter, key, err))
	}
	setTaskUnblockedMessage(result, adapter.unblockedKeys)
	var aggregateChanges []taskAggregateIndexChange
	if s.aggregateCoordinator != nil {
		aggregateChanges, err = s.commitTaskTransition(ctx, adapter, key, result)
		if err != nil {
			return nil, recordSpanError(span, err)
		}
		if result.Transitioned && adapter.lastTask != nil {
			result.OrchestratorAction = s.makeResolveActionFn(ctx)(adapter.lastTask, result.ToStatus)
		}
	} else {
		s.refreshLegacyTaskTransition(ctx, adapter.lastTask, key, result)
		s.refreshLegacyTaskDependents(ctx, adapter.lastTask, adapter.dependencyChanges)
	}
	if err := indexEntityIfConfigured(ctx, s.searchIndexer, models.EntityTypeTask, result.EntityID); err != nil {
		return nil, recordSpanError(span, err)
	}
	s.indexTaskDependencyChanges(ctx, result.EntityID, adapter.dependencyChanges, aggregateChanges)
	return result, nil
}

func setTaskUnblockedMessage(result *TransitionResult, unblockedKeys []string) {
	if result != nil && len(unblockedKeys) > 0 {
		result.Message = fmt.Sprintf("Transitioned: %s -> %s (auto-unblocked: %s)",
			result.FromStatus, result.ToStatus, strings.Join(unblockedKeys, ", "))
	}
}

func (s *TaskService) applyTaskTransition(ctx context.Context, adapter *taskEntityRepoAdapter, key, targetStatus string, opts TransitionOptions, rework *reviewReworkTransitionRequest) (*TransitionResult, error) {
	features := DefaultTransitionFeatures()
	if adapter.tx == nil {
		return s.entitySvc.TransitionStatus(ctx, adapter, models.EntityTypeTask, key, targetStatus, opts, features, s.makeResolveActionFn(ctx))
	}

	// StatusUpdateRawWithTx writes the rejection note in the same transaction.
	features.CreateRejectionNotes = false
	features.ResolveOrchestratorAction = false
	if rework != nil {
		return s.entitySvc.TransitionReviewReworkWithTx(ctx, adapter.tx, adapter,
			models.EntityTypeTask, key, rework.outcomeKey, targetStatus, opts,
			features, nil, rework.parent, rework.leaseVerifier)
	}
	return s.entitySvc.TransitionStatusWithTx(ctx, adapter.tx, adapter,
		models.EntityTypeTask, key, targetStatus, opts, features, nil)
}

func (s *TaskService) commitTaskTransition(ctx context.Context, adapter *taskEntityRepoAdapter, key string, result *TransitionResult) ([]taskAggregateIndexChange, error) {
	task := adapter.lastTask
	if task == nil {
		return nil, fmt.Errorf("task %s was not loaded for aggregate maintenance", key)
	}
	changes, err := s.refreshTaskAffectedAggregates(ctx, adapter.tx, task, result, adapter.dependencyChanges)
	if err != nil {
		return nil, fmt.Errorf("failed to maintain task aggregates: %w", err)
	}
	if err := adapter.tx.Commit(); err != nil {
		return nil, fmt.Errorf("failed to commit task aggregate transaction: %w", err)
	}
	return changes, nil
}

func (s *TaskService) refreshLegacyTaskTransition(ctx context.Context, task *models.Task, key string, result *TransitionResult) {
	if task == nil {
		var err error
		task, err = s.repo.GetByKey(ctx, key)
		if err != nil || task == nil {
			return
		}
	}
	s.recalculateFeatureProgress(ctx, task.FeatureID)
	if s.cascadeEnabled() && s.taskTransitionRegresses(result) {
		cascadeParentReopens(ctx, s.cascadeDepsBundle(), cascadeTrigger{
			triggerKey: key, triggerKind: "regression", triggerType: models.EntityTypeTask,
			startLeg: cascadeLegFeature, featureID: task.FeatureID,
		})
	}
}

func (s *TaskService) taskTransitionRegresses(result *TransitionResult) bool {
	taskWf := s.entitySvc.GetWorkflowService().ForLevel(workflow.LevelTask)
	terminal := taskTerminalStatuses(taskWf)
	return taskTerminalStatusMatches(terminal, result.FromStatus) && !taskTerminalStatusMatches(terminal, result.ToStatus)
}

// SetCascadeDeps wires the optional cascade reopen dependencies.
// All five parameters must be non-nil for the cascade to fire; any nil value
// disables the cascade silently (graceful degradation per AC-T5).
func (s *TaskService) SetCascadeDeps(db txBeginner, fr CascadeFeatureRepo, er CascadeEpicRepo, hq ParentReopenHistoryQuerier, ht EntityHistoryTxRecorder) {
	s.cascadeDB = db
	s.cascadeFeatureRepo = fr
	s.cascadeEpicRepo = er
	s.cascadeHistQuerier = hq
	s.cascadeHistTx = ht
}

// cascadeEnabled returns true iff all five cascade dependencies are non-nil.
func (s *TaskService) cascadeEnabled() bool {
	return s.cascadeDB != nil && s.cascadeFeatureRepo != nil && s.cascadeEpicRepo != nil && s.cascadeHistQuerier != nil && s.cascadeHistTx != nil
}

// cascadeDepsBundle packages the cascade dependencies into the cascadeDeps struct.
func (s *TaskService) cascadeDepsBundle() cascadeDeps {
	return cascadeDeps{
		db:             s.cascadeDB,
		featureRepo:    s.cascadeFeatureRepo,
		epicRepo:       s.cascadeEpicRepo,
		historyQuerier: s.cascadeHistQuerier,
		historyTx:      s.cascadeHistTx,
		workflowSvc:    &workflowProviderAdapter{svc: s.entitySvc.GetWorkflowService()},
	}
}

// recalculateFeatureProgress triggers a feature progress recalculation after a task
// status change. Non-fatal: logs a warning on error and ignores nil featureService.
// Only recalculates when featureID is non-zero (i.e., task is associated with a feature).
func (s *TaskService) recalculateFeatureProgress(ctx context.Context, featureID int64) {
	if s.featureService == nil || featureID == 0 {
		return
	}
	if err := s.featureService.RecalculateAndSetProgress(ctx, featureID); err != nil {
		slog.Warn("feature progress recalculation failed after task status change",
			"feature_id", featureID, "error", err)
	}
}

// maybeReopenParentFeature checks if the parent feature is in a terminal status
// and reopens it. When cascade deps are wired, it uses cascadeParentReopens for
// the full two-level walk (feature + epic) with history lookup. When cascade deps
// are not wired, it falls back to the legacy single-level aggregation-status jump.
//
// Best-effort: logs a warning on failure, never fails the caller.
//
// Parameters:
//   - ctx: context for cancellation
//   - featureKey: key of the parent feature (e.g., "E01-F01")
//   - taskKey: key of the newly created task (for audit logging)
func (s *TaskService) maybeReopenParentFeature(ctx context.Context, featureKey string, taskKey string) {
	if !s.cascadeEnabled() {
		// Preserve legacy behavior when cascade dependencies are not wired (e.g., in tests).
		s.legacyMaybeReopenParentFeature(ctx, featureKey, taskKey)
		return
	}

	// Look up the feature by key to obtain its ID for the cascade trigger.
	if s.featureService == nil {
		return
	}
	feature, err := s.featureService.GetFeature(ctx, featureKey)
	if err != nil || feature == nil {
		return
	}

	cascadeParentReopens(ctx, s.cascadeDepsBundle(), cascadeTrigger{
		triggerKey:  taskKey,
		triggerKind: "creation",
		triggerType: models.EntityTypeTask,
		startLeg:    cascadeLegFeature,
		featureID:   feature.ID,
	})
}

// legacyMaybeReopenParentFeature uses the single-level reopen when cascade
// dependencies are not wired (AC-T3).
func (s *TaskService) legacyMaybeReopenParentFeature(ctx context.Context, featureKey string, taskKey string) {
	if s.featureService == nil {
		return
	}

	feature, err := s.featureService.GetFeature(ctx, featureKey)
	if err != nil {
		slog.Warn("auto-reopen check for feature failed", "feature", featureKey, "error", err)
		return
	}
	if feature == nil {
		return
	}

	featureWf := s.entitySvc.GetWorkflowService().ForLevel(workflow.LevelFeature)
	if !featureWf.IsTerminalStatus(string(feature.Status)) {
		return
	}

	target, err := legacyTaskReopenTarget(featureWf)
	if err != nil {
		slog.Warn("auto-reopen of feature skipped", "feature", featureKey, "error", err)
		return
	}
	targetStatus := models.FeatureStatus(target)

	oldStatus := string(feature.Status)
	_, err = s.featureService.UpdateFeature(ctx, feature.Key, FeatureUpdates{
		Status: &targetStatus,
	})
	if err != nil {
		slog.Warn("auto-reopen of feature failed", "feature", featureKey, "error", err)
		return
	}

	// Record history for the auto-reopen
	notes := fmt.Sprintf("auto-reopened: new task %s created under terminal feature", taskKey)
	recordEntityHistory(ctx, s.entityHistoryRepo, models.EntityTypeFeature, feature.ID,
		oldStatus, string(targetStatus), false, EntityHistoryOpts{
			Agent:  "system",
			Reason: notes,
		})
}

func legacyTaskReopenTarget(featureWf *workflow.Service) (string, error) {
	target, err := featureWf.PrimaryAggregationStatus()
	var noCandidate *config.NoCandidateError
	if errors.As(err, &noCandidate) {
		return featureWf.GetInitialStatusString(), nil
	}
	return target, err
}

func (s *TaskService) classifyTaskTransitionError(ctx context.Context, adapter *taskEntityRepoAdapter, key string, err error) error {
	if adapter.tx != nil && isSQLiteBusySnapshot(err) {
		rollbackAfterAggregateMutation(adapter.tx)
		if s.taskStatusMovedConcurrently(ctx, key, adapter.lastTask) {
			return ErrAdvanceGuardStaleFromStatus
		}
	}
	return err
}

func isSQLiteBusySnapshot(err error) bool {
	var coded interface{ Code() int }
	return errors.As(err, &coded) && coded.Code() == 517
}

func (s *TaskService) taskStatusMovedConcurrently(ctx context.Context, key string, expected *models.Task) bool {
	if expected == nil {
		return false
	}
	current, err := s.repo.GetByKey(ctx, key)
	if err != nil || current == nil {
		return false
	}
	return !strings.EqualFold(string(current.Status), string(expected.Status))
}
