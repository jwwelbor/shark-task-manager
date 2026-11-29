package services

// Transition evidence: the research report gate and the bug gate admission.

import (
	"context"
	"errors"
	"fmt"
	"os"
	"strings"

	"github.com/jwwelbor/shark-task-manager/internal/config"
	"github.com/jwwelbor/shark-task-manager/internal/gateresult"
	"github.com/jwwelbor/shark-task-manager/internal/models"
	"github.com/jwwelbor/shark-task-manager/internal/research"
)

func (s *EntityService) validateTransitionEvidence(ctx context.Context, entityType models.EntityType, key string, entity models.Entity, fromStatus, targetStatus string, opts TransitionOptions) error {
	if opts.Force {
		return nil
	}
	if entityType == models.EntityTypeBug {
		if err := config.ValidateBugEvidenceRoutes(s.workflowSvc.GetWorkflow()); err != nil {
			return fmt.Errorf("invalid bug workflow: %w", err)
		}
	}
	source, opts, err := s.evidenceSource(ctx, entityType, key, entity, fromStatus, targetStatus, opts)
	if err != nil || source == "" {
		return err
	}
	if entityType == models.EntityTypeBug && !opts.GateAdmissionVerified && s.requiresBugGateAdmission(source, targetStatus) {
		return fmt.Errorf("cannot advance bug %s from %s: a validated gate result is required; use shark run to submit it", key, source)
	}
	if s.requiresResearchEvidence(source, targetStatus) {
		return s.validateResearchTransition(ctx, entityType, key, entity, opts)
	}
	return nil
}

func (s *EntityService) validateResearchTransition(ctx context.Context, entityType models.EntityType, key string, entity models.Entity, opts TransitionOptions) error {
	root := s.workflowSvc.ProjectRoot()
	artifactRoot := root
	if entityType == models.EntityTypeBug && opts.ResearchArtifactRoot != "" {
		paths, err := research.ArtifactPaths(opts.ResearchArtifactRoot, entity)
		if err != nil {
			return err
		}
		if _, err := os.Stat(paths.Report); err == nil {
			artifactRoot = opts.ResearchArtifactRoot
		} else if !errors.Is(err, os.ErrNotExist) {
			return fmt.Errorf("inspect worker research report: %w", err)
		}
	}
	if err := research.ValidateEntityAtContext(ctx, root, artifactRoot, entity); err != nil {
		rejection := fmt.Errorf("cannot advance %s %s from research: %w", entityType, key, err)
		return markResearchRejection(ctx, root, artifactRoot, entity, err, rejection)
	}
	return nil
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

func (s *EntityService) requiresResearchEvidence(fromStatus, targetStatus string) bool {
	if !s.isResearchStatus(fromStatus) {
		return false
	}
	return strings.EqualFold(s.workflowSvc.GetOutcomes(fromStatus)["pass"], targetStatus)
}

func (s *EntityService) isResearchStatus(status string) bool {
	return strings.EqualFold(s.workflowSvc.GetStatusMetadata(status).Phase, "research")
}
