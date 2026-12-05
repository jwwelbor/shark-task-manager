package services

import (
	"context"
	"fmt"
	"log/slog"
	"strings"

	"github.com/jwwelbor/shark-task-manager/internal/config"
	"github.com/jwwelbor/shark-task-manager/internal/models"
	"github.com/jwwelbor/shark-task-manager/internal/workflow"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/trace"
)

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
	return s.getNextStatus(ctx, key, false)
}

// GetNextStatusIgnoringUnmetDependencies provides choices for a forced
// task next-status invocation. Prerequisite reads and their errors still apply.
func (s *TaskService) GetNextStatusIgnoringUnmetDependencies(ctx context.Context, key string) (*NextStatusInfo, error) {
	return s.getNextStatus(ctx, key, true)
}

func (s *TaskService) getNextStatus(ctx context.Context, key string, ignoreUnmetDependencies bool) (*NextStatusInfo, error) {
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
	if info == nil || info.IsTerminal {
		return info, nil
	}
	err = s.ValidateDependencies(ctx, key, info.CurrentStatus)
	// Only the validator itself can report a confirmed unmet prerequisite.
	// Repository read failures are wrapped and remain errors.
	_, unmet := err.(*unmetTaskDependencyError)
	if err != nil && !(ignoreUnmetDependencies && unmet) {
		return nil, recordSpanError(span, err)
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

type unmetTaskDependencyError struct {
	taskKey, prerequisiteKey string
	prerequisiteStatus       models.TaskStatus
	terminalStatuses         []string
}

func (e *unmetTaskDependencyError) Error() string {
	return fmt.Sprintf("dependency not met: task %s depends on %s which is in status %s (must be one of: %s)",
		e.taskKey, e.prerequisiteKey, e.prerequisiteStatus, strings.Join(e.terminalStatuses, ", "))
}

// ValidateDependencies checks whether a task's prerequisites have reached
// a terminal status in the configured task workflow.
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
			return &unmetTaskDependencyError{
				taskKey: key, prerequisiteKey: dep.Key, prerequisiteStatus: dep.Status, terminalStatuses: terminal,
			}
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

		enrichment := s.taskActionEnrichment(ctx, task)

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

func (s *TaskService) taskActionEnrichment(ctx context.Context, task *models.Task) *config.TemplateEnrichmentData {
	if s.enrichRepo == nil {
		return nil
	}
	enrichment, err := s.enrichRepo.GetTaskEnrichment(ctx, task.ID)
	if err != nil {
		slog.Warn("Failed to fetch enrichment data for task", "task", task.Key, "error", err)
		return nil
	}
	return enrichment
}
