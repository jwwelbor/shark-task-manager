package services

// A parking step grants no exit that the step the entity was parked from lacks.

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/jwwelbor/shark-task-manager/internal/config"
	"github.com/jwwelbor/shark-task-manager/internal/gateresult"
	"github.com/jwwelbor/shark-task-manager/internal/models"
)

// ErrParkingExitNotAllowed reports an unforced exit from a parking step to a
// status the parked-from step cannot reach.
var ErrParkingExitNotAllowed = errors.New("parking exit not allowed")

// evidenceSource returns the status whose evidence gates an unforced transition
// must pass, with the options those gates evaluate. For a parking exit on a
// gated workflow that status is the parked-from step, and no admission counts
// because none is issued for a parking step. An empty status means no gate
// applies: the entity resumes the parked-from step. Review rework follows its
// configured route.
func (s *EntityService) evidenceSource(ctx context.Context, entityType models.EntityType, key string, entity models.Entity, fromStatus, targetStatus string, opts TransitionOptions) (string, TransitionOptions, error) {
	if opts.reviewRework || !s.workflowSvc.IsParkingStatus(fromStatus) || !s.hasEvidenceGate(entityType) {
		return fromStatus, opts, nil
	}
	origin, fromContent, err := s.parkedOrigin(ctx, entityType, entity.GetID(), fromStatus)
	if err != nil {
		unresolved := unresolvedExit(entityType, key, fromStatus, err)
		if fromContent {
			unresolved = rejectTransition(unresolved, parkingResumeMessage)
		}
		return "", opts, unresolved
	}
	if strings.EqualFold(origin, s.workflowSvc.NormalizeStatus(targetStatus)) {
		return "", opts, nil
	}
	if !s.workflowSvc.IsValidTransition(origin, targetStatus) {
		return "", opts, rejectTransition(parkingExitNotAllowed(entityType, key, fromStatus, targetStatus, origin), parkingExitMessage)
	}
	opts.GateAdmissionVerified = false
	return origin, opts, nil
}

// hasEvidenceGate reports whether the configured workflow gates any transition
// on evidence: a research step with a pass outcome or, for bugs, an admitted
// success outcome.
func (s *EntityService) hasEvidenceGate(entityType models.EntityType) bool {
	wf := s.workflowSvc.GetWorkflow()
	if wf == nil {
		return false
	}
	for status := range wf.Steps {
		if s.isResearchStatus(status) && s.workflowSvc.GetOutcomes(status)["pass"] != "" {
			return true
		}
		if entityType == models.EntityTypeBug && s.hasAdmittedSuccess(status) {
			return true
		}
	}
	return false
}

func (s *EntityService) hasAdmittedSuccess(status string) bool {
	if s.workflowSvc.GetResultContract(status) != config.ResultContractGateResultV1 {
		return false
	}
	for _, role := range s.workflowSvc.GetOutcomeRoles(status) {
		if role == gateresult.RoleSuccess {
			return true
		}
	}
	return false
}

// parkedOrigin resolves the parked-from step from entity history. A missing or
// write-only history recorder cannot name it. fromContent reports that history
// was read and its records do not name the step.
func (s *EntityService) parkedOrigin(ctx context.Context, entityType models.EntityType, entityID int64, parking string) (origin string, fromContent bool, err error) {
	reader, ok := s.historyRepo.(EntityHistoryQuerier)
	if !ok {
		return "", false, errors.New("no history reader")
	}
	rows, err := newestFirstRows(ctx, reader, entityType, entityID)
	if err != nil {
		return "", false, err
	}
	origin, err = parkedFrom(s.workflowSvc, parking, rows)
	return origin, err != nil, err
}

func parkingExitNotAllowed(entityType models.EntityType, key, parking, target, origin string) error {
	return fmt.Errorf("%w: %s %s is parked at %q from %q, which cannot move to %q. "+
		"Run `shark status advance %s` to resume, or `shark status set %s %s --force --reason \"<why>\"` to override",
		ErrParkingExitNotAllowed, entityType, key, parking, origin, target, key, key, target)
}

func unresolvedExit(entityType models.EntityType, key, parking string, cause error) error {
	return fmt.Errorf("%w: cannot leave parking status %q of %s %s: %w. "+
		"Run `shark status history %s` to inspect its history, then `shark status set %s <status> --force --reason \"<why>\"`",
		ErrParkingResumeUnresolved, parking, entityType, key, cause, key, key)
}
