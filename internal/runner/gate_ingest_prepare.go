package runner

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/jwwelbor/shark-task-manager/internal/gatepersist"
	"github.com/jwwelbor/shark-task-manager/internal/gateresult"
	"github.com/jwwelbor/shark-task-manager/internal/gaterun"
	"github.com/jwwelbor/shark-task-manager/internal/models"
	"github.com/jwwelbor/shark-task-manager/internal/workercontrol"
)

var (
	errInvalidGateRecommendedOutcome = errors.New("gate ingestion: invalid recommended_outcome")
	errInvalidGateEnvelopeShape      = errors.New("gate ingestion: invalid worker gate envelope")
)

type gateRoots struct{ evidenceRoot string }

func decodeGateEnvelope(req GateIngestRequest) (*workercontrol.Envelope, *gateresult.GateResult, error) {
	if req.Coordinator == nil {
		return nil, nil, fmt.Errorf("gate ingestion: coordinator is required")
	}
	env, err := workercontrol.Decode(req.EnvelopeBytes)
	if err != nil {
		return nil, nil, fmt.Errorf("gate ingestion: decode worker-control envelope: %w", err)
	}
	if env.Kind != workercontrol.KindFinal {
		return nil, nil, fmt.Errorf("%w: expected worker-control envelope kind %q for a gate_result_v1 step, got %q", errInvalidGateEnvelopeShape, workercontrol.KindFinal, env.Kind)
	}
	if len(env.GateResult) == 0 {
		return nil, nil, fmt.Errorf("%w: worker-control envelope is missing the required nested gate_result payload", errInvalidGateEnvelopeShape)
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
		return "", "", fmt.Errorf("%w: %q has no configured outcome role", errInvalidGateRecommendedOutcome, env.RecommendedOutcome)
	}
	if err := validateWorkerHandoff(req, role, result); err != nil {
		return "", "", err
	}
	target, ok := req.Outcomes[env.RecommendedOutcome]
	if !ok {
		return "", "", fmt.Errorf("%w: %q has no configured target status", errInvalidGateRecommendedOutcome, env.RecommendedOutcome)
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

func bugEvidenceGate(gate string) bool {
	switch gate {
	case "development", "code_review", "qa":
		return true
	default:
		return false
	}
}

func resolveGateRoots(_ context.Context, req GateIngestRequest) (gateRoots, error) {
	if err := gaterun.ValidateRunID(req.RunID); err != nil {
		return gateRoots{}, fmt.Errorf("gate ingestion: validate run id: %w", err)
	}
	var roots gateRoots
	if req.EntityType != models.EntityTypeBug {
		roots.evidenceRoot = req.EvidenceRoot
	}
	return roots, nil
}

func persistGateEnvelope(ctx context.Context, req GateIngestRequest, env *workercontrol.Envelope, result *gateresult.GateResult, role gateresult.OutcomeRole, target string, roots gateRoots, evidence []byte) (*gatepersist.Result, error) {
	persisted, err := req.Coordinator.Persist(ctx, gatepersist.Request{
		EvidenceRoot: roots.evidenceRoot,
		RunID:        req.RunID, EntityKey: req.EntityKey, EntityType: req.EntityType, SourceStatus: req.SourceStatus, Gate: req.Gate, Session: req.Session,
		EnvelopeJSON: req.EnvelopeBytes, Result: result, Role: role, OutcomeKey: env.RecommendedOutcome, Evidence: evidence, TargetStatus: target,
		RetirementConfirmed: req.RetirementConfirmed, RunConcluded: req.RunConcluded, ParentObservationInjected: req.ParentObservationInjected,
	})
	if err != nil {
		return nil, fmt.Errorf("gate ingestion: persist gate_result: %w", err)
	}
	return persisted, nil
}
