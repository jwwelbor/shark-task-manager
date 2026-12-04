package runner

import (
	"context"
	"fmt"
	"strings"

	"github.com/jwwelbor/shark-task-manager/internal/gatepersist"
	"github.com/jwwelbor/shark-task-manager/internal/gateresult"
	"github.com/jwwelbor/shark-task-manager/internal/gaterun"
	"github.com/jwwelbor/shark-task-manager/internal/models"
	"github.com/jwwelbor/shark-task-manager/internal/workercontrol"
)

type gateRoots struct{ runDir, evidenceRoot, planRoot, planCommit, planBlob string }

func decodeGateEnvelope(req GateIngestRequest) (*workercontrol.Envelope, *gateresult.GateResult, error) {
	if req.Coordinator == nil {
		return nil, nil, fmt.Errorf("gate ingestion: coordinator is required")
	}
	env, err := workercontrol.Decode(req.EnvelopeBytes)
	if err != nil {
		return nil, nil, fmt.Errorf("gate ingestion: decode worker-control envelope: %w", err)
	}
	if env.Kind != workercontrol.KindFinal {
		return nil, nil, fmt.Errorf("gate ingestion: expected worker-control envelope kind %q for a gate_result_v1 step, got %q", workercontrol.KindFinal, env.Kind)
	}
	if len(env.GateResult) == 0 {
		return nil, nil, fmt.Errorf("gate ingestion: worker-control envelope is missing the required nested gate_result payload")
	}
	result, err := gateresult.Decode(env.GateResult)
	if err != nil {
		return nil, nil, fmt.Errorf("gate ingestion: decode gate_result payload: %w", err)
	}
	return env, result, nil
}
func resolveGateRoute(req GateIngestRequest, env *workercontrol.Envelope, result *gateresult.GateResult) (gateresult.OutcomeRole, string, error) {
	role, ok := req.OutcomeRoles[env.RecommendedOutcome]
	if !ok {
		return "", "", fmt.Errorf("gate ingestion: recommended_outcome %q has no configured outcome role", env.RecommendedOutcome)
	}
	if err := validateWorkerHandoff(req, role, result, env.Evidence); err != nil {
		return "", "", err
	}
	if req.EntityType == models.EntityTypeBug && req.Gate == "plan_review" && role == gateresult.RoleSuccess && req.Coordinator.BeforeTransition == nil {
		return "", "", fmt.Errorf("gate ingestion: bug plan approval requires snapshot preparation")
	}
	target, ok := req.Outcomes[env.RecommendedOutcome]
	if !ok {
		return "", "", fmt.Errorf("gate ingestion: recommended_outcome %q has no configured target status", env.RecommendedOutcome)
	}
	if err := validateGateRouteSeparation(req); err != nil {
		return "", "", err
	}
	return role, target, nil
}
func validateGateRouteSeparation(req GateIngestRequest) error {
	if req.EntityType != models.EntityTypeBug || !bugEvidenceGate(req.Gate) {
		return nil
	}
	for success, target := range req.Outcomes {
		if req.OutcomeRoles[success] != gateresult.RoleSuccess {
			continue
		}
		for outcome, other := range req.Outcomes {
			role := req.OutcomeRoles[outcome]
			if (role == gateresult.RoleRouteRework || role == gateresult.RoleKickbackRework) && strings.EqualFold(target, other) {
				return fmt.Errorf("gate ingestion: bug success and rework outcomes share target %q", target)
			}
		}
	}
	return nil
}
func resolveGateRoots(ctx context.Context, req GateIngestRequest, role gateresult.OutcomeRole) (gateRoots, error) {
	var roots gateRoots
	var err error
	roots.runDir, err = gaterun.RunDir(req.ProjectRoot, req.RunID)
	if err != nil {
		return roots, fmt.Errorf("gate ingestion: resolve run directory: %w", err)
	}
	roots.evidenceRoot, err = gateEvidenceRoot(ctx, req, roots.runDir, role)
	if err != nil {
		return roots, fmt.Errorf("gate ingestion: resolve evidence root: %w", err)
	}
	if req.EntityType != models.EntityTypeBug || req.Gate != "plan_review" || role != gateresult.RoleSuccess {
		return roots, nil
	}
	return resolveGatePlanRoots(ctx, req, roots)
}

func resolveGatePlanRoots(ctx context.Context, req GateIngestRequest, roots gateRoots) (gateRoots, error) {
	identity, exists, err := gaterun.ReadIdentity(roots.runDir)
	if err != nil {
		return roots, err
	}
	if exists {
		roots.planRoot, roots.planCommit, roots.planBlob = identity.PlanRoot, identity.PlanCommit, identity.PlanBlob
		if roots.planRoot == "" || roots.planCommit == "" || roots.planBlob == "" {
			return roots, fmt.Errorf("gate ingestion: approved plan provenance is missing from run identity")
		}
		return roots, nil
	}
	roots.planRoot, roots.planCommit, roots.planBlob, err = bugPlanProvenance(ctx, gatepersist.Request{RunDir: roots.runDir, EvidenceRoot: roots.evidenceRoot, EnvelopeJSON: req.EnvelopeBytes})
	if err != nil {
		return roots, fmt.Errorf("gate ingestion: resolve committed plan: %w", err)
	}
	return roots, nil
}
func persistGateEnvelope(ctx context.Context, req GateIngestRequest, env *workercontrol.Envelope, result *gateresult.GateResult, role gateresult.OutcomeRole, target string, roots gateRoots, evidence []byte) (*gatepersist.Result, error) {
	persisted, err := req.Coordinator.Persist(ctx, gatepersist.Request{
		RunDir: roots.runDir, EvidenceRoot: roots.evidenceRoot, PlanRoot: roots.planRoot, PlanCommit: roots.planCommit, PlanBlob: roots.planBlob,
		RunID: req.RunID, EntityKey: req.EntityKey, EntityType: req.EntityType, SourceStatus: req.SourceStatus, Gate: req.Gate, Session: req.Session,
		EnvelopeJSON: req.EnvelopeBytes, Result: result, Role: role, OutcomeKey: env.RecommendedOutcome, Evidence: evidence, TargetStatus: target,
		RetirementConfirmed: req.RetirementConfirmed, RunConcluded: req.RunConcluded, ParentObservationInjected: req.ParentObservationInjected,
	})
	if err != nil {
		return nil, fmt.Errorf("gate ingestion: persist gate_result: %w", err)
	}
	return persisted, nil
}
