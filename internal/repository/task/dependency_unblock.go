package task

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"github.com/jwwelbor/shark-task-manager/internal/models"
	"github.com/jwwelbor/shark-task-manager/internal/repository/dbconn"
)

// Constants for dependency block reason prefixes.
// These are used to identify tasks blocked due to dependency relationships
// (as opposed to manual blocks) for auto-unblock eligibility.
const (
	DependencyReopenedBlockReasonPrefix = "Prerequisite task "
	AutoBlockedReasonPrefix             = "Auto-blocked:"
)

// defaultTaskTerminalStatuses is the fallback terminal-status list used when a
// caller does not supply terminalStatuses. It preserves the historical
// hardcoded pair so existing callers keep their behavior. New callers should
// pass workflow.Service.ForLevel(workflow.LevelTask).GetTerminalStatuses()
// instead — the repository layer must not own this business rule, it only
// applies the list the service hands it. Same contract as
// defaultBugTerminalStatuses / defaultChangeCardTerminalStatuses.
var defaultTaskTerminalStatuses = []string{"completed", "archived"}

var defaultTaskExecutionStatuses = []string{"in_progress"}

var defaultTaskBlockedStatuses = []string{"blocked"}

const defaultTaskUnblockedStatus models.TaskStatus = "todo"

const defaultTaskReopenStatus models.TaskStatus = "in_progress"

// isTerminalTaskStatus reports whether status appears in terminalStatuses
// (case-insensitively), falling back to defaultTaskTerminalStatuses when the
// caller supplied none.
func isTerminalTaskStatus(terminalStatuses []string, status models.TaskStatus) bool {
	return taskStatusInList(terminalStatuses, defaultTaskTerminalStatuses, status)
}

func isExecutionTaskStatus(executionStatuses []string, status models.TaskStatus) bool {
	return taskStatusInList(executionStatuses, defaultTaskExecutionStatuses, status)
}

func isBlockedTaskStatus(blockedStatuses []string, status models.TaskStatus) bool {
	return taskStatusInList(blockedStatuses, defaultTaskBlockedStatuses, status)
}

func isDependencyHoldStatus(blockedStatuses []string, configured bool, status models.TaskStatus) bool {
	if configured {
		return taskStatusInList(blockedStatuses, nil, status)
	}
	return isBlockedTaskStatus(blockedStatuses, status)
}

func taskStatusInList(statuses, fallback []string, status models.TaskStatus) bool {
	list := statuses
	if len(list) == 0 {
		list = fallback
	}
	for _, t := range list {
		if strings.EqualFold(t, string(status)) {
			return true
		}
	}
	return false
}

// AutoUnblockDependents checks all tasks that depend on the completed task and
// unblocks those whose dependencies are all satisfied. Only tasks blocked with
// a dependency-pattern reason (set by ReopenTaskWithAutoBlock) are eligible.
// Returns the keys of tasks that were auto-unblocked.
//
// terminalStatuses is the caller-supplied (service-resolved) terminal-status
// list used to decide dependency satisfaction; pass nil to accept the
// documented default.
func (r *TaskRepository) AutoUnblockDependents(ctx context.Context, tx *sql.Tx, completedTaskKey string, terminalStatuses []string) ([]string, error) {
	return r.AutoUnblockDependentsWithPolicy(ctx, tx, completedTaskKey, terminalStatuses, nil, "")
}

// AutoUnblockDependentsWithPolicy applies a service-resolved dependency status
// policy while retaining the historical AutoUnblockDependents API for direct
// repository callers.
func (r *TaskRepository) AutoUnblockDependentsWithPolicy(ctx context.Context, tx *sql.Tx, completedTaskKey string, terminalStatuses, blockedStatuses []string, unblockedStatus models.TaskStatus) ([]string, error) {
	return r.autoUnblockDependents(ctx, tx, completedTaskKey, models.TaskDependencyStatusPolicy{
		TerminalStatuses: terminalStatuses,
		BlockedStatuses:  blockedStatuses,
		UnblockedStatus:  unblockedStatus,
	})
}

func (r *TaskRepository) autoUnblockDependents(ctx context.Context, tx *sql.Tx, completedTaskKey string, policy models.TaskDependencyStatusPolicy) ([]string, error) {
	result, err := r.autoUnblockDependentsDetailed(ctx, tx, completedTaskKey, policy)
	if err != nil {
		return nil, err
	}
	return result.UnblockedKeys, nil
}

