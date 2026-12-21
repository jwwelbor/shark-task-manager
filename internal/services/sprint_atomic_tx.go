package services

import (
	"context"
	"database/sql"
	"fmt"
	"log/slog"
	"sort"
	"strings"

	"github.com/jwwelbor/shark-task-manager/internal/models"
	"github.com/jwwelbor/shark-task-manager/internal/repository/sprint"
	"github.com/jwwelbor/shark-task-manager/internal/utils"
)

// Optional TX-capable repository interfaces keep unit-test mocks compatible
// without growing internal/services/sprint_service_test.go.
type sprintTxAutoCreator interface {
	ListTx(ctx context.Context, tx *sql.Tx, filters *sprint.SprintListFilters) ([]*models.Sprint, error)
	GetNextKeyTx(ctx context.Context, tx *sql.Tx) (string, error)
	CreateTx(ctx context.Context, tx *sql.Tx, s *models.Sprint) error
}

type sprintOrderTxReader interface {
	MaxSprintOrderTx(ctx context.Context, tx *sql.Tx, sprintID int64) (int, error)
}

type addAssignmentTxParams struct {
	input             AddEntityInput
	sprintEntity      *models.Sprint
	entityType        string
	entityID          int64
	assignment        *models.SprintAssignment
	shiftOps          []sprint.RenumberOp
	targetOrder       int
	admissionDecision SprintAdmissionDecision
}

func (s *SprintService) addEntityAssignmentWithShift(ctx context.Context, p addAssignmentTxParams) error {
	needsOverride := p.admissionDecision.State == SprintAdmissionBlocked
	needsShift := len(p.shiftOps) > 0
	if needsOverride && s.db == nil {
		return fmt.Errorf("roadmap override persistence is not configured")
	}
	if s.db != nil && (needsOverride || needsShift) {
		return s.addEntityAssignmentInTx(ctx, p, needsOverride, needsShift)
	}
	if err := s.repo.AddAssignment(ctx, p.assignment); err != nil {
		return fmt.Errorf("failed to add assignment for %q to sprint %s: %w", p.input.EntityKey, p.input.SprintKey, err)
	}
	if needsShift {
		return s.applyShiftOpsTx(ctx, nil, p)
	}
	return nil
}

func (s *SprintService) addEntityAssignmentInTx(ctx context.Context, p addAssignmentTxParams, needsOverride, needsShift bool) error {
	tx, err := s.db.BeginTxContext(ctx)
	if err != nil {
		return fmt.Errorf("begin sprint assignment transaction: %w", err)
	}
	defer tx.Rollback() //nolint:errcheck // intentional: no-op after Commit; rolls back on any error path

	if err := s.repo.AddAssignmentTx(ctx, tx, p.assignment); err != nil {
		return fmt.Errorf("failed to add assignment for %q to sprint %s: %w", p.input.EntityKey, p.input.SprintKey, err)
	}
	if needsOverride {
		override := &models.SprintAdmissionOverride{
			SprintID:    p.sprintEntity.ID,
			EntityType:  p.entityType,
			EntityID:    p.entityID,
			Reason:      strings.TrimSpace(p.input.OverrideReason),
			RequestedBy: "cli",
			ReasonCode:  string(p.admissionDecision.ReasonCode),
		}
		if err := s.repo.CreateAdmissionOverrideTx(ctx, tx, override); err != nil {
			return fmt.Errorf("persist roadmap override for %q: %w", p.input.EntityKey, err)
		}
	}
	if needsShift {
		if err := s.applyShiftOpsTx(ctx, tx, p); err != nil {
			return err
		}
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("commit sprint assignment transaction for %q: %w", p.input.EntityKey, err)
	}
	return nil
}

func (s *SprintService) applyShiftOpsTx(ctx context.Context, tx *sql.Tx, p addAssignmentTxParams) error {
	clearOps := make([]sprint.RenumberOp, 0, len(p.shiftOps))
	for _, op := range p.shiftOps {
		clearOps = append(clearOps, sprint.RenumberOp{AssignmentID: op.AssignmentID, NewPosition: nil})
	}
	finalOps := make([]sprint.RenumberOp, 0, len(p.shiftOps)+1)
	finalOps = append(finalOps, sprint.RenumberOp{AssignmentID: p.assignment.ID, NewPosition: &p.targetOrder})
	finalOps = append(finalOps, p.shiftOps...)

	if err := s.repo.RenumberAssignmentsTx(ctx, tx, p.sprintEntity.ID, clearOps); err != nil {
		return fmt.Errorf("failed to clear sprint_order for insert at position %d in sprint %s: %w",
			*p.input.Position, p.input.SprintKey, err)
	}
	if err := s.repo.RenumberAssignmentsTx(ctx, tx, p.sprintEntity.ID, finalOps); err != nil {
		return fmt.Errorf("failed to shift sprint order for insert at position %d in sprint %s: %w",
			*p.input.Position, p.input.SprintKey, err)
	}
	p.assignment.SprintOrder = &p.targetOrder
	return nil
}

// nextPlanningSprintTx finds the next planning sprint or auto-creates the next
// date-contiguous one inside tx so any later close failure rolls it back.
func (s *SprintService) nextPlanningSprintTx(ctx context.Context, tx *sql.Tx, closed *models.Sprint) (*models.Sprint, error) {
	planningStatus, err := s.statusInPhase("planning", "planning")
	if err != nil {
		return nil, fmt.Errorf("failed to find next planning sprint: %w", err)
	}
	vocab := workflowStatusVocabulary(s.workflowSvc, []string{planningStatus})
	planningSprints, err := s.listSprintsByExactStatusesTx(ctx, tx, vocab)
	if err != nil {
		return nil, fmt.Errorf("failed to find next planning sprint: %w", err)
	}
	if len(planningSprints) > 0 {
		return planningSprints[0], nil
	}
	return s.autoCreateNextSprintTx(ctx, tx, closed)
}

