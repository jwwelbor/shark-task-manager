package runner

import (
	"errors"
	"fmt"

	"github.com/jwwelbor/shark-task-manager/internal/checkout"
	"github.com/jwwelbor/shark-task-manager/internal/gaterun"
)

// outstandingFor distinguishes a recoverable accepted result from missing or
// uncertain persistence. Only a recoverable result can advertise resume.
func outstandingFor(stage spawnStage) *OutstandingTransition {
	binding := stage.opts.ResearchCheckout
	if binding == nil {
		return nil
	}
	runID := gateStageRunID(stage.opts.RunID, stage.key, stage.stageN)
	handoff := &OutstandingTransition{EntityKey: stage.key, RunID: runID, CheckoutPath: binding.Root}
	dir, err := gaterun.RunDir(stage.opts.ProjectRoot, runID)
	if err != nil {
		handoff.RecoveryUncertain = true
		return handoff
	}
	recoverable, err := recoverableResearchRun(stage, runID, dir, binding)
	if err != nil {
		handoff.RecoveryUncertain = true
		return handoff
	}
	if !recoverable {
		return nil
	}
	return handoff
}

func recoverableResearchRun(stage spawnStage, runID, dir string, binding *checkout.Binding) (bool, error) {
	result, accepted, resultErr := gaterun.ReadResult(dir)
	identity, bound, identityErr := gaterun.ReadIdentity(dir)
	if err := errors.Join(resultErr, identityErr); err != nil {
		return false, err
	}
	if !accepted {
		return false, nil
	}
	if !bound || !matchesAcceptedResearch(stage, runID, identity, result, binding) {
		return false, fmt.Errorf("accepted research result has uncertain identity")
	}
	state, found, err := gaterun.LoadOperationState(dir)
	if err != nil {
		return false, err
	}
	return researchRunNeedsTransition(state, found, identity)
}

func researchRunNeedsTransition(state *gaterun.OperationState, found bool, identity *gaterun.RunIdentity) (bool, error) {
	if !found {
		return true, nil
	}
	if state.OperationDigest != identity.OperationDigest || state.RunID != identity.RunID {
		return false, fmt.Errorf("accepted research result has uncertain operation state")
	}
	action, err := gaterun.ClassifyPersistenceState(state.PersistenceState)
	return action != gaterun.ResumeActionAlreadyTransitioned, err
}

func matchesAcceptedResearch(stage spawnStage, runID string, identity *gaterun.RunIdentity, result []byte, binding *checkout.Binding) bool {
	encoded, err := binding.Encode()
	if err != nil || identity.RunID != runID {
		return false
	}
	digest, err := gaterun.ComputeOperationDigest(stage.key, stage.opts.EntityType, stage.status, stage.status, result)
	if err != nil {
		return false
	}
	digest, err = gaterun.BindSelectedCheckout(digest, encoded)
	if err != nil {
		return false
	}
	want := gaterun.RunIdentity{EntityKey: stage.key, EntityType: stage.opts.EntityType, SourceStatus: stage.status,
		Gate: stage.status, OperationDigest: digest, EvidenceRoot: encoded}
	return gaterun.VerifyRunIdentity(identity, want) == nil
}
