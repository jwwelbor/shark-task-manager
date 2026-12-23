package services

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"time"

	"github.com/jwwelbor/shark-task-manager/internal/models"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/trace"
)

// ArchiveSprint transitions a sprint to completed status.
// This marks the sprint as done and archives it from active consideration.
//
// Parameters:
//   - ctx: context for cancellation and timeout
//   - key: sprint key
//
// Returns:
//   - *models.Sprint: the updated sprint with new status
//   - error: validation errors or repository errors
//
// Validation:
//   - Current sprint status must allow transition to "completed"
func (s *SprintService) ArchiveSprint(ctx context.Context, key string) (*models.Sprint, error) {
	ctx, span := s.getTracer().Start(ctx, "SprintService.ArchiveSprint",
		trace.WithAttributes(attribute.String("sprint.key", key)),
	)
	defer span.End()

	// Get sprint
	sprint, err := s.GetSprint(ctx, key)
	if err != nil {
		return nil, recordSpanError(span, fmt.Errorf("failed to archive sprint %s: %w", key, err))
	}

	// Validate workflow transition. Use the designated archive terminal so
	// custom workflows with renamed statuses work without code changes.
	archivedStatus, err := s.terminalSprintStatus()
	if err != nil {
		return nil, recordSpanError(span, fmt.Errorf("cannot archive sprint %s: %w", key, err))
	}
	if err := s.workflowSvc.ValidateTransition(string(sprint.Status), archivedStatus); err != nil {
		return nil, recordSpanError(span, fmt.Errorf("cannot archive sprint %s in status %s: %w", key, sprint.Status, err))
	}

	// Update status
	if err := s.repo.UpdateStatus(ctx, sprint.ID, models.SprintStatus(archivedStatus)); err != nil {
		return nil, recordSpanError(span, fmt.Errorf("failed to archive sprint %s: %w", key, err))
	}

	// Reload and return updated sprint
	updated, err := s.GetSprint(ctx, key)
	if err != nil {
		return nil, recordSpanError(span, fmt.Errorf("failed to reload sprint %s after archiving: %w", key, err))
	}

	slog.Info("sprint transitioned", "key", key, "from", sprint.Status, "to", updated.Status)
	return updated, nil
}

// ---------------------------------------------------------------------------
// BulkAddToSprint — T-E19-F03-008
// ---------------------------------------------------------------------------

// BulkAddInput specifies what to bulk-assign to a sprint.
//
// Exactly one of FeatureKey or EntityTypes should be provided:
//   - FeatureKey: bulk-assign tasks from the named feature (e.g., "E07-F34").
//   - EntityTypes: bulk-assign all open entities of the given types (e.g., ["bug", "tech_debt"]).
//
// If both are provided, FeatureKey takes precedence. If neither is provided,
// all unassigned entities of all types are bulk-assigned.

// CarryoverMode controls what happens to incomplete assignments when a sprint is closed.
type CarryoverMode string

const (
	// CarryoverNext moves incomplete entities to the next planning sprint.
	// If no planning sprint exists, a new one is auto-created.
	CarryoverNext CarryoverMode = "next"

	// CarryoverBacklog soft-deletes incomplete assignments (sets removed_at),
	// returning entities to the unassigned backlog.
	CarryoverBacklog CarryoverMode = "backlog"
)

// SprintCloseResult summarizes what happened during CloseSprintWithCarryover.
type SprintCloseResult struct {
	// Sprint is the closed sprint (reloaded after status update).
	Sprint *models.Sprint
	// CompletedCount is the number of entities in terminal status at close time.
	CompletedCount int
	// CarriedOverCount is the number of incomplete entities moved to the next sprint (carryover=next).
	CarriedOverCount int
	// DroppedCount is the number of incomplete entities soft-deleted (carryover=backlog).
	DroppedCount int
	// NextSprintKey is the key of the sprint that received carryover entities. Empty when carryover=backlog.
	NextSprintKey string
	// CarryoverPreserved indicates whether the relative sprint_order of carried-over items was
	// preserved in the receiving sprint. True for CarryoverNext (items appended at M+1..M+K),
	// false for CarryoverBacklog (sprint_order cleared).
	CarryoverPreserved bool
}

