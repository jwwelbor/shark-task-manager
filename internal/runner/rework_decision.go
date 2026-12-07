// Run pauses that stop automatic rework before the next launch (E42-F02).

package runner

import (
	"context"
	"fmt"
	"strings"

	"github.com/jwwelbor/shark-task-manager/internal/gateresult"
	"github.com/jwwelbor/shark-task-manager/internal/workflow"
)

// Bounded pause reasons reported in RunResult.PauseReason.
const (
	PauseReasonNoProgress       = "no_progress"
	PauseReasonReworkLimit      = "rework_limit"
	PauseReasonGoalPhaseChange  = "goal_phase_change"
	PauseReasonRecurringBlocker = "recurring_blocker"
	PauseReasonUnknownEvidence  = "unknown_evidence"
)

// goalPhases are the phases whose work redefines the goal rather than repairs
// the current candidate.
var goalPhases = map[string]bool{"planning": true, "research": true}

func isReworkRole(role string) bool {
	return role == string(gateresult.RoleRouteRework) || role == string(gateresult.RoleKickbackRework)
}

// goalPhaseChange reports whether a rework route leaves a non-goal phase for a
// planning or research phase. The decision uses phases, never outcome names.
func (c *RunController) goalPhaseChange(entityType, from, to string) (bool, error) {
	return goalPhaseChange(c.workflowSvc, entityType, from, to)
}

func goalPhaseChange(svc *workflow.Service, entityType, from, to string) (bool, error) {
	if svc == nil {
		return false, fmt.Errorf("workflow service is unavailable")
	}
	level := svc.ForLevel(entityType)
	phase := func(status string) string {
		return strings.ToLower(strings.TrimSpace(level.GetStatusMetadata(level.NormalizeStatus(status)).Phase))
	}
	fromPhase, toPhase := phase(from), phase(to)
	if fromPhase == "" || toPhase == "" {
		return false, fmt.Errorf("phase metadata is missing for rework transition")
	}
	return !goalPhases[fromPhase] && goalPhases[toPhase], nil
}

// gateWindowDecision applies the persisted-history stops to an applied gate
// rework: a reopened cleared blocker pauses as recurring_blocker, any other
// set that did not strictly shrink as no_progress, more trailing reworks than
// the resolved ceiling as rework_limit, and evidence that cannot be read as
// unknown_evidence, the same decision the pre-dispatch evaluator reports.
func (c *RunController) gateWindowDecision(ctx context.Context, guard *reworkGuard, req GateIngestRequest) {
	stop, err := c.judgeAppliedGate(ctx, req)
	if evidence, ok := unknownEvidence(ctx, err); ok {
		stop, err = unknownEvidenceStop(ReworkStop{Gate: req.Gate}, evidence, string(req.EntityType), req.EntityKey), nil
	}
	if err != nil {
		guard.failure = err
		return
	}
	stop.Gate = req.Gate
	guard.stop = &stop
	switch stop.Reason {
	case PauseReasonNoProgress:
		guard.repeated = true
	case PauseReasonReworkLimit, PauseReasonRecurringBlocker, PauseReasonUnknownEvidence:
		guard.pause = stop.Reason
	}
}

func (c *RunController) judgeAppliedGate(ctx context.Context, req GateIngestRequest) (ReworkStop, error) {
	window, err := c.gateIngest.ReworkHistory.ReadGateReworkWindow(ctx, req.ProjectRoot, req.EntityType, req.EntityKey, req.Gate)
	if err == nil && len(window) == 0 {
		err = fmt.Errorf("the applied GateResult is missing from the rework window")
	}
	if err != nil {
		return ReworkStop{}, &evidenceError{"persisted blocker history is unreadable or malformed", fmt.Errorf("read persisted blocker history: %w", err)}
	}
	return judgeGateWindow(window, evidenceLimit(c.workflowSvc, string(req.EntityType), req.Gate))
}

func resolveReworkLimit(svc *workflow.Service, entityType, gate string) (int, error) {
	level := svc.ForLevel(entityType)
	limit, err := level.GetWorkflow().ResolveReworkLimit(level.NormalizeStatus(gate))
	if err != nil {
		return 0, fmt.Errorf("resolve rework_limit for %s: %w", gate, err)
	}
	return limit, nil
}