func (s *SprintService) listSprintsByExactStatusesTx(ctx context.Context, tx *sql.Tx, statuses []string) ([]*models.Sprint, error) {
	txRepo, hasTx := s.repo.(sprintTxAutoCreator)
	var result []*models.Sprint
	seen := make(map[int64]bool)
	for _, status := range statuses {
		statusValue := models.SprintStatus(status)
		filters := &sprint.SprintListFilters{Status: &statusValue}
		var (
			candidates []*models.Sprint
			err        error
		)
		if hasTx {
			candidates, err = txRepo.ListTx(ctx, tx, filters)
		} else {
			candidates, err = s.repo.List(ctx, filters)
		}
		if err != nil {
			return nil, err
		}
		result = appendUniqueSprints(result, seen, candidates)
	}
	sort.SliceStable(result, func(i, j int) bool {
		return result[i].CreatedAt.After(result[j].CreatedAt)
	})
	return result, nil
}

func appendUniqueSprints(dst []*models.Sprint, seen map[int64]bool, candidates []*models.Sprint) []*models.Sprint {
	for _, candidate := range candidates {
		if !seen[candidate.ID] {
			seen[candidate.ID] = true
			dst = append(dst, candidate)
		}
	}
	return dst
}

func (s *SprintService) autoCreateNextSprintTx(ctx context.Context, tx *sql.Tx, closed *models.Sprint) (*models.Sprint, error) {
	txRepo, hasTx := s.repo.(sprintTxAutoCreator)
	var (
		nextKey string
		err     error
	)
	if hasTx {
		nextKey, err = txRepo.GetNextKeyTx(ctx, tx)
	} else {
		nextKey, err = s.repo.GetNextKey(ctx)
	}
	if err != nil {
		return nil, fmt.Errorf("failed to generate key for auto-created sprint: %w", err)
	}
	duration := closed.EndDate.Sub(closed.StartDate)
	start := closed.EndDate.AddDate(0, 0, 1)
	next := &models.Sprint{
		Key:       nextKey,
		Name:      "Sprint " + nextKey,
		StartDate: start,
		EndDate:   start.Add(duration),
		Status:    models.SprintStatus(s.workflowSvc.NormalizeStatus(s.workflowSvc.GetInitialStatusString())),
		Slug:      utils.GenerateSlug("Sprint " + nextKey),
	}
	if hasTx {
		err = txRepo.CreateTx(ctx, tx, next)
	} else {
		err = s.repo.Create(ctx, next)
	}
	if err != nil {
		return nil, fmt.Errorf("failed to auto-create next sprint: %w", err)
	}
	return next, nil
}

func (s *SprintService) maxSprintOrderInTx(ctx context.Context, tx *sql.Tx, sprintID int64) (int, error) {
	if txReader, ok := s.repo.(sprintOrderTxReader); ok {
		return txReader.MaxSprintOrderTx(ctx, tx, sprintID)
	}
	return s.repo.MaxSprintOrder(ctx, sprintID)
}

func (s *SprintService) appendCarriedAssignmentsTx(ctx context.Context, tx *sql.Tx, nextSprintID int64, nextSprintKey string, incomplete []*models.SprintAssignment) error {
	if len(incomplete) == 0 {
		return nil
	}
	maxOrder, err := s.maxSprintOrderInTx(ctx, tx, nextSprintID)
	if err != nil {
		return fmt.Errorf("failed to get max sprint_order for receiving sprint %s: %w", nextSprintKey, err)
	}
	sorted := sortCarriedAssignments(incomplete)
	ops := make([]sprint.RenumberOp, 0, len(sorted))
	for k, a := range sorted {
		pos := maxOrder + k + 1
		ops = append(ops, sprint.RenumberOp{AssignmentID: a.ID, NewPosition: &pos})
	}
	if err := s.repo.RenumberAssignmentsTx(ctx, tx, nextSprintID, ops); err != nil {
		return fmt.Errorf("failed to renumber carried-over assignments in sprint %s: %w", nextSprintKey, err)
	}
	return nil
}

func sortCarriedAssignments(assignments []*models.SprintAssignment) []*models.SprintAssignment {
	sorted := make([]*models.SprintAssignment, len(assignments))
	copy(sorted, assignments)
	sort.SliceStable(sorted, func(i, j int) bool {
		return carriedAssignmentBefore(sorted[i], sorted[j])
	})
	return sorted
}

func (s *SprintService) applyDefaultSprintCapacity(ctx context.Context, sprintID int64) {
	if s.cfg == nil || s.cfg.SprintDefaults == nil || len(s.cfg.SprintDefaults.Capacity) == 0 || s.capacityRepo == nil {
		return
	}
	for agentType, points := range s.cfg.SprintDefaults.Capacity {
		// Capacity seeding is non-fatal so sprint creation still succeeds if a default row fails.
		if err := s.capacityRepo.SetCapacity(ctx, &models.SprintCapacity{
			SprintID:       sprintID,
			AgentType:      agentType,
			CapacityPoints: points,
		}); err != nil {
			slog.Warn("failed to seed default sprint capacity", "sprint_id", sprintID, "agent_type", agentType, "error", err)
		}
	}
}

func carriedAssignmentBefore(a, b *models.SprintAssignment) bool {
	if cmp, ok := compareOptionalIntAscNullsLast(a.SprintOrder, b.SprintOrder); ok {
		return cmp < 0
	}
	if !a.AssignedAt.Equal(b.AssignedAt) {
		return a.AssignedAt.Before(b.AssignedAt)
	}
	return a.ID < b.ID
}