type SubmitSprintGoalReviewInput struct {
	SprintKey    string
	Goal         string
	BeforeResult string
	AfterResult  string
	Reviewer     string
	Outcome      models.SprintGoalReviewOutcome
}

func validateGoalReviewInput(input SubmitSprintGoalReviewInput) error {
	for _, field := range []string{input.Goal, input.BeforeResult, input.AfterResult, input.Reviewer} {
		if strings.TrimSpace(field) == "" {
			return errors.New("sprint goal review requires goal, before result, after result, and reviewer")
		}
	}
	if input.Outcome != models.SprintGoalReviewAccepted && input.Outcome != models.SprintGoalReviewRejected {
		return errors.New("sprint goal review outcome must be accepted or rejected")
	}
	return nil
}

// SubmitSprintGoalReview persists the explicit, reviewer-attributed evidence
// that a later close attempt consults. It never changes sprint status.
func (s *SprintService) SubmitSprintGoalReview(ctx context.Context, input SubmitSprintGoalReviewInput) (*models.SprintGoalReview, error) {
	sprintEntity, err := s.GetSprint(ctx, input.SprintKey)
	if err != nil {
		return nil, fmt.Errorf("resolve sprint goal review: %w", err)
	}
	if err := validateGoalReviewInput(input); err != nil {
		return nil, err
	}
	if s.db == nil {
		return nil, errors.New("sprint goal review persistence is not configured")
	}
	tx, err := s.db.BeginTxContext(ctx)
	if err != nil {
		return nil, fmt.Errorf("begin sprint goal review transaction: %w", err)
	}
	defer func() { _ = tx.Rollback() }()
	review := &models.SprintGoalReview{SprintID: sprintEntity.ID, Goal: strings.TrimSpace(input.Goal), BeforeResult: strings.TrimSpace(input.BeforeResult), AfterResult: strings.TrimSpace(input.AfterResult), Reviewer: strings.TrimSpace(input.Reviewer), Outcome: input.Outcome}
	if err := s.repo.CreateGoalReviewTx(ctx, tx, review); err != nil {
		return nil, err
	}
	if err := tx.Commit(); err != nil {
		return nil, fmt.Errorf("commit sprint goal review: %w", err)
	}
	return review, nil
}

// CloseSprintWithCarryover atomically closes a sprint and handles incomplete entity assignments.
//
// Steps:
//  1. Validates sprint is in "active" status (TC-C12).
//  2. Resolves carryover mode: uses config default when carryoverMode == "" (TC-C09, TC-C10).
//  3. Fetches active assignments and backlog statuses, then classifies incomplete work per entity workflow.
//  4. Begins a database transaction.
//  5. Based on carryoverMode:
//     a. "next": finds or auto-creates the next planning sprint; calls ReassignToSprintTx.
//     b. "backlog": calls DropAssignmentsTx on incomplete entities.
//  6. Advances sprint status to "completed" via UpdateStatusTx (inside transaction).
//  7. Inserts a sprint_completions row via CreateCompletionTx (inside transaction).
//  8. Commits. Any failure causes a full rollback via defer tx.Rollback() (TC-C11).
func (s *SprintService) CloseSprintWithCarryover(ctx context.Context, sprintKey string, carryoverMode CarryoverMode) (*SprintCloseResult, error) {
	sprintEntity, err := s.validateClosableSprint(ctx, sprintKey)
	if err != nil {
		return nil, err
	}
	resolvedMode := carryoverMode
	if resolvedMode == "" {
		resolvedMode = s.resolveCarryoverMode()
	}
	totalCount, incomplete, err := s.classifyCloseAssignments(ctx, sprintEntity.ID, sprintKey)
	if err != nil {
		return nil, err
	}
	completedCount := max(0, totalCount-len(incomplete))
	if s.db == nil {
		return nil, fmt.Errorf("cannot close sprint %s: database connection not available for transaction", sprintKey)
	}
	outcome, err := s.executeCloseCarryoverTx(ctx, sprintEntity, resolvedMode, totalCount, completedCount, incomplete)
	if err != nil {
		return nil, err
	}
	closedSprint, err := s.GetSprint(ctx, sprintKey)
	if err != nil {
		return nil, fmt.Errorf("failed to reload sprint %s after close: %w", sprintKey, err)
	}
	outcome.Sprint = closedSprint
	outcome.CompletedCount = completedCount
	return outcome, nil
}

