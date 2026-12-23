package services

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"log/slog"
	"strings"

	"github.com/jwwelbor/shark-task-manager/internal/models"
	"github.com/jwwelbor/shark-task-manager/internal/repository/sprint"
	"github.com/jwwelbor/shark-task-manager/internal/workflow"
)

// CountNullSprintOrder returns the number of active assignments in the sprint with
// sprint_order = NULL. Called by runSprintStart after a successful start to surface
// the soft warning required by REQ-F-009. Non-fatal: callers should log or warn on
// error rather than blocking the operation.
func (s *SprintService) CountNullSprintOrder(ctx context.Context, sprintKey string) (int, error) {
	sprintEntity, err := s.GetSprint(ctx, sprintKey)
	if err != nil {
		return 0, fmt.Errorf("CountNullSprintOrder: failed to resolve sprint %q: %w", sprintKey, err)
	}
	n, err := s.repo.CountNullSprintOrder(ctx, sprintEntity.ID)
	if err != nil {
		return 0, fmt.Errorf("CountNullSprintOrder: failed to count for sprint %q: %w", sprintKey, err)
	}
	return n, nil
}

// ReorderAssignment moves an entity's sprint assignment to the specified position
// within the sprint's ordered pull queue, then densely renumbers all ordered items.
//
// The moved assignment and the abbreviated top-N list (N=8) are returned.
// The operation runs inside a single transaction — either all renumbers succeed or
// none are committed (TD-9: service-owned transaction).
//
// Validation:
//   - Sprint must be in "planning" or "active" status (not "completed" or "archived").
//   - Entity must be assigned to the sprint (AC-T3).
//   - Exactly one of target.Position, target.Top, or target.Bottom must be set.
//   - target.Position must be in range [1, orderedCount+1].
//
// AC-T4: entity-level repo methods (TaskService.Update etc.) are NOT called.
func (s *SprintService) ReorderAssignment(
	ctx context.Context,
	sprintKey, entityKey string,
	target ReorderTarget,
) (*models.SprintAssignment, []*models.SprintAssignment, error) {
	sprintEntity, assignment, err := s.resolveReorderTargetAssignment(ctx, sprintKey, entityKey)
	if err != nil {
		return nil, nil, err
	}
	orderedAll, err := s.repo.ListOrderedAssignments(ctx, sprintEntity.ID)
	if err != nil {
		return nil, nil, fmt.Errorf("cannot reorder: failed to list ordered assignments: %w", err)
	}
	newPosition, err := resolveReorderPosition(orderedAll, assignment.ID, target)
	if err != nil {
		return nil, nil, err
	}
	siblings := orderedWithoutTarget(orderedAll, assignment.ID)
	siblingOps := buildRenumberOps(siblings, newPosition)
	clearOps := buildReorderClearOps(assignment.ID, siblingOps)
	finalOps := make([]sprint.RenumberOp, 0, len(siblingOps)+1)
	finalOps = append(finalOps, sprint.RenumberOp{AssignmentID: assignment.ID, NewPosition: &newPosition})
	finalOps = append(finalOps, siblingOps...)
	if err := s.applyReorderOps(ctx, sprintEntity.ID, clearOps, finalOps); err != nil {
		return nil, nil, err
	}
	assignment.SprintOrder = &newPosition
	slog.Debug("sprint.reorder", "sprint_id", sprintKey, "entity", entityKey, "new_pos", newPosition, "renumbered", len(siblingOps))
	updatedOrdered, err := s.repo.ListOrderedAssignments(ctx, sprintEntity.ID)
	if err != nil {
		// Non-fatal: return the moved assignment without top-N.
		updatedOrdered = nil
	}
	return assignment, s.nameAssignments(ctx, sprintEntity.ID, topNAssignments(updatedOrdered, 8)), nil
}

func (s *SprintService) resolveReorderTargetAssignment(ctx context.Context, sprintKey, entityKey string) (*models.Sprint, *models.SprintAssignment, error) {
	sprintEntity, err := s.repo.GetByKey(ctx, sprintKey)
	if err != nil {
		return nil, nil, fmt.Errorf("cannot reorder: failed to resolve sprint %q: %w", sprintKey, err)
	}
	if !s.sprintAcceptsAssignments(string(sprintEntity.Status)) {
		return nil, nil, fmt.Errorf("cannot reorder: sprint %q is in status %q; only sprints in %s status can be reordered",
			sprintKey, sprintEntity.Status, strings.Join(s.assignableSprintStatuses(), " or "))
	}
	entityType, entityID, err := resolveEntityTypeAndID(ctx, s.repo, entityKey)
	if err != nil {
		return nil, nil, fmt.Errorf("cannot reorder: %w", err)
	}
	assignment, err := s.repo.GetActiveAssignment(ctx, entityType, entityID)
	if err != nil {
		return nil, nil, fmt.Errorf("cannot reorder: failed to look up assignment for %q: %w", entityKey, err)
	}
	if assignment == nil || assignment.SprintID != sprintEntity.ID {
		return nil, nil, fmt.Errorf("entity %q is not assigned to sprint %s", entityKey, sprintKey)
	}
	return sprintEntity, assignment, nil
}

