package services

// Transition evidence: the research report gate and the bug gate admission.

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"os"
	"strings"

	"github.com/jwwelbor/shark-task-manager/internal/config"
	cfgworkflow "github.com/jwwelbor/shark-task-manager/internal/config/workflow"
	"github.com/jwwelbor/shark-task-manager/internal/gateresult"
	"github.com/jwwelbor/shark-task-manager/internal/models"
	"github.com/jwwelbor/shark-task-manager/internal/research"
	"github.com/jwwelbor/shark-task-manager/internal/workflow"
)

func (s *EntityService) validateTransitionEvidence(ctx context.Context, entityType models.EntityType, key string, entity models.Entity, fromStatus, targetStatus string, opts TransitionOptions) error {
	_, err := s.validateTransitionEvidenceWithTx(ctx, nil, entityType, key, entity, fromStatus, targetStatus, opts)
	return err
}

// validateTransitionEvidenceWithTx also returns the complexity tier that a
// feature's validated report decides, or "" when the transition decides none.
func (s *EntityService) validateTransitionEvidenceWithTx(ctx context.Context, tx *sql.Tx, entityType models.EntityType, key string, entity models.Entity, fromStatus, targetStatus string, opts TransitionOptions) (string, error) {
	if opts.Force {
		return "", nil
	}
	if entityType == models.EntityTypeBug {
		if err := config.ValidateBugEvidenceRoutes(s.workflowSvc.GetWorkflow()); err != nil {
			return "", fmt.Errorf("invalid bug workflow: %w", err)
		}
	}
	source, opts, err := s.evidenceSource(ctx, tx, entityType, key, entity, fromStatus, targetStatus, opts)
	if err != nil || source == "" {
		return "", err
	}
	if entityType == models.EntityTypeBug && !opts.GateAdmissionVerified && s.requiresBugGateAdmission(source, targetStatus) {
		return "", fmt.Errorf("cannot advance bug %s from %s: a validated gate result is required; use shark run to submit it", key, source)
	}
	if !s.transitionNeedsReport(source, targetStatus, opts) {
		return "", nil
	}
	tier, err := s.validateResearchExit(ctx, entityType, key, entity, fromStatus, source, targetStatus, opts)
	return tier, wrapResearchTransition(err)
}

// validateResearchExit validates the report, then the tier the exit implies.
func (s *EntityService) validateResearchExit(ctx context.Context, entityType models.EntityType, key string, entity models.Entity, fromStatus, source, targetStatus string, opts TransitionOptions) (string, error) {
	rigor, err := s.validateResearchTransition(ctx, entityType, key, entity, fromStatus, opts)
	if err != nil || opts.reviewRework {
		return "", err
	}
	tier, err := s.tierForExit(entityType, source, targetStatus, rigor)
	if err != nil {
		return "", rejectResearch(ctx, entityType, key, entity, err)
	}
	return tier, nil
}

func rejectResearch(ctx context.Context, entityType models.EntityType, key string, entity models.Entity, cause error) error {
	return markResearchRejection(ctx, entity, cause, fmt.Errorf("cannot advance %s %s from research: %w", entityType, key, cause))
}

func (s *EntityService) verifyResearchSelection(entityType models.EntityType, currentStatus string, opts TransitionOptions) error {
	if entityType == models.EntityTypeBug {
		return nil
	}
	if opts.VerifyResearchSource && !strings.EqualFold(s.workflowSvc.NormalizeStatus(currentStatus), s.workflowSvc.NormalizeStatus(opts.FromStatus)) {
		return fmt.Errorf("research evidence source changed since the gate recorded %q", opts.FromStatus)
	}
	return nil
}

func (s *EntityService) validateResearchTransition(ctx context.Context, entityType models.EntityType, key string, entity models.Entity, currentStatus string, opts TransitionOptions) (string, error) {
	if err := s.verifyResearchSelection(entityType, currentStatus, opts); err != nil {
		return "", fmt.Errorf("cannot advance %s %s from research: %w", entityType, key, err)
	}
	root := s.workflowSvc.ProjectRoot()
	artifactRoot := root
	if entityType != models.EntityTypeBug && opts.ResearchRoot != "" {
		artifactRoot = opts.ResearchRoot
	} else if entityType == models.EntityTypeBug && opts.ResearchArtifactRoot != "" {
		paths, err := research.ArtifactPaths(opts.ResearchArtifactRoot, entity)
		if err != nil {
			return "", err
		}
		if _, err := os.Stat(paths.Report); err == nil {
			artifactRoot = opts.ResearchArtifactRoot
		} else if !errors.Is(err, os.ErrNotExist) {
			return "", fmt.Errorf("inspect worker research report: %w", err)
		}
	}
	rigor, err := research.ValidatedRigor(ctx, root, artifactRoot, entity)
	if err != nil {
		return "", rejectResearch(ctx, entityType, key, entity, err)
	}
	return rigor, nil
}