func (s *SprintService) validateClosableSprint(ctx context.Context, sprintKey string) (*models.Sprint, error) {
	sprintEntity, err := s.GetSprint(ctx, sprintKey)
	if err != nil {
		return nil, fmt.Errorf("failed to close sprint %s: %w", sprintKey, err)
	}
	activeStatus, err := s.executionPhaseStatus()
	if err != nil {
		return nil, fmt.Errorf("cannot close sprint %s: %w", sprintKey, err)
	}
	if !workflowStatusMatchesAny(s.workflowSvc, string(sprintEntity.Status), []string{activeStatus}) {
		return nil, fmt.Errorf("cannot close sprint %s: current status is %q, must be %q", sprintKey, sprintEntity.Status, activeStatus)
	}
	return sprintEntity, nil
}

func (s *SprintService) classifyCloseAssignments(ctx context.Context, sprintID int64, sprintKey string) (int, []*models.SprintAssignment, error) {
	allAssignments, err := s.repo.ListAssignments(ctx, sprintID, nil)
	if err != nil {
		return 0, nil, fmt.Errorf("failed to list assignments for sprint %s: %w", sprintKey, err)
	}
	backlogItems, err := s.repo.ListBacklog(ctx, sprintID, nil, false)
	if err != nil {
		return 0, nil, fmt.Errorf("failed to list assignment statuses for sprint %s: %w", sprintKey, err)
	}
	idx := newSprintEntityWorkflowIndex(s.workflowSvc)
	incompleteByID := make(map[int64]bool, len(allAssignments))
	for _, a := range allAssignments {
		incompleteByID[a.ID] = true
	}
	for _, item := range backlogItems {
		if idx.isTerminal(item.EntityType, item.Status) {
			delete(incompleteByID, item.AssignmentID)
		}
	}
	incomplete := make([]*models.SprintAssignment, 0, len(incompleteByID))
	for _, a := range allAssignments {
		if incompleteByID[a.ID] {
			incomplete = append(incomplete, a)
		}
	}
	return len(allAssignments), incomplete, nil
}

func (s *SprintService) executeCloseCarryoverTx(ctx context.Context, sprintEntity *models.Sprint, mode CarryoverMode, totalCount, completedCount int, incomplete []*models.SprintAssignment) (*SprintCloseResult, error) {
	tx, err := s.db.BeginTxContext(ctx)
	if err != nil {
		return nil, fmt.Errorf("failed to begin transaction for sprint close %s: %w", sprintEntity.Key, err)
	}
	defer func() { _ = tx.Rollback() }()
	review, reviewErr := s.repo.GetLatestGoalReviewTx(ctx, tx, sprintEntity.ID)
	if reviewErr != nil {
		return nil, fmt.Errorf("cannot close sprint %s: accepted sprint goal review is required: %w", sprintEntity.Key, reviewErr)
	}
	if review.Outcome != models.SprintGoalReviewAccepted {
		return nil, fmt.Errorf("cannot close sprint %s: latest sprint goal review is %q, must be accepted", sprintEntity.Key, review.Outcome)
	}
	result, nextSprintID, err := s.applyCarryoverModeTx(ctx, tx, sprintEntity, mode, incomplete)
	if err != nil {
		return nil, err
	}
	if err := s.recordSprintCloseTx(ctx, tx, sprintEntity, totalCount, completedCount, result.CarriedOverCount, result.DroppedCount, mode, nextSprintID); err != nil {
		return nil, err
	}
	if err := tx.Commit(); err != nil {
		return nil, fmt.Errorf("failed to commit sprint close transaction for %s: %w", sprintEntity.Key, err)
	}
	return result, nil
}

