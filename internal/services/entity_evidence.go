package services

// Transition evidence: the research report gate and the bug gate admission.

import (
	"context"
	"errors"
	"fmt"
	"os"
	"strings"

	"github.com/jwwelbor/shark-task-manager/internal/checkout"
	"github.com/jwwelbor/shark-task-manager/internal/config"
	"github.com/jwwelbor/shark-task-manager/internal/gateresult"
	"github.com/jwwelbor/shark-task-manager/internal/models"
	"github.com/jwwelbor/shark-task-manager/internal/research"
	"github.com/jwwelbor/shark-task-manager/internal/workflow"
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
		return wrapResearchTransition(s.validateResearchTransition(ctx, entityType, key, entity, fromStatus, opts))
	}
	return nil
}

func (s *EntityService) verifyResearchSelection(entityType models.EntityType, currentStatus string, opts TransitionOptions) error {
	if entityType == models.EntityTypeBug {
		return nil
	}
	if opts.UnboundResearchCheckout {
		return fmt.Errorf("research checkout was not bound before advancing; rerun from the current status")
	}
	if opts.VerifyResearchSource && !strings.EqualFold(s.workflowSvc.NormalizeStatus(currentStatus), s.workflowSvc.NormalizeStatus(opts.FromStatus)) {
		return fmt.Errorf("research evidence source changed since the gate recorded %q", opts.FromStatus)
	}
	return nil
}

func (s *EntityService) validateResearchTransition(ctx context.Context, entityType models.EntityType, key string, entity models.Entity, currentStatus string, opts TransitionOptions) error {
	if err := s.verifyResearchSelection(entityType, currentStatus, opts); err != nil {
		return fmt.Errorf("cannot advance %s %s from research: %w", entityType, key, err)
	}
	root := s.workflowSvc.ProjectRoot()
	if entityType != models.EntityTypeBug && opts.ResearchCheckout != nil {
		return s.validateCheckoutResearch(ctx, entityType, key, entity, root, *opts.ResearchCheckout)
	}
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
		return markResearchRejection(ctx, entity, err, rejection)
	}
	return nil
}

// validateCheckoutResearch reads the report only through the verified checkout
// handle, so neither a replaced checkout nor a link can supply other bytes.
func (s *EntityService) validateCheckoutResearch(ctx context.Context, entityType models.EntityType, key string, entity models.Entity, root string, binding checkout.Binding) error {
	handle, err := binding.Open(ctx)
	if err != nil {
		return fmt.Errorf("cannot advance %s %s from research: %w", entityType, key, err)
	}
	defer func() { _ = handle.Close() }() // Read-only handle.
	if err := research.ValidateEntityInRoot(ctx, root, binding.Root, handle, entity); err != nil {
		rejection := fmt.Errorf("cannot advance %s %s from research: %w", entityType, key, err)
		return markResearchRejection(ctx, entity, err, rejection)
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

// HasResearchGate reports whether a level's workflow has a research step with a
// pass outcome, the shape that gates transitions on a research report.
func HasResearchGate(svc *workflow.Service) bool {
	if svc == nil {
		return false
	}
	wf := svc.GetWorkflow()
	if wf == nil {
		return false
	}
	for status := range wf.Steps {
		if strings.EqualFold(svc.GetStatusMetadata(status).Phase, "research") && svc.GetOutcomes(status)["pass"] != "" {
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
	return strings.EqualFold(svc.GetStatusMetadata(status).Phase, "research") && svc.GetOutcomes(status)["pass"] != ""
}

func (s *EntityService) isResearchStatus(status string) bool {
	return strings.EqualFold(s.workflowSvc.GetStatusMetadata(status).Phase, "research")
}
