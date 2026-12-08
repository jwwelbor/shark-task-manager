// The run-local stop for a rework route that repeats without progress (B092).
//
// A run allows each configured rework cycle once. It stops when the same
// failure key recurs with an unchanged candidate checkout and unchanged
// failure evidence. The history lives for one Run call only.

package runner

import (
	"context"
	"fmt"
	"os"
	"strings"
)

// reworkKey identifies one configured failure route taken by one entity.
type reworkKey struct {
	EntityType, EntityKey, SourceStatus, Action, Outcome, Role, Target string
}

// reworkObservation is a failure key with the work and evidence it was seen with.
type reworkObservation struct {
	key                 reworkKey
	candidate, evidence string
}

// reworkGuard is the repeat history and verdict of one Run call.
type reworkGuard struct {
	seen     map[reworkObservation]struct{}
	pin      checkoutPin
	repeated bool
	// pause is a bounded PauseReason* that stops the run before the next launch.
	pause string
	// stop is the persisted-history decision behind pause, when there is one.
	stop    *ReworkStop
	failure error
}

// reworkRoute is one successfully applied eligible rework transition.
type reworkRoute struct {
	stage                     stageRun
	action                    string
	outcome, role, configured string
	applied                   string
	evidence                  func() (string, error)
	// gate marks a GateResult rework-role result; only those can pause on a
	// goal-phase change (E42-F02 REQ-F-003, REQ-NF-002).
	gate bool
}

func newReworkGuard(opts RunOptions) *reworkGuard {
	return &reworkGuard{seen: map[reworkObservation]struct{}{}, pin: pinCheckout(opts.WorkingDir)}
}

// observeRework records an applied rework transition and reports whether the
// run has to stop on it. A transition that already ends the run, including a
// bug that routed to its own status, is left to that existing stop.
func (c *RunController) observeRework(ctx context.Context, route reworkRoute) bool {
	opts := route.stage.opts
	guard := opts.rework
	if guard == nil || opts.DryRun || c.stopsRun(opts.EntityType, route.stage.status, route.applied, false) {
		return false
	}
	observation := reworkObservation{key: c.failureKey(route)}
	if c.reworkRecorder != nil {
		c.reworkRecorder(observation.key)
	}
	if route.gate {
		goalChange, phaseErr := c.goalPhaseChange(opts.EntityType, route.stage.status, route.applied)
		if phaseErr != nil {
			evidence := &evidenceError{"goal phase metadata is missing or indeterminate", phaseErr}
			guard.pause = PauseReasonUnknownEvidence
			stop := unknownEvidenceStop(ReworkStop{Gate: route.stage.status, Status: route.applied}, evidence, string(opts.EntityType), route.stage.key)
			guard.stop = &stop
			return true
		}
		if goalChange {
			guard.pause = PauseReasonGoalPhaseChange
			stop := ReworkStop{Gate: route.stage.status, Status: route.applied}.paused(PauseReasonGoalPhaseChange)
			guard.stop = &stop
			return true
		}
	}
	observation.candidate, guard.failure = c.candidateIdentity(ctx, opts, guard.pin)
	if guard.failure != nil {
		return true
	}
	observation.evidence, guard.failure = route.evidence()
	if guard.failure != nil {
		return true
	}
	_, guard.repeated = guard.seen[observation]
	guard.seen[observation] = struct{}{}
	return guard.repeated
}

func (c *RunController) failureKey(route reworkRoute) reworkKey {
	opts := route.stage.opts
	level := c.workflowSvc.ForLevel(opts.EntityType)
	status := func(name string) string { return strings.ToLower(level.NormalizeStatus(name)) }
	return reworkKey{
		EntityType: opts.EntityType, EntityKey: route.stage.key,
		SourceStatus: status(route.stage.status), Action: route.action,
		Outcome: route.outcome, Role: route.role, Target: status(route.configured),
	}
}

func (c *RunController) candidateIdentity(ctx context.Context, opts RunOptions, pin checkoutPin) (string, error) {
	snapshot := c.reworkCandidate
	if snapshot == nil {
		snapshot = reworkCandidateDigest
	}
	digest, err := snapshot(ctx, opts, pin)
	if err != nil {
		return "", fmt.Errorf("identify rework candidate: %w", err)
	}
	return digest, nil
}

// reworkHalted ends the run at the applied target when the guard stopped on the
// stage that just transitioned.
func reworkHalted(ctx context.Context, stage stageRun, applied string) bool {
	guard := stage.opts.rework
	if guard == nil {
		return false
	}
	if guard.failure != nil {
		stage.status = applied
		stage.fail(ctx, "rework_identity", fmt.Sprintf("rework of %s was applied but cannot be checked for progress, so nothing further is dispatched: %v", stage.key, guard.failure))
		stage.result.FinalStatus = applied
		return true
	}
	if guard.repeated && guard.pause == "" {
		guard.pause = PauseReasonNoProgress
	}
	if guard.pause != "" {
		finishRun(stage.result, applied, "paused", stage.startTime)
		stage.result.PauseReason = guard.pause
		stage.result.ReworkStop = haltedReworkStop(guard, stage.status, applied)
		return true
	}
	return false
}

// haltedReworkStop reports the decision that halted the run. A run-local
// candidate repeat has no persisted decision, so it reports the bare reason.
func haltedReworkStop(guard *reworkGuard, gate, applied string) *ReworkStop {
	stop := ReworkStop{Gate: gate}
	if guard.stop != nil && guard.stop.Reason == guard.pause {
		stop = *guard.stop
	}
	stop = stop.paused(guard.pause)
	stop.Status = applied
	return &stop
}

// checkoutPin holds the selected working directory open for one run, so that a
// directory re-created at the same path cannot pass as the selected one.
type checkoutPin struct {
	path   string
	handle *os.File
}

func pinCheckout(path string) checkoutPin {
	if path == "" {
		return checkoutPin{}
	}
	handle, err := os.Open(path)
	if err != nil {
		// verify reports the unreadable selection when an identity is needed.
		return checkoutPin{path: path}
	}
	return checkoutPin{path: path, handle: handle}
}

func (p checkoutPin) verify() error {
	if p.path == "" {
		return nil
	}
	if p.handle == nil {
		return fmt.Errorf("selected checkout %q could not be opened when the run started", p.path)
	}
	held, err := p.handle.Stat()
	if err != nil {
		return fmt.Errorf("inspect selected checkout %q: %w", p.path, err)
	}
	current, err := os.Stat(p.path)
	if err != nil {
		return fmt.Errorf("inspect selected checkout %q: %w", p.path, err)
	}
	if !os.SameFile(held, current) {
		return fmt.Errorf("selected checkout %q was replaced during the run", p.path)
	}
	return nil
}

func (p checkoutPin) close() {
	if p.handle != nil {
		_ = p.handle.Close() // A read-only directory handle holds no data.
	}
}