func (s *EntityService) requiresBugGateAdmission(fromStatus, targetStatus string) bool {
	if s.workflowSvc.GetResultContract(fromStatus) != config.ResultContractGateResultV1 {
		return false
	}
	roles := s.workflowSvc.GetOutcomeRoles(fromStatus)
	for outcome, target := range s.workflowSvc.GetOutcomes(fromStatus) {
		if roles[outcome] == gateresult.RoleSuccess && strings.EqualFold(target, targetStatus) {
			return true
		}
	}
	return false
}

// transitionNeedsReport applies the research report rule to one transition. A
// review rework follows rework_outcomes, not outcomes, so only the pass target
// gates it.
func (s *EntityService) transitionNeedsReport(fromStatus, targetStatus string, opts TransitionOptions) bool {
	if opts.reviewRework {
		return s.isResearchStatus(fromStatus) && s.isOutcomeTarget(fromStatus, cfgworkflow.OutcomePass, targetStatus)
	}
	return s.requiresResearchEvidence(fromStatus, targetStatus)
}

// requiresResearchEvidence reports whether a route from a research step needs the
// report: its pass target, and every other outcome target that is not the fail
// target, a parking step or an abandonment terminal.
func (s *EntityService) requiresResearchEvidence(fromStatus, targetStatus string) bool {
	if !s.isResearchStatus(fromStatus) {
		return false
	}
	if s.isOutcomeTarget(fromStatus, cfgworkflow.OutcomePass, targetStatus) {
		return true
	}
	if s.isOutcomeTarget(fromStatus, cfgworkflow.OutcomeFail, targetStatus) ||
		s.workflowSvc.IsParkingStatus(targetStatus) || s.isAbandonmentStatus(targetStatus) {
		return false
	}
	for outcome := range s.workflowSvc.GetOutcomes(fromStatus) {
		if s.isOutcomeTarget(fromStatus, outcome, targetStatus) {
			return true
		}
	}
	return false
}

// isOutcomeTarget reports whether the step configures outcome to reach target.
func (s *EntityService) isOutcomeTarget(fromStatus, outcome, targetStatus string) bool {
	target, ok := s.workflowSvc.GetOutcomes(fromStatus)[outcome]
	return ok && strings.EqualFold(target, targetStatus)
}

// isAbandonmentStatus reports a terminal step excluded from progress.
func (s *EntityService) isAbandonmentStatus(status string) bool {
	step, ok := s.workflowSvc.GetWorkflow().GetStep(status)
	return ok && step.Terminal && step.ExcludeFromProgress
}

// HasResearchGate reports whether any configured outcome requires a report.
func HasResearchGate(svc *workflow.Service) bool {
	if svc == nil {
		return false
	}
	wf := svc.GetWorkflow()
	if wf == nil {
		return false
	}
	for status := range wf.Steps {
		if researchStepNeedsGate(svc, status) {
			return true
		}
	}
	return false
}

// CanReadResearchAt reports whether execution at status can invoke the
// shared report reader. A parking exit may inherit its recorded origin.
func CanReadResearchAt(svc *workflow.Service, status string) bool {
	if svc == nil {
		return false
	}
	if svc.IsParkingStatus(status) {
		return HasResearchGate(svc)
	}
	return researchStepNeedsGate(svc, status)
}

func researchStepNeedsGate(svc *workflow.Service, status string) bool {
	service := &EntityService{workflowSvc: svc}
	for _, target := range svc.GetOutcomes(status) {
		if service.requiresResearchEvidence(status, target) {
			return true
		}
	}
	return false
}

func (s *EntityService) isResearchStatus(status string) bool {
	return strings.EqualFold(s.workflowSvc.GetStatusMetadata(status).Phase, "research")
}