func (r *TaskRepository) autoUnblockDependentsDetailed(ctx context.Context, tx *sql.Tx, completedTaskKey string, policy models.TaskDependencyStatusPolicy) (models.TaskDependencyMutation, error) {
	var result models.TaskDependencyMutation
	graph, err := loadDependencyGraph(ctx, tx, completedTaskKey)
	if err != nil {
		return result, fmt.Errorf("failed to get dependents: %w", err)
	}
	return r.autoUnblockFromGraph(ctx, tx, graph, completedTaskKey, policy, nil, nil)
}

func (r *TaskRepository) autoUnblockFromGraph(ctx context.Context, tx *sql.Tx, graph *dependencyGraph, completedTaskKey string, policy models.TaskDependencyStatusPolicy, excluded, checked map[string]bool) (models.TaskDependencyMutation, error) {
	var result models.TaskDependencyMutation
	root := graph.byKey[completedTaskKey]
	if root == nil {
		return result, fmt.Errorf("failed to get dependents: task %s has no resolvable epic", completedTaskKey)
	}

	if checked == nil {
		checked = make(map[string]bool)
	}
	for _, dependent := range graph.dependents(root) {
		released, err := r.tryDependencyRecovery(ctx, tx, graph, dependent, policy, excluded, checked)
		if err != nil {
			return result, err
		}
		if !released {
			continue
		}

		result.UnblockedKeys = append(result.UnblockedKeys, dependent.Key)
		result.Changes = append(result.Changes, models.TaskDependencyChange{TaskID: dependent.ID, TaskKey: dependent.Key, FeatureID: dependent.FeatureID, Kind: models.TaskDependencyUnblocked})
	}

	return result, nil
}

// isDependencyBlocked returns true if the task was blocked due to a dependency
// (by ReopenTaskWithAutoBlock), not a manual block.
func isDependencyBlocked(task *models.Task) bool {
	if task.BlockedReason == nil || *task.BlockedReason == "" {
		return false
	}
	reason := *task.BlockedReason
	return strings.HasPrefix(reason, DependencyReopenedBlockReasonPrefix) ||
		strings.HasPrefix(reason, AutoBlockedReasonPrefix)
}

// allDependenciesSatisfiedInTx checks whether every dependency of the task is
// in a terminal status. It checks both the legacy depends_on JSON field and the
// entity_relationships table.
//
// Terminality is decided by the caller-supplied terminalStatuses list (resolved
// from the task workflow by the service layer) rather than a hardcoded
// completed/archived pair, so custom workflows that rename terminal statuses
// keep unblocking correctly. Empty list => documented default.
func (r *TaskRepository) allDependenciesSatisfiedInTx(ctx context.Context, tx *sql.Tx, task *models.Task, terminalStatuses []string) (bool, error) {
	// 1. Check legacy depends_on JSON field
	satisfied, err := legacyDependenciesSatisfiedInTx(ctx, tx, task, terminalStatuses)
	if err != nil || !satisfied {
		return false, err
	}

	// 2. Check entity_relationships table for outgoing depends_on relationships
	relQuery := `
		SELECT t.status FROM entity_relationships er
		LEFT JOIN tasks t ON t.id = er.to_entity_id
		WHERE er.from_entity_type = 'task' AND er.from_entity_id = ?
		  AND er.to_entity_type = 'task'
		  AND er.relationship_type = 'depends_on'
	`
	rows, err := tx.QueryContext(ctx, relQuery, task.ID)
	if err != nil {
		return false, fmt.Errorf("failed to query entity_relationships for %s: %w", task.Key, err)
	}
	defer rows.Close()

	for rows.Next() {
		var status sql.NullString
		if err := rows.Scan(&status); err != nil {
			return false, fmt.Errorf("failed to scan relationship dependency status: %w", err)
		}

		if !status.Valid || !isTerminalTaskStatus(terminalStatuses, models.TaskStatus(status.String)) {
			return false, nil
		}
	}
	if err := rows.Err(); err != nil {
		return false, fmt.Errorf("error iterating relationship dependencies for %s: %w", task.Key, err)
	}

	return true, nil
}

