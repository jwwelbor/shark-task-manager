package commands

import (
	"context"
	"fmt"
	"strings"

	cli "github.com/jwwelbor/shark-task-manager/internal/cli"
	configworkflow "github.com/jwwelbor/shark-task-manager/internal/config/workflow"
	"github.com/jwwelbor/shark-task-manager/internal/gateresult"
	"github.com/jwwelbor/shark-task-manager/internal/models"
	"github.com/jwwelbor/shark-task-manager/internal/runner"
	"github.com/jwwelbor/shark-task-manager/internal/services"
	"github.com/jwwelbor/shark-task-manager/internal/workflow"
)

// planOverlay is the per-invocation virtual status store for keyed `shark
// plan` (B100, SA-001). An automatic hop in plan mode is recorded here and
// never reaches the entity writer, so a plan preview cannot change status,
// history or any ledger.
type planOverlay struct {
	status  map[string]string
	seen    map[string]bool
	wrapped map[string]*nextAdapters
}

func newPlanOverlay() *planOverlay {
	return &planOverlay{status: map[string]string{}, seen: map[string]bool{}, wrapped: map[string]*nextAdapters{}}
}

// adapters returns a copy of a whose transitioner is the virtual one.
func (o *planOverlay) adapters(entityType string, a *nextAdapters) *nextAdapters {
	if w, ok := o.wrapped[entityType]; ok && w.transitioner.(*virtualTransitioner).real == a.transitioner {
		return w
	}
	w := *a
	w.transitioner = &virtualTransitioner{real: a.transitioner, entityType: entityType, overlay: o}
	o.wrapped[entityType] = &w
	return &w
}

func overlayStateKey(entityType, key, status string) string {
	return strings.ToLower(entityType + "/" + key + "/" + status)
}

// virtualTransitioner answers status reads from the overlay and turns
// TransitionStatus into a validated, write-free virtual hop.
type virtualTransitioner struct {
	real       runner.EntityTransitioner
	entityType string
	overlay    *planOverlay
}

func (v *virtualTransitioner) level() *workflow.Service {
	return cli.GetWorkflowService().ForLevel(normalizeEntityTypeForWorkflow(v.entityType))
}

func (v *virtualTransitioner) GetNextStatus(ctx context.Context, key string) (*services.NextStatusInfo, error) {
	info, err := v.real.GetNextStatus(ctx, key)
	if err != nil {
		return nil, err
	}
	virtual, moved := v.overlay.status[overlayEntityKey(v.entityType, key)]
	if !moved {
		v.overlay.seen[overlayStateKey(v.entityType, key, info.CurrentStatus)] = true
		return info, nil
	}
	wf := v.level()
	out := *info
	out.CurrentStatus = virtual
	out.CurrentPhase = wf.GetStatusMetadata(virtual).Phase
	out.IsTerminal = wf.IsTerminalStatus(virtual)
	out.Outcomes = wf.GetOutcomes(virtual)
	out.ResultContract = wf.GetResultContract(virtual)
	out.OutcomeRoles = wf.GetOutcomeRoles(virtual)
	out.AvailableTransitions = nil
	for _, t := range wf.GetTransitionInfo(virtual) {
		out.AvailableTransitions = append(out.AvailableTransitions, services.TransitionInfoWithAction{TransitionInfo: t})
	}
	return &out, nil
}

func overlayEntityKey(entityType, key string) string { return strings.ToLower(entityType + "/" + key) }

// TransitionStatus validates the hop against the workflow and the virtual
// source, records it, and never writes. A check that cannot be evaluated
// against virtual state stops with a diagnostic rather than assuming
// acceptance.
func (v *virtualTransitioner) TransitionStatus(ctx context.Context, key, target string, opts services.TransitionOptions) (*services.TransitionResult, error) {
	info, err := v.GetNextStatus(ctx, key)
	if err != nil {
		return nil, err
	}
	wf := v.level()
	source := wf.NormalizeStatus(info.CurrentStatus)
	to := wf.NormalizeStatus(target)
	result := &services.TransitionResult{EntityType: models.EntityType(v.entityType), EntityKey: key, FromStatus: source, ToStatus: source}
	if strings.EqualFold(source, to) {
		return result, nil
	}
	if err := v.checkVirtualHop(wf, key, source, to, opts); err != nil {
		return nil, err
	}
	if v.overlay.seen[overlayStateKey(v.entityType, key, to)] {
		return nil, fmt.Errorf("plan preview revisits %s %s at status %q after %q: stopping the repeated virtual state", v.entityType, key, to, source)
	}
	v.overlay.seen[overlayStateKey(v.entityType, key, to)] = true
	v.overlay.status[overlayEntityKey(v.entityType, key)] = to
	result.ToStatus = to
	result.Transitioned = true
	return result, nil
}

func (v *virtualTransitioner) checkVirtualHop(wf *workflow.Service, key, source, to string, opts services.TransitionOptions) error {
	if nextIsParkingStatus(v.entityType, source) {
		return fmt.Errorf("plan preview cannot leave parking step %q of %s %s: its return step comes from history and a read-only preview takes no hypothetical exit", source, v.entityType, key)
	}
	if v.entityType == string(models.EntityTypeQuestion) {
		return fmt.Errorf("plan preview cannot validate a Question transition %q → %q of %s without the Question workflow policy", source, to, key)
	}
	if err := wf.ValidateTransition(source, to); err != nil {
		return err
	}
	if requiresEvidenceCheck(wf, source, to) {
		return fmt.Errorf("plan preview cannot evaluate the transition evidence required for %s %s from %q to %q against virtual state", v.entityType, key, source, to)
	}
	backward, err := wf.IsBackwardTransition(source, to)
	if err != nil {
		return fmt.Errorf("could not determine transition direction: %w", err)
	}
	if backward && opts.Reason == "" {
		return fmt.Errorf("backward transition from '%s' to '%s' requires --reason flag", source, to)
	}
	return nil
}

// requiresEvidenceCheck mirrors the services' evidence predicates: a research
// step's pass edge, or a gate_result_v1 step's success edge.
func requiresEvidenceCheck(wf *workflow.Service, source, to string) bool {
	outcomes := wf.GetOutcomes(source)
	if strings.EqualFold(wf.GetStatusMetadata(source).Phase, "research") && strings.EqualFold(outcomes["pass"], to) {
		return true
	}
	if wf.GetResultContract(source) != configworkflow.ResultContractGateResultV1 {
		return false
	}
	roles := wf.GetOutcomeRoles(source)
	for outcome, target := range outcomes {
		if roles[outcome] == gateresult.RoleSuccess && strings.EqualFold(target, to) {
			return true
		}
	}
	return false
}