func (s *SprintService) applyCarryoverModeTx(ctx context.Context, tx *sql.Tx, sprintEntity *models.Sprint, mode CarryoverMode, incomplete []*models.SprintAssignment) (*SprintCloseResult, *int64, error) {
	incompleteIDs := make([]int64, 0, len(incomplete))
	for _, a := range incomplete {
		incompleteIDs = append(incompleteIDs, a.ID)
	}
	switch mode {
	case CarryoverNext:
		nextSprint, err := s.nextPlanningSprintTx(ctx, tx, sprintEntity)
		if err != nil {
			return nil, nil, err
		}
		id := nextSprint.ID
		if err := s.repo.ReassignToSprintTx(ctx, tx, incompleteIDs, nextSprint.ID); err != nil {
			return nil, nil, fmt.Errorf("failed to reassign incomplete assignments to sprint %s: %w", nextSprint.Key, err)
		}
		if err := s.appendCarriedAssignmentsTx(ctx, tx, nextSprint.ID, nextSprint.Key, incomplete); err != nil {
			return nil, nil, err
		}
		return &SprintCloseResult{CarriedOverCount: len(incompleteIDs), NextSprintKey: nextSprint.Key, CarryoverPreserved: true}, &id, nil
	case CarryoverBacklog:
		if err := s.repo.DropAssignmentsTx(ctx, tx, incompleteIDs); err != nil {
			return nil, nil, fmt.Errorf("failed to drop incomplete assignments for sprint %s: %w", sprintEntity.Key, err)
		}
		return &SprintCloseResult{DroppedCount: len(incompleteIDs)}, nil, nil
	default:
		return nil, nil, fmt.Errorf("unsupported carryover mode %q: must be %q or %q", mode, CarryoverNext, CarryoverBacklog)
	}
}

// recordSprintCloseTx performs the terminal status write and completion
// insert as one transaction-owned operation (TC-C08 and TC-C11).
func (s *SprintService) recordSprintCloseTx(ctx context.Context, tx *sql.Tx, sprintEntity *models.Sprint, totalCount, completedCount, carriedOverCount, droppedCount int, mode CarryoverMode, nextSprintID *int64) error {
	completedStatus, err := s.completedSprintStatus()
	if err != nil {
		return fmt.Errorf("failed to close sprint %s: %w", sprintEntity.Key, err)
	}
	if err := s.repo.UpdateStatusTx(ctx, tx, sprintEntity.ID, models.SprintStatus(completedStatus)); err != nil {
		return fmt.Errorf("failed to update sprint %s status in transaction: %w", sprintEntity.Key, err)
	}
	completion := &models.SprintCompletion{
		SprintID:             sprintEntity.ID,
		CompletedAt:          time.Now().UTC(),
		PlannedEntityCount:   totalCount,
		CompletedEntityCount: completedCount,
		CarriedOverCount:     carriedOverCount,
		DroppedCount:         droppedCount,
		CarryoverMode:        string(mode),
		NextSprintID:         nextSprintID,
	}
	if err := s.repo.CreateCompletionTx(ctx, tx, completion); err != nil {
		return fmt.Errorf("failed to create sprint_completions record for %s: %w", sprintEntity.Key, err)
	}
	return nil
}

// resolveCarryoverMode returns the effective CarryoverMode from config,
// defaulting to CarryoverNext when the config key is absent (TC-C10).
func (s *SprintService) resolveCarryoverMode() CarryoverMode {
	if s.cfg != nil && s.cfg.SprintDefaults != nil && s.cfg.SprintDefaults.CarryoverBehavior != "" {
		return CarryoverMode(s.cfg.SprintDefaults.CarryoverBehavior)
	}
	return CarryoverNext
}
