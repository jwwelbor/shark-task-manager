package services

import (
	"context"
	"database/sql"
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

	// Create task-specific adapter that routes UpdateStatus through StatusUpdateRaw.
	// Aggregate coordination keeps that status write and the parent refresh in one
	// caller-owned transaction.
	adapter := s.makeTaskEntityAdapter(opts)
	var aggregateTx *sql.Tx
	if s.aggregateCoordinator != nil {
		var txErr error
		aggregateTx, txErr = s.repo.BeginTx(ctx)
		if txErr != nil {
			return nil, recordSpanError(span, fmt.Errorf("failed to begin task aggregate transaction: %w", txErr))
		}
		defer rollbackAfterAggregateMutation(aggregateTx)
		adapter.tx = aggregateTx
	} else if rework != nil {
		return nil, fmt.Errorf("review rework transition for task %s requires aggregate transaction support", key)
	}

	result, err := s.runEntityTransition(ctx, aggregateTx, adapter, key, targetStatus, opts, rework)
	if err != nil {
		return nil, recordSpanError(span, err)
	}

	// Post-hook: auto-unblock dependents (task-specific behavior)
	// StatusUpdateRaw returns unblocked keys; retrieve them from the adapter
	if len(adapter.unblockedKeys) > 0 {
		result.Message = fmt.Sprintf("Transitioned: %s -> %s (auto-unblocked: %s)",
			result.FromStatus, result.ToStatus, strings.Join(adapter.unblockedKeys, ", "))
	}

	// Post-hook: recalculate feature progress and reopen parents.
	if aggregateTx != nil {
		err = s.commitTransitionAggregates(ctx, aggregateTx, adapter.lastTask, key, result)
	} else {
		s.legacyPostTransition(ctx, adapter.lastTask, key, result)
	}
	if err != nil {
		return nil, recordSpanError(span, err)
	}
	if err := indexEntityIfConfigured(ctx, s.searchIndexer, models.EntityTypeTask, result.EntityID); err != nil {
		return nil, recordSpanError(span, err)
	}

	return result, nil
}

// runEntityTransition delegates the full transition flow to EntityService:
// validation, normalization, force-reason check, backward detection, status
// update (via adapter), history recording, rejection notes, action resolution.
func (s *TaskService) runEntityTransition(ctx context.Context, aggregateTx *sql.Tx, adapter *taskEntityRepoAdapter, key, targetStatus string, opts TransitionOptions, rework *reviewReworkTransitionRequest) (*TransitionResult, error) {
	transitionFeatures := DefaultTransitionFeatures()
	if aggregateTx == nil {
		return s.entitySvc.TransitionStatus(
			ctx, adapter, models.EntityTypeTask, key, targetStatus, opts,
			transitionFeatures, s.makeResolveActionFn(ctx),
		)
	}
	// TaskRepository.StatusUpdateRawWithTx creates the rejection note in the
	// same transaction, so EntityService must not create a duplicate.
	transitionFeatures.CreateRejectionNotes = false
	if rework != nil {
		return s.entitySvc.TransitionReviewReworkWithTx(ctx, aggregateTx, adapter,
			models.EntityTypeTask, key, rework.outcomeKey, targetStatus, opts,
			transitionFeatures, s.makeResolveActionFn(ctx), rework.parent, rework.leaseVerifier)
	}
	return s.entitySvc.TransitionStatusWithTx(
		ctx, aggregateTx, adapter, models.EntityTypeTask, key, targetStatus, opts,
		transitionFeatures, s.makeResolveActionFn(ctx),
	)
}

// commitTransitionAggregates refreshes the feature and epic in the caller-owned
// transaction and commits it. Aggregate coordination is the authoritative path.
func (s *TaskService) commitTransitionAggregates(ctx context.Context, tx *sql.Tx, task *models.Task, key string, result *TransitionResult) error {
	if task == nil {
		return fmt.Errorf("task %s was not loaded for aggregate maintenance", key)
	}
	triggerKind := "transition"
	taskWf := s.entitySvc.GetWorkflowService().ForLevel(workflow.LevelTask)
	if result.Transitioned && taskWf.IsTerminalStatus(result.FromStatus) && !taskWf.IsTerminalStatus(result.ToStatus) {
		triggerKind = "regression"
	}
	if err := s.aggregateCoordinator.RefreshFeatureAndEpic(ctx, tx, task.FeatureID, cascadeTrigger{
		triggerKey: task.Key, triggerKind: triggerKind, triggerType: models.EntityTypeTask, startLeg: cascadeLegFeature, featureID: task.FeatureID,
	}); err != nil {
		return fmt.Errorf("failed to maintain task aggregates: %w", err)
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("failed to commit task aggregate transaction: %w", err)
	}
	return nil
}

// legacyPostTransition recalculates feature progress and reopens terminal
// parents when no aggregate coordinator is wired (partially wired test and
// embedding environments).
func (s *TaskService) legacyPostTransition(ctx context.Context, task *models.Task, key string, result *TransitionResult) {
	var taskErr error
	if task == nil {
		task, taskErr = s.repo.GetByKey(ctx, key)
	}
	if taskErr != nil || task == nil {
		return
	}
	s.recalculateFeatureProgress(ctx, task.FeatureID)

	// Cascade post-hook: reopen terminal parents when a task regresses from
	// a terminal status to a non-terminal status (AC-01 / REQ-F-001).
	if !s.cascadeEnabled() {
		return
	}
	taskWf := s.entitySvc.GetWorkflowService().ForLevel(workflow.LevelTask)
	if taskWf.IsTerminalStatus(result.FromStatus) && !taskWf.IsTerminalStatus(result.ToStatus) {
		cascadeParentReopens(ctx, s.cascadeDepsBundle(), cascadeTrigger{
			triggerKey:  key,
			triggerKind: "regression",
			triggerType: models.EntityTypeTask,
			startLeg:    cascadeLegFeature,
			featureID:   task.FeatureID,
		})
	}
}