func legacyDependenciesSatisfiedInTx(ctx context.Context, tx *sql.Tx, task *models.Task, terminalStatuses []string) (bool, error) {
	if task.DependsOn == nil || *task.DependsOn == "" || *task.DependsOn == "[]" {
		return true, nil
	}
	var deps []string
	if err := json.Unmarshal([]byte(*task.DependsOn), &deps); err != nil {
		return false, fmt.Errorf("invalid depends_on JSON for %s: %w", task.Key, err)
	}
	if deps == nil {
		return false, nil
	}

	for _, depKey := range deps {
		var status string
		err := tx.QueryRowContext(ctx, "SELECT status FROM tasks WHERE key = ?", depKey).Scan(&status)
		if err == sql.ErrNoRows {
			// Dependency task doesn't exist - treat as unsatisfied
			return false, nil
		}
		if err != nil {
			return false, fmt.Errorf("failed to check status of dependency %s: %w", depKey, err)
		}
		if !isTerminalTaskStatus(terminalStatuses, models.TaskStatus(status)) {
			return false, nil
		}
	}
	return true, nil
}

// unblockTaskInTx transitions a task from blocked to todo within a transaction,
// clearing blocked_at and blocked_reason, and recording history.
func (r *TaskRepository) unblockTaskInTx(ctx context.Context, tx *sql.Tx, task *models.Task, unblockedStatus models.TaskStatus) error {
	if unblockedStatus == "" {
		unblockedStatus = defaultTaskUnblockedStatus
	}
	query := `UPDATE tasks SET status = ?, blocked_at = NULL, blocked_reason = NULL WHERE id = ?`
	_, err := tx.ExecContext(ctx, query, unblockedStatus, task.ID)
	if err != nil {
		return fmt.Errorf("failed to unblock task: %w", err)
	}

	notes := "Auto-unblocked: all dependencies satisfied"
	historyQuery := `INSERT INTO entity_history (entity_type, entity_id, from_status, to_status, changed_by, notes, forced, changed_at) VALUES ('task', ?, ?, ?, ?, ?, ?, ?)`
	_, err = tx.ExecContext(ctx, historyQuery, task.ID, task.Status, unblockedStatus, nil, notes, false, dbconn.FormatTime(time.Now()))
	if err != nil {
		return fmt.Errorf("failed to create history record: %w", err)
	}

	return nil
}

func (r *TaskRepository) tryDependencyRecovery(ctx context.Context, tx *sql.Tx, graph *dependencyGraph, dependent *models.Task, policy models.TaskDependencyStatusPolicy, excluded, checked map[string]bool) (bool, error) {
	if excluded[dependent.Key] || checked[dependent.Key] {
		return false, nil
	}
	if !isDependencyHoldStatus(policy.BlockedStatuses, policy.BlockedPhaseConfigured, dependent.Status) ||
		!isDependencyBlocked(dependent) {
		return false, nil
	}

	// Check if ALL dependencies of this task are now terminal
	allSatisfied, err := r.allDependenciesSatisfiedInTx(ctx, tx, dependent, policy.TerminalStatuses)
	if err != nil {
		return false, fmt.Errorf("failed to check dependencies for %s: %w", dependent.Key, err)
	}

	checked[dependent.Key] = true
	if !allSatisfied {
		return false, nil
	}

	wasTerminal := isTerminalTaskStatus(policy.TerminalStatuses, dependent.Status)
	// Unblock the task: set status to todo, clear blocked_at and blocked_reason
	if err := r.unblockTaskInTx(ctx, tx, dependent, policy.UnblockedStatus); err != nil {
		return false, fmt.Errorf("failed to unblock %s: %w", dependent.Key, err)
	}
	dependent.Status = policy.UnblockedStatus
	if dependent.Status == "" {
		dependent.Status = defaultTaskUnblockedStatus
	}
	dependent.BlockedReason = nil
	invalidateRecoveryChecks(graph, dependent, policy.TerminalStatuses, wasTerminal, checked)

	return true, nil
}

// A release can change terminality in a custom workflow. Revisit only the
// previously checked dependents whose prerequisite answer may have changed.
func invalidateRecoveryChecks(graph *dependencyGraph, task *models.Task, terminal []string, before bool, checked map[string]bool) {
	if before == isTerminalTaskStatus(terminal, task.Status) {
		return
	}
	for _, child := range graph.dependents(task) {
		delete(checked, child.Key)
	}
}