func resolveReorderPosition(orderedAll []*models.SprintAssignment, assignmentID int64, target ReorderTarget) (int, error) {
	switch {
	case target.Top:
		return 1, nil
	case target.Bottom:
		return len(orderedWithoutTarget(orderedAll, assignmentID)) + 1, nil
	case target.Position != nil:
		newPosition := *target.Position
		if newPosition < 1 {
			return 0, fmt.Errorf("cannot reorder: position must be >= 1, got %d", newPosition)
		}
		maxPos := len(orderedWithoutTarget(orderedAll, assignmentID)) + 1
		if newPosition > maxPos {
			return 0, fmt.Errorf("cannot reorder: position %d is out of range (sprint has %d ordered items, valid range: 1..%d)",
				newPosition, len(orderedAll), maxPos)
		}
		return newPosition, nil
	default:
		return 0, fmt.Errorf("cannot reorder: one of Position, Top, or Bottom must be set in ReorderTarget")
	}
}

func (s *SprintService) applyReorderOps(ctx context.Context, sprintID int64, clearOps, finalOps []sprint.RenumberOp) error {
	apply := func(tx *sql.Tx) error {
		if err := s.repo.RenumberAssignmentsTx(ctx, tx, sprintID, clearOps); err != nil {
			return fmt.Errorf("cannot reorder: clear failed: %w", err)
		}
		if err := s.repo.RenumberAssignmentsTx(ctx, tx, sprintID, finalOps); err != nil {
			return fmt.Errorf("cannot reorder: renumber failed: %w", err)
		}
		return nil
	}
	if s.db == nil {
		return apply(nil)
	}
	tx, txErr := s.db.BeginTxContext(ctx)
	if txErr != nil {
		return fmt.Errorf("cannot reorder: failed to begin transaction: %w", txErr)
	}
	defer func() { _ = tx.Rollback() }() // intentional: no-op after Commit; rolls back on any error path
	if err := apply(tx); err != nil {
		return err
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("cannot reorder: commit failed: %w", err)
	}
	return nil
}

// orderedWithoutTarget returns the ordered assignments slice with the target assignment
// removed. The input is NOT modified (a new slice is allocated).
func orderedWithoutTarget(ordered []*models.SprintAssignment, targetID int64) []*models.SprintAssignment {
	out := make([]*models.SprintAssignment, 0, len(ordered))
	for _, a := range ordered {
		if a.ID != targetID {
			out = append(out, a)
		}
	}
	return out
}

// buildReorderClearOps returns ops that set sprint_order=NULL for the target
// assignment plus every sibling in renumberOps. Used as a pre-pass so the
// subsequent renumber UPDATE never transiently violates
// idx_sprint_assignments_order_unique.
func buildReorderClearOps(targetID int64, renumberOps []sprint.RenumberOp) []sprint.RenumberOp {
	clear := make([]sprint.RenumberOp, 0, len(renumberOps)+1)
	clear = append(clear, sprint.RenumberOp{AssignmentID: targetID, NewPosition: nil})
	for _, op := range renumberOps {
		clear = append(clear, sprint.RenumberOp{AssignmentID: op.AssignmentID, NewPosition: nil})
	}
	return clear
}

// buildRenumberOps builds a []RenumberOp for sibling assignments around a new position.
// siblings are already ordered by sprint_order (all ordered items excluding the target).
// The slot at newPosition is reserved for the target; siblings fill 1..newPosition-1
// and newPosition+1..len(siblings)+1 densely.
func buildRenumberOps(siblings []*models.SprintAssignment, newPosition int) []sprint.RenumberOp {
	ops := make([]sprint.RenumberOp, 0, len(siblings))
	pos := 1
	for _, sib := range siblings {
		if pos == newPosition {
			pos++ // skip the slot reserved for the target (exactly once)
		}
		p := pos
		ops = append(ops, sprint.RenumberOp{AssignmentID: sib.ID, NewPosition: &p})
		pos++
	}
	return ops
}

// topNAssignments returns the first n assignments from the ordered slice, or all if len < n.
func topNAssignments(ordered []*models.SprintAssignment, n int) []*models.SprintAssignment {
	if n > len(ordered) {
		n = len(ordered)
	}
	return ordered[:n]
}

// buildAssignedKeys builds the uppercased set of this sprint's assignment
// keys, shared by computeExternalDependencyTerminalStatus and
// computeReadinessFromData so it is computed exactly once per readiness
// calculation instead of twice.
func buildAssignedKeys(assignments []sprint.AssignmentWithSize) map[string]bool {
	assignedKeys := make(map[string]bool, len(assignments))
	for _, a := range assignments {
		assignedKeys[strings.ToUpper(a.Key)] = true
	}
	return assignedKeys
}