// GetNextStatus returns available status transitions for a task.
// Delegates to EntityService.GetNextStatus for shared logic.
//
// Parameters:
//   - ctx: context for cancellation and timeout
//   - key: task key to check
//
// Returns:
//   - *NextStatusInfo: current status and available transitions with orchestrator actions
//   - error: not found errors or repository errors
//
// Errors:
//   - NotFoundError: task not found
//   - RepositoryError: database query failed
func (s *TaskService) GetNextStatus(ctx context.Context, key string) (*NextStatusInfo, error) {
	ctx, span := s.getTracer().Start(ctx, "TaskService.GetNextStatus",
		trace.WithAttributes(attribute.String("task.key", key)),
	)
	defer span.End()

	// Use a simple read-only adapter (no StatusUpdateRaw needed for GetNextStatus)
	adapter := &taskEntityRepoAdapter{repo: s.repo}
	info, err := s.entitySvc.GetNextStatus(ctx, adapter, models.EntityTypeTask, key, s.makeResolveActionFn(ctx))
	if err != nil {
		return nil, recordSpanError(span, err)
	}
	if info != nil && !info.IsTerminal {
		if err := s.ValidateDependencies(ctx, key, info.CurrentStatus); err != nil {
			return nil, recordSpanError(span, err)
		}
	}
	return info, nil
}

// ValidateStatus checks if a status is valid in the task workflow.
//
// Parameters:
//   - status: status string to validate
//
// Returns:
//   - error: WorkflowError if status is invalid
func (s *TaskService) ValidateStatus(status string) error {
	return s.entitySvc.GetWorkflowService().ValidateStatus(status)
}

// ValidateDependencies checks if a task's dependencies are met for the given transition.
// Includes circular dependency detection using depth-first search.
//
// Parameters:
//   - ctx: context for cancellation and timeout
//   - key: task key to validate
//   - targetStatus: status the task wants to transition to
//
// Returns:
//   - error: DependencyError if dependencies not met, circular dependency detected, or repository errors
//
// Errors:
//   - DependencyError: one or more dependencies are not satisfied or circular dependency found
//   - NotFoundError: task not found
//   - RepositoryError: database query failed
func (s *TaskService) ValidateDependencies(ctx context.Context, key string, targetStatus string) error {
	dependencies, err := s.repo.GetTaskDependencies(ctx, key)
	if err != nil {
		return fmt.Errorf("failed to get dependencies for task %s: %w", key, err)
	}

	if len(dependencies) == 0 {
		return nil
	}

	// Terminal classification is config-driven: a dependency is satisfied when
	// its status is terminal in the *task* workflow. Delegating to
	// workflow.Service.IsTerminalStatus (rather than a hardcoded
	// completed/archived pair) keeps custom workflows that rename or add
	// terminal statuses working, and matches CascadeService.dependenciesSatisfied
	// so "is this dependency satisfied?" has one answer across the codebase.
	// A nil workflow yields "not terminal", so a dependency blocks rather than
	// silently passing (mirrors plan_hierarchy_service.go).
	taskWf := s.entitySvc.GetWorkflowService().ForLevel(workflow.LevelTask)
	var terminal []string
	if taskWf != nil {
		terminal = taskWf.GetTerminalStatuses()
	}
	for _, dep := range dependencies {
		if taskWf == nil || !taskWf.IsTerminalStatus(string(dep.Status)) {
			return fmt.Errorf("dependency not met: task %s depends on %s which is in status %s (must be one of: %s)",
				key, dep.Key, dep.Status, strings.Join(terminal, ", "))
		}
	}

	return nil
}

// makeResolveActionFn returns a ResolveActionFn callback that generates
// task-specific placeholders for orchestrator action resolution.
// Closes over ctx for enrichment data fetching.
func (s *TaskService) makeResolveActionFn(ctx context.Context) ResolveActionFn {
	return func(entity models.Entity, status string) *config.PopulatedAction {
		task, ok := entity.(*models.Task)
		if !ok {
			return nil
		}

		// Fetch enrichment data (optional, graceful degradation)
		var enrichment *config.TemplateEnrichmentData
		if s.enrichRepo != nil {
			data, err := s.enrichRepo.GetTaskEnrichment(ctx, task.ID)
			if err != nil {
				slog.Warn("Failed to fetch enrichment data for task", "task", task.Key, "error", err)
			} else {
				enrichment = data
			}
		}

		// Determine which placeholder function to use based on available repositories
		var placeholders map[string]string
		if s.docRepo != nil && s.relRepo != nil {
			placeholders = config.TaskPlaceholdersWithRelated(ctx, task, s.docRepo, s.relRepo, enrichment)
		} else {
			placeholders = config.TaskPlaceholders(task)
			config.ApplyEnrichmentData(enrichment, placeholders)
		}

		// Fresh transition context: suppress RESUME CONTEXT preamble in templates.
		// is_resume="true" is reserved for shark get (display_service.go).
		placeholders["is_resume"] = "false"

		// Delegate workflow lookup + PopulatedAction construction to shared helper
		return s.entitySvc.ResolveActionForStatus(status, placeholders)
	}
}
