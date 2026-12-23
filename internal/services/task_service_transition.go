package services

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"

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

func (s *TaskService) taskTransitionRegresses(result *TransitionResult) bool {
	taskWf := s.entitySvc.GetWorkflowService().ForLevel(workflow.LevelTask)
	terminal := taskTerminalStatuses(taskWf)
	return taskTerminalStatusMatches(terminal, result.FromStatus) && !taskTerminalStatusMatches(terminal, result.ToStatus)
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