// parseAssignmentDependsOn parses a single assignment's depends_on JSON
// field, sharing the guard/parse logic that computeDependencySatisfactionFactor
// and computeExternalDependencyTerminalStatus both need (TD-153).
//
// ok is false when the assignment has no dependencies to consider (a
// non-task entity, or an empty/"[]"/"null" field) — callers should skip it
// without treating it as a parse failure. When ok is true and err is non-nil,
// the field was present but not valid JSON; callers decide how to report
// that themselves — computeDependencySatisfactionFactor counts it as
// malformed, while computeExternalDependencyTerminalStatus skips it silently
// since malformed JSON is surfaced only once, by
// computeDependencySatisfactionFactor.
func parseAssignmentDependsOn(a sprint.AssignmentWithSize) (deps []string, ok bool, err error) {
	if a.EntityType != "task" || a.DependsOn == "" || a.DependsOn == "[]" || a.DependsOn == "null" {
		return nil, false, nil
	}
	if err := json.Unmarshal([]byte(a.DependsOn), &deps); err != nil {
		return nil, true, err
	}
	return deps, true, nil
}

// computeExternalDependencyTerminalStatus batch-looks-up task dependencies
// that are referenced by this sprint's assignments but are NOT themselves
// assigned to this sprint (e.g. a prerequisite completed in an earlier
// sprint). It returns the set of such dependency keys (uppercased) whose
// task status is terminal AND successful per workflow.Service — i.e.
// dependencies that should count as satisfied even though they are not in
// the current sprint. A status that is terminal but not successful (e.g.
// "cancelled") is deliberately excluded: the workflow's ExcludeFromProgress
// flag on the status metadata (not a hardcoded status name) is used to tell
// abandoned terminal work apart from completed terminal work.
//
// A dependency key that cannot be resolved to an existing task (a typo) is
// simply absent from the returned map, which preserves the existing
// "unsatisfied by default" safety behavior. A failure of the batch lookup
// itself (e.g. a transient DB error) is NOT swallowed: it is returned to the
// caller so it can be surfaced instead of silently degrading every task's
// Factor 2 score to "unsatisfied" (Rule 12 — fail loud).
//
// The lookup is chunked into batches of externalDepBatchSize keys to stay
// under SQLite's default bound-parameter limit (SQLITE_MAX_VARIABLE_NUMBER,
// typically 999), so a large sprint with many distinct external dependency
// keys cannot exceed it.
//
// Requires s.externalTaskRepo (injected via SetExternalTaskLookupRepo); when
// nil the lookup is skipped and an empty map is returned, matching pre-B058 behavior.
func (s *SprintService) computeExternalDependencyTerminalStatus(
	ctx context.Context,
	assignments []sprint.AssignmentWithSize,
	assignedKeys map[string]bool,
) (map[string]bool, error) {
	extDepTerminal := make(map[string]bool)
	if s.externalTaskRepo == nil {
		return extDepTerminal, nil
	}
	externalDeps := collectExternalDepKeys(assignments, assignedKeys)
	if len(externalDeps) == 0 {
		return extDepTerminal, nil
	}
	tasks, err := s.batchLookupExternalTasks(ctx, externalDeps)
	if err != nil {
		return nil, err
	}
	taskLevelWf := s.workflowSvc.ForLevel(workflow.LevelTask)
	for depKey, task := range tasks {
		if task != nil && taskLevelWf.IsTerminalStatus(string(task.Status)) && !taskLevelWf.GetStatusMetadata(string(task.Status)).ExcludeFromProgress {
			extDepTerminal[strings.ToUpper(depKey)] = true
		}
	}
	return extDepTerminal, nil
}

func collectExternalDepKeys(assignments []sprint.AssignmentWithSize, assignedKeys map[string]bool) []string {
	var externalDeps []string
	seen := make(map[string]bool)
	for _, a := range assignments {
		deps, ok, err := parseAssignmentDependsOn(a)
		if !ok || err != nil {
			continue
		}
		for _, dep := range deps {
			depUpper := strings.ToUpper(dep)
			if !assignedKeys[depUpper] && !seen[depUpper] {
				seen[depUpper] = true
				externalDeps = append(externalDeps, depUpper)
			}
		}
	}
	return externalDeps
}

func (s *SprintService) batchLookupExternalTasks(ctx context.Context, keys []string) (map[string]*models.Task, error) {
	tasks := make(map[string]*models.Task, len(keys))
	for i := 0; i < len(keys); i += externalDepBatchSize {
		end := min(i+externalDepBatchSize, len(keys))
		batch, err := s.externalTaskRepo.GetByKeys(ctx, keys[i:end])
		if err != nil {
			return nil, fmt.Errorf("failed to batch-lookup external dependency tasks (keys %d-%d of %d): %w", i, end-1, len(keys), err)
		}
		for k, v := range batch {
			tasks[k] = v
		}
	}
	return tasks, nil
}

// externalDepBatchSize is the maximum number of keys per GetByKeys batch in
// computeExternalDependencyTerminalStatus. SQLite's default
// SQLITE_MAX_VARIABLE_NUMBER is 999; this stays comfortably under that limit
// so a sprint with many distinct external dependency keys cannot exceed it.
const externalDepBatchSize = 500
