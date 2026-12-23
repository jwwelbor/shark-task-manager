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
	// suppressRejection keeps a reason out of rejection_reason, so the
	// repository writes no legacy rejection note for it.
	suppressRejection bool
	// force is passed through to StatusUpdateRaw for repository-level handling.
	force bool
}

// taskEntityRepoAdapter adapts the typed TaskRepository to the EntityRepository
// interface, routing UpdateStatus through StatusUpdateRaw to preserve
// agent/reason/documentPath handling and capture auto-unblocked keys.
type taskEntityRepoAdapter struct {
	repo TaskRepository
	// tx, when set, makes the status read and write participate in the caller-owned
	// aggregate transaction so callers (e.g. MaxOpenConns(1)) never touch *sql.DB.
	tx *sql.Tx
	// opts is set before each TransitionStatus call to pass transition-specific
	// metadata (agent, reason, documentPath, force) to StatusUpdateRaw.
	opts *statusTransitionOpts
	// lastTask caches the task fetched by GetByKey so UpdateStatus can access
	// timestamp fields without an extra DB round-trip.
	lastTask *models.Task
	// unblockedKeys captures the auto-unblocked task keys from StatusUpdateRaw,
	// retrieved by TaskService after EntityService.TransitionStatus returns.
	unblockedKeys     []string
	dependencyChanges []models.TaskDependencyChange
	// The repository applies the workflow's phase and dependency classifications.
	executionStatuses []string
	dependencyPolicy  models.TaskDependencyStatusPolicy
	// skipHistory suppresses TaskRepository's internal entity_history insert
	// (and premature rejection note) when EntityService owns history recording.
	skipHistory   bool
	lastTaskID    int64
	lastOldStatus string
	lastNewStatus models.TaskStatus
}

func (a *taskEntityRepoAdapter) withSkipHistory(skip bool) EntityRepository {
	a.skipHistory = skip
	return a
}

type taskRejectionNoteRecorder interface {
	RecordRejectionNoteWithTx(ctx context.Context, tx *sql.Tx, taskID, historyID int64, oldStatus string, newStatus models.TaskStatus, rejectionReason, agent, documentPath *string) error
}

// RecordPostHistoryNote writes the transactional rejection note after
// EntityService records the entity_history row so the note links to the real
// non-zero entity_history.id. Non-transactional transitions leave note creation
// to EntityService.createTransitionNote.
func (a *taskEntityRepoAdapter) RecordPostHistoryNote(ctx context.Context, historyID int64) (bool, error) {
	if a.tx == nil || !a.skipHistory {
		return false, nil
	}
	if a.opts == nil || a.opts.suppressRejection || a.opts.reason == nil {
		return true, nil
	}
	recorder, ok := a.repo.(taskRejectionNoteRecorder)
	if !ok {
		return true, nil
	}
	return true, recorder.RecordRejectionNoteWithTx(
		ctx, a.tx, a.lastTaskID, historyID, a.lastOldStatus, a.lastNewStatus,
		a.opts.reason, a.opts.agent, a.opts.documentPath,
	)
}

type taskTxReader interface {
	GetByKeyTx(ctx context.Context, tx *sql.Tx, key string) (*models.Task, error)
	GetByIDTx(ctx context.Context, tx *sql.Tx, id int64) (*models.Task, error)
}

func (a *taskEntityRepoAdapter) GetByKey(ctx context.Context, key string) (models.Entity, error) {
	var task *models.Task
	var err error
	if a.tx != nil {
		txReader, ok := a.repo.(taskTxReader)
		if !ok {
			return nil, fmt.Errorf("taskEntityRepoAdapter.GetByKey: repository does not support transactional read")
		}
		task, err = txReader.GetByKeyTx(ctx, a.tx, key)
	} else {
		task, err = a.repo.GetByKey(ctx, key)
	}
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
	var task *models.Task
	var err error
	if a.tx != nil {
		txReader, ok := a.repo.(taskTxReader)
		if !ok {
			return nil, fmt.Errorf("taskEntityRepoAdapter.GetByID: repository does not support transactional read")
		}
		task, err = txReader.GetByIDTx(ctx, a.tx, id)
	} else {
		task, err = a.repo.GetByID(ctx, id)
	}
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
		if a.tx != nil {
			return fmt.Errorf("taskEntityRepoAdapter.UpdateStatus: transition options are required inside a transaction")
		}
		if a.skipHistory {
			_, err := updateTaskStatusSkipHistory(ctx, a.repo, id, "", status, false)
			return err
		}
		// Fallback: simple status update without metadata
		return a.repo.UpdateStatus(ctx, id, models.TaskStatus(status), nil, nil)
	}

	task, err := a.taskForStatusUpdate(ctx, id)
	if err != nil {
		return fmt.Errorf("failed to get task for status update: %w", err)
	}
	params := a.statusParams(id, task, string(task.Status), status)
	// The classification and history source must still be the stored source
	// when the update executes, even without the optional replay ledger.
	params.Guarded = true
	params.ExactSourceStatus = true
	err = a.writeStatus(ctx, params)
	if errors.Is(err, models.ErrGuardedUpdateStale) {
		return ErrAdvanceGuardStaleFromStatus
	}
	return err
}

