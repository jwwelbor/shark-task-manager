package services

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"

	"github.com/jwwelbor/shark-task-manager/internal/models"
	"github.com/jwwelbor/shark-task-manager/internal/workflow"
)

// statusTransitionOpts bundles metadata for routing through StatusUpdateRaw
// via the taskEntityRepoAdapter. Used by makeTaskEntityAdapter to pass
// agent/reason/documentPath/force to the adapter.
type statusTransitionOpts struct {
	// agent is the optional agent performing the transition.
	agent *string
	// notes is optional notes for the transition.
	notes *string
	// reason is optional rejection/block reason.
	reason *string
	// documentPath is optional path to a related document.
	documentPath *string
	// force is passed through to StatusUpdateRaw for repository-level handling.
	force bool
}

// taskEntityRepoAdapter adapts the typed TaskRepository to the EntityRepository
// interface, routing UpdateStatus through StatusUpdateRaw to preserve
// agent/reason/documentPath handling and capture auto-unblocked keys.
type taskEntityRepoAdapter struct {
	repo TaskRepository
	// tx, when set, makes the status write participate in the caller-owned
	// aggregate transaction.
	tx *sql.Tx
	// opts is set before each TransitionStatus call to pass transition-specific
	// metadata (agent, reason, documentPath, force) to StatusUpdateRaw.
	opts *statusTransitionOpts
	// lastTask caches the task fetched by GetByKey so UpdateStatus can access
	// timestamp fields without an extra DB round-trip.
	lastTask *models.Task
	// unblockedKeys captures the auto-unblocked task keys from StatusUpdateRaw,
	// retrieved by TaskService after EntityService.TransitionStatus returns.
	unblockedKeys []string
	// terminalStatuses is the task-level terminal-status list resolved from the
	// workflow service. Passed down to StatusUpdateRaw so the repository's
	// auto-unblock gate and dependency-satisfaction check use configured
	// terminality instead of a hardcoded completed/archived pair.
	terminalStatuses []string
	// executionStatuses and blockedStatuses classify phase transitions for the
	// repository's historical timestamp columns; unblockedStatus is the task
	// workflow's entry target for dependency recovery.
	executionStatuses []string
	blockedStatuses   []string
	unblockedStatus   models.TaskStatus
}

func (a *taskEntityRepoAdapter) GetByKey(ctx context.Context, key string) (models.Entity, error) {
	task, err := a.repo.GetByKey(ctx, key)
	if err != nil {
		return nil, err
	}
	if task == nil {
		return nil, nil
	}
	a.lastTask = task
	return task, nil
}

func (a *taskEntityRepoAdapter) GetByID(ctx context.Context, id int64) (models.Entity, error) {
	task, err := a.repo.GetByID(ctx, id)
	if err != nil {
		return nil, err
	}
	if task == nil {
		return nil, nil
	}
	return task, nil
}

func (a *taskEntityRepoAdapter) UpdateStatus(ctx context.Context, id int64, status string) error {
	if a.opts == nil {
		// Fallback: simple status update without metadata
		return a.repo.UpdateStatus(ctx, id, models.TaskStatus(status), nil, nil)
	}

	// Use cached task from GetByKey (EntityService calls GetByKey before UpdateStatus)
	task := a.lastTask
	if task == nil || task.ID != id {
		// Fallback: fetch task if cache miss
		var err error
		task, err = a.repo.GetByID(ctx, id)
		if err != nil {
			return fmt.Errorf("failed to get task for status update: %w", err)
		}
	}

	params := models.StatusUpdateParams{
		TaskID:          id,
		NewStatus:       models.TaskStatus(status),
		Agent:           a.opts.agent,
		Notes:           a.opts.notes,
		RejectionReason: a.opts.reason,
		DocumentPath:    a.opts.documentPath,
		Force:           a.opts.force,
		OldStatus:       string(task.Status),
		TaskKey:         task.Key,
		StartedAt:       task.StartedAt,
		CompletedAt:     task.CompletedAt,
		BlockedAt:       task.BlockedAt,

		TerminalStatuses:  a.terminalStatuses,
		ExecutionStatuses: a.executionStatuses,
		BlockedStatuses:   a.blockedStatuses,
		UnblockedStatus:   a.unblockedStatus,
	}

	var unblockedKeys []string
	var err error
	if a.tx != nil {
		unblockedKeys, err = a.repo.StatusUpdateRawWithTx(ctx, a.tx, params)
	} else {
		unblockedKeys, err = a.repo.StatusUpdateRaw(ctx, params)
	}
	if err != nil {
		return err
	}
	a.unblockedKeys = unblockedKeys
	return nil
}

