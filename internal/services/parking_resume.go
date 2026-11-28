package services

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"

	"github.com/jwwelbor/shark-task-manager/internal/models"
	"github.com/jwwelbor/shark-task-manager/internal/workflow"
)

// ErrParkingResumeUnresolved reports that history does not name the step a
// parked entity should resume.
var ErrParkingResumeUnresolved = errors.New("resume target unresolved")

// FirstTransitionTarget returns the default of a non-parking step. It returns
// an error when info is nil or lists no transition.
func FirstTransitionTarget(info *NextStatusInfo) (string, error) {
	if info == nil {
		return "", errors.New("no next-status info")
	}
	if len(info.AvailableTransitions) == 0 {
		return "", fmt.Errorf("no transitions available from status %q", info.CurrentStatus)
	}
	return info.AvailableTransitions[0].TargetStatus, nil //shark:ordered pass-first contract, see uniqueSortedOutcomeTargets
}

// ParkingResumeService chooses the default target of a plain advance. A parking
// step has no static default: its resume target is computed from the entity's
// status history, which is the only source of truth.
type ParkingResumeService struct {
	workflowSvc *workflow.Service
	registry    *EntityRegistry
	history     EntityHistoryQuerier
}

// NewParkingResumeService creates a ParkingResumeService. workflowSvc and
// registry are required. Without a history reader a parked entity cannot be
// resolved.
func NewParkingResumeService(workflowSvc *workflow.Service, registry *EntityRegistry, history EntityHistoryQuerier) *ParkingResumeService {
	// Typed comparisons: a nil pointer passes requireNonNil's interface check.
	if workflowSvc == nil {
		panic("ParkingResumeService requires a non-nil workflow.Service")
	}
	if registry == nil {
		panic("ParkingResumeService requires a non-nil EntityRegistry")
	}
	return &ParkingResumeService{workflowSvc: workflowSvc, registry: registry, history: history}
}

// DefaultAdvanceTarget returns the target of a plain advance. From a parking
// step it is the step the entity was parked from; otherwise it is the first
// listed transition and nothing is read. Every failure returns an empty target.
func (s *ParkingResumeService) DefaultAdvanceTarget(ctx context.Context, info *NextStatusInfo) (string, error) {
	if info == nil {
		return FirstTransitionTarget(info)
	}
	if info.EntityType == "" {
		return "", unresolvedResume(info, errors.New("no entity type"))
	}
	levelWorkflow := s.workflowSvc.ForLevel(string(info.EntityType))
	if !levelWorkflow.IsParkingStatus(info.CurrentStatus) {
		return FirstTransitionTarget(info)
	}
	rows, err := s.newestFirstHistory(ctx, info)
	if err != nil {
		return "", unresolvedResume(info, err)
	}
	origin, err := parkedFrom(levelWorkflow, info.CurrentStatus, rows)
	if err != nil {
		return "", unresolvedResume(info, err)
	}
	return origin, nil
}

// unresolvedResume names the entity, the parking status, the cause and the way
// out.
func unresolvedResume(info *NextStatusInfo, cause error) error {
	return fmt.Errorf("%w: cannot resume %s %s from parking status %q: %w. "+
		"Run `shark status history %s` to inspect its history, then `shark status set %s <status> --reason \"<why>\"`. "+
		"Add `--force` if that command is rejected",
		ErrParkingResumeUnresolved, info.EntityType, info.EntityKey, info.CurrentStatus, cause,
		info.EntityKey, info.EntityKey)
}

// newestFirstHistory loads the entity's history ordered by insertion. The id is
// used because changed_at is a writer's wall clock and several machines can
// share one database.
func (s *ParkingResumeService) newestFirstHistory(ctx context.Context, info *NextStatusInfo) ([]*models.EntityHistory, error) {
	if info.EntityKey == "" {
		return nil, errors.New("no entity key")
	}
	if s.history == nil {
		return nil, errors.New("no history reader")
	}
	repo, err := s.registry.GetRepository(info.EntityType)
	if err != nil {
		return nil, err
	}
	entity, err := repo.GetByKey(ctx, info.EntityKey)
	if err != nil {
		return nil, fmt.Errorf("read entity: %w", err)
	}
	if entity == nil {
		return nil, errors.New("entity not found")
	}
	return newestFirstRows(ctx, s.history, info.EntityType, entity.GetID())
}

// newestFirstRows reads an entity's history, newest insertion first.
func newestFirstRows(ctx context.Context, reader EntityHistoryQuerier, entityType models.EntityType, entityID int64) ([]*models.EntityHistory, error) {
	rows, err := reader.ListByEntity(ctx, entityType, entityID)
	if err != nil {
		return nil, fmt.Errorf("read history: %w", err)
	}
	sorted := slices.Clone(rows)
	slices.SortFunc(sorted, func(a, b *models.EntityHistory) int { return int(b.ID - a.ID) })
	return sorted, nil
}

// parkedFrom walks newest-first history back from the current parking status,
// past chained parks, to the most recent non-parking from_status.
func parkedFrom(wf *workflow.Service, current string, rows []*models.EntityHistory) (string, error) {
	current = wf.NormalizeStatus(current)
	expected := current
	for _, row := range rows {
		if to := wf.NormalizeStatus(row.ToStatus); !strings.EqualFold(to, expected) {
			return "", fmt.Errorf("history does not match the entity: record %d moves to %q, expected %q", row.ID, to, expected)
		}
		if row.FromStatus == nil || *row.FromStatus == "" {
			return "", fmt.Errorf("history record %d has no previous status", row.ID)
		}
		from := wf.NormalizeStatus(*row.FromStatus)
		if wf.IsParkingStatus(from) {
			expected = from
			continue
		}
		if !wf.IsValidTransition(current, from) {
			return "", fmt.Errorf("parked-from status %q cannot be resumed", from)
		}
		return from, nil
	}
	return "", errors.New("history holds no earlier step to resume")
}