func (a *taskEntityRepoAdapter) UpdateStatusIfCurrent(ctx context.Context, id int64, expectedCurrentStatus, newStatus string) (bool, error) {
	task, err := a.taskForStatusUpdate(ctx, id)
	if err != nil {
		return false, fmt.Errorf("failed to get task for guarded status update: %w", err)
	}
	// The cached comparison is a fast path. The repository enforces the
	// expected status atomically when Guarded is set.
	if task == nil || !strings.EqualFold(string(task.Status), expectedCurrentStatus) {
		return false, nil
	}
	if a.opts == nil {
		if a.tx != nil {
			return false, fmt.Errorf("taskEntityRepoAdapter.UpdateStatusIfCurrent: transition options are required inside a transaction")
		}
		if a.skipHistory {
			return updateTaskStatusSkipHistory(ctx, a.repo, id, expectedCurrentStatus, newStatus, true)
		}
		return a.repo.UpdateStatusIfCurrent(ctx, id, models.TaskStatus(expectedCurrentStatus), models.TaskStatus(newStatus))
	}
	params := a.statusParams(id, task, expectedCurrentStatus, newStatus)
	params.Guarded = true
	params.ExactSourceStatus = true
	err = a.writeStatus(ctx, params)
	if errors.Is(err, models.ErrGuardedUpdateStale) {
		return false, nil
	}
	return err == nil, err
}

func (a *taskEntityRepoAdapter) taskForStatusUpdate(ctx context.Context, id int64) (*models.Task, error) {
	if a.lastTask != nil && a.lastTask.ID == id {
		return a.lastTask, nil
	}
	if a.tx != nil {
		txReader, ok := a.repo.(taskTxReader)
		if !ok {
			return nil, fmt.Errorf("taskEntityRepoAdapter.taskForStatusUpdate: repository does not support transactional read")
		}
		return txReader.GetByIDTx(ctx, a.tx, id)
	}
	return a.repo.GetByID(ctx, id)
}

func (a *taskEntityRepoAdapter) statusParams(id int64, task *models.Task, oldStatus, newStatus string) models.StatusUpdateParams {
	return models.StatusUpdateParams{
		TaskID:          id,
		NewStatus:       models.TaskStatus(newStatus),
		Agent:           a.opts.agent,
		Notes:           a.opts.notes,
		RejectionReason: a.opts.reason,
		DocumentPath:    a.opts.documentPath,
		Force:           a.opts.force,
		SkipHistory:     a.skipHistory,
		OldStatus:       oldStatus,
		TaskKey:         task.Key,
		StartedAt:       task.StartedAt,
		CompletedAt:     task.CompletedAt,
		BlockedAt:       task.BlockedAt,

		TerminalStatuses:           a.dependencyPolicy.TerminalStatuses,
		ExecutionStatuses:          a.executionStatuses,
		BlockedStatuses:            a.dependencyPolicy.BlockedStatuses,
		BlockedPhaseConfigured:     a.dependencyPolicy.BlockedPhaseConfigured,
		UnblockedStatus:            a.dependencyPolicy.UnblockedStatus,
		DependencyBlockTarget:      a.dependencyPolicy.BlockTarget,
		DependencyBlockTargetError: a.dependencyPolicy.BlockTargetError,
	}
}

type taskDetailedStatusWriter interface {
	StatusUpdateRawDetailed(context.Context, models.StatusUpdateParams) (models.TaskDependencyMutation, error)
	StatusUpdateRawDetailedWithTx(context.Context, *sql.Tx, models.StatusUpdateParams) (models.TaskDependencyMutation, error)
}

func (a *taskEntityRepoAdapter) writeStatus(ctx context.Context, params models.StatusUpdateParams) error {
	if detailed, ok := a.repo.(taskDetailedStatusWriter); ok {
		return a.writeDetailedStatus(ctx, detailed, params)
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
	a.lastTaskID = params.TaskID
	a.lastOldStatus = params.OldStatus
	a.lastNewStatus = params.NewStatus
	return nil
}

func (a *taskEntityRepoAdapter) writeDetailedStatus(ctx context.Context, repo taskDetailedStatusWriter, params models.StatusUpdateParams) error {
	var result models.TaskDependencyMutation
	var err error
	if a.tx != nil {
		result, err = repo.StatusUpdateRawDetailedWithTx(ctx, a.tx, params)
	} else {
		result, err = repo.StatusUpdateRawDetailed(ctx, params)
	}
	if err != nil {
		return err
	}
	a.unblockedKeys = result.UnblockedKeys
	a.dependencyChanges = result.Changes
	a.lastTaskID = params.TaskID
	a.lastOldStatus = params.OldStatus
	a.lastNewStatus = params.NewStatus
	return nil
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
	var agentPtr, reasonPtr, notesPtr, docPathPtr *string
	if opts.Agent != "" {
		agentPtr = &opts.Agent
	}
	if opts.Reason != "" {
		reasonPtr = &opts.Reason
	}
	if opts.SuppressRejectionNote {
		// A RejectionReason makes the repository insert a legacy rejection
		// note; keep the reason as a plain history note instead.
		notesPtr, reasonPtr = reasonPtr, nil
	}
	if opts.DocumentPath != "" {
		docPathPtr = &opts.DocumentPath
	}

	return &taskEntityRepoAdapter{
		repo: s.repo,
		opts: &statusTransitionOpts{
			agent:             agentPtr,
			notes:             notesPtr,
			suppressRejection: opts.SuppressRejectionNote,
			reason:            reasonPtr,
			documentPath:      docPathPtr,
			force:             opts.Force,
		},
		executionStatuses: s.taskExecutionStatuses(),
		dependencyPolicy:  resolveTaskDependencyPolicy(s.entitySvc.GetWorkflowService()),
		skipHistory:       s.entitySvc.HasHistoryRepo(),
	}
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