func (a *taskEntityRepoAdapter) UpdateStatusIfCurrent(ctx context.Context, id int64, expectedCurrentStatus, newStatus string) (bool, error) {
	task := a.lastTask
	if task == nil || task.ID != id {
		var err error
		task, err = a.repo.GetByID(ctx, id)
		if err != nil {
			return false, fmt.Errorf("failed to get task for guarded status update: %w", err)
		}
	}
	if task == nil {
		return false, nil
	}
	// The status comparison above (and a.lastTask generally) is a cheap
	// fast-path only — it can be stale under concurrent writers. Correctness
	// comes from Guarded:true below, which makes the WHERE clause of the
	// UPDATE itself the compare-and-swap, evaluated atomically by SQLite as
	// part of one statement. Do not rely on this pre-check to reject a stale
	// caller; it exists only to skip building params when obviously stale.
	if !strings.EqualFold(string(task.Status), expectedCurrentStatus) {
		return false, nil
	}

	if a.opts == nil {
		return a.repo.UpdateStatusIfCurrent(ctx, id, models.TaskStatus(expectedCurrentStatus), models.TaskStatus(newStatus))
	}

	params := a.guardedStatusParams(task, expectedCurrentStatus, newStatus)

	var unblockedKeys []string
	var err error
	if a.tx != nil {
		unblockedKeys, err = a.repo.StatusUpdateRawWithTx(ctx, a.tx, params)
	} else {
		unblockedKeys, err = a.repo.StatusUpdateRaw(ctx, params)
	}
	if errors.Is(err, models.ErrGuardedUpdateStale) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	a.unblockedKeys = unblockedKeys
	return true, nil
}

// guardedStatusParams builds the raw status update parameters for a guarded
// (compare-and-swap) transition of task.
func (a *taskEntityRepoAdapter) guardedStatusParams(task *models.Task, expectedCurrentStatus, newStatus string) models.StatusUpdateParams {
	params := models.StatusUpdateParams{
		TaskID:          task.ID,
		NewStatus:       models.TaskStatus(newStatus),
		Agent:           a.opts.agent,
		Notes:           a.opts.notes,
		RejectionReason: a.opts.reason,
		DocumentPath:    a.opts.documentPath,
		Force:           a.opts.force,
		OldStatus:       expectedCurrentStatus,
		TaskKey:         task.Key,
		StartedAt:       task.StartedAt,
		CompletedAt:     task.CompletedAt,
		BlockedAt:       task.BlockedAt,
		Guarded:         true,

		TerminalStatuses:  a.terminalStatuses,
		ExecutionStatuses: a.executionStatuses,
		BlockedStatuses:   a.blockedStatuses,
		UnblockedStatus:   a.unblockedStatus,
	}
	return params
}

func (a *taskEntityRepoAdapter) Update(ctx context.Context, entity models.Entity) error {
	task, ok := entity.(*models.Task)
	if !ok {
		return fmt.Errorf("taskEntityRepoAdapter: expected *models.Task, got %T", entity)
	}
	return a.repo.Update(ctx, task)
}

func (a *taskEntityRepoAdapter) GetContextData(ctx context.Context, id int64) (*string, error) {
	task, err := a.repo.GetByID(ctx, id)
	if err != nil {
		return nil, err
	}
	return task.ContextData, nil
}

func (a *taskEntityRepoAdapter) UpdateContextData(ctx context.Context, id int64, data *string) error {
	task, err := a.repo.GetByID(ctx, id)
	if err != nil {
		return err
	}
	task.ContextData = data
	return a.repo.Update(ctx, task)
}

// makeTaskEntityAdapter creates a taskEntityRepoAdapter configured with the
// given TransitionOptions for routing through StatusUpdateRaw.
func (s *TaskService) makeTaskEntityAdapter(opts TransitionOptions) *taskEntityRepoAdapter {
	var agentPtr, reasonPtr, docPathPtr *string
	if opts.Agent != "" {
		agentPtr = &opts.Agent
	}
	if opts.Reason != "" {
		reasonPtr = &opts.Reason
	}
	if opts.DocumentPath != "" {
		docPathPtr = &opts.DocumentPath
	}

	return &taskEntityRepoAdapter{
		repo: s.repo,
		opts: &statusTransitionOpts{
			agent:        agentPtr,
			reason:       reasonPtr,
			documentPath: docPathPtr,
			force:        opts.Force,
		},
		terminalStatuses:  s.taskTerminalStatuses(),
		executionStatuses: s.taskExecutionStatuses(),
		blockedStatuses:   s.taskStatusesByPhase("blocked"),
		unblockedStatus:   models.TaskStatus(s.entitySvc.GetWorkflowService().GetDefaultStatus()),
	}
}

// taskTerminalStatuses returns the configured terminal statuses for the task
// workflow. Used to hand the repository layer a config-driven terminal set
// instead of letting it apply its hardcoded fallback.
func (s *TaskService) taskTerminalStatuses() []string {
	wf := s.entitySvc.GetWorkflowService().ForLevel(workflow.LevelTask)
	if wf == nil {
		return nil
	}
	return wf.GetTerminalStatuses()
}

func (s *TaskService) taskStatusesByPhase(phase string) []string {
	wf := s.entitySvc.GetWorkflowService().ForLevel(workflow.LevelTask)
	if wf == nil {
		return nil
	}
	return wf.GetStatusesByPhase(phase)
}

// taskExecutionStatuses accepts the current workflow vocabulary (execution)
// and the established task-workflow vocabulary (development). The latter is
// the default shipped task workflow's active work phase.
func (s *TaskService) taskExecutionStatuses() []string {
	statuses := s.taskStatusesByPhase("execution")
	if len(statuses) != 0 {
		return statuses
	}
	return s.taskStatusesByPhase("development")
}
