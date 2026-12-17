package gatepersist

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"github.com/jwwelbor/shark-task-manager/internal/gaterun"
	"github.com/jwwelbor/shark-task-manager/internal/services"
)

// applyGuardedTransition applies the main-entity transition exactly once —
// "persistence just completed this call" and "already persistence_complete
// from a prior call" both apply it here. "already transition_applied" (a
// prior call already recorded it) must NOT repeat the transition call
// (architecture.md step 8: "it must not repeat the transition") — it only
// verifies the expected live target state via StatusReader and fails closed
// on any mismatch, since nothing guarantees the entity is still where this
// run last left it (a human `status set --force`, a cascade, or a
// concurrent run could have moved it since).
func (c *Coordinator) applyGuardedTransition(ctx context.Context, req Request, state *gaterun.OperationState, result *Result) error {
	switch state.PersistenceState {
	case gaterun.PersistenceStateComplete:
		return c.applyPendingTransition(ctx, req, state, result)
	case gaterun.PersistenceStateTransitioned:
		return c.verifyAppliedTransition(ctx, req, state, result)
	}
	return nil
}
func (c *Coordinator) applyPendingTransition(ctx context.Context, req Request, state *gaterun.OperationState, result *Result) error {
	if err := c.verifyPendingTransition(ctx, req, state); err != nil {
		return err
	}
	if err := c.checkKickbackQuestions(ctx, req); err != nil {
		return err
	}
	if err := c.transitionWithProvenance(ctx, req, state, result); err != nil {
		return err
	}
	if err := state.MarkTransitionApplied(); err != nil {
		return err
	}
	if err := state.Save(req.RunDir); err != nil {
		return fmt.Errorf("gatepersist: save operation state after transition applied: %w", err)
	}
	return nil
}
func (c *Coordinator) verifyPendingTransition(ctx context.Context, req Request, state *gaterun.OperationState) error {
	current, err := c.Status.CurrentStatus(ctx, req.EntityType, req.EntityKey)
	if err != nil {
		return fmt.Errorf("gatepersist: verify source status before main transition: %w", err)
	}
	if !c.sameStatus(req.EntityType, current, req.SourceStatus) && !c.sameStatus(req.EntityType, current, req.TargetStatus) {
		return fmt.Errorf("gatepersist: entity %s is recorded at source status %q but is currently at %q; refusing to transition from an unrecorded source", req.EntityKey, req.SourceStatus, current)
	}
	if c.sameStatus(req.EntityType, req.SourceStatus, req.TargetStatus) || c.sameStatus(req.EntityType, current, req.SourceStatus) {
		if err := c.verifyTransitionEvidence(ctx, req); err != nil {
			return err
		}
	}
	if c.sameStatus(req.EntityType, current, req.TargetStatus) && !c.sameStatus(req.EntityType, req.SourceStatus, req.TargetStatus) {
		return c.requireBoundTransition(ctx, req, state)
	}
	return nil
}
func (c *Coordinator) verifyTransitionEvidence(ctx context.Context, req Request) error {
	if c.Admission != nil {
		if err := c.Admission(ctx, req); err != nil {
			return fmt.Errorf("gatepersist: admission rejected before transition: %w", err)
		}
	}
	if c.BeforeTransition != nil {
		if err := c.BeforeTransition(ctx, req); err != nil {
			return fmt.Errorf("gatepersist: prepare transition evidence: %w", err)
		}
	}
	return nil
}

func (c *Coordinator) transitionWithProvenance(ctx context.Context, req Request, state *gaterun.OperationState, result *Result) error {
	reason := fmt.Sprintf("gate %s outcome %s", req.Gate, req.OutcomeKey)
	if IsBoundAdmission(state.AdmissionVersion) {
		reason = BoundTransitionReason(req.Gate, req.OutcomeKey, req.RunID, state.OperationDigest)
	}
	guard := TransitionGuard{SessionID: req.Session.ID, FromStatus: req.SourceStatus, Outcome: req.OutcomeKey, AdmissionVerified: true, ResearchRoot: req.EvidenceRoot}
	from, transitioned, err := c.Transition.Transition(ctx, req.EntityType, req.EntityKey, req.TargetStatus, reason, req.Session.Agent, guard)
	if err != nil {
		return fmt.Errorf("gatepersist: apply main transition: %w", err)
	}
	result.FromStatus = from
	result.Transitioned = transitioned
	if !transitioned && !c.sameStatus(req.EntityType, req.SourceStatus, req.TargetStatus) {
		return c.requireBoundTransition(ctx, req, state)
	}
	return nil
}
func (c *Coordinator) verifyAppliedTransition(ctx context.Context, req Request, state *gaterun.OperationState, result *Result) error {
	current, err := c.Status.CurrentStatus(ctx, req.EntityType, req.EntityKey)
	if err != nil {
		return fmt.Errorf("gatepersist: verify already-applied transition target: %w", err)
	}
	if !c.sameStatus(req.EntityType, current, req.TargetStatus) {
		return fmt.Errorf("gatepersist: entity %s is recorded transition_applied to %q but is currently at %q; refusing to repeat or silently diverge from the recorded transition", req.EntityKey, req.TargetStatus, current)
	}
	result.FromStatus = state.SourceStatus
	return nil
}

// retire records worker-process retirement and, once RunConcluded ALSO
// holds, releases the claim/lease. RetirementConfirmed alone only proves
// this call's dispatched worker process exited, which is true for every
// stage of a multi-stage run (see Request.RetirementConfirmed's doc
// comment); a caller that (incorrectly) passes RetirementConfirmed per-stage
// without ever setting RunConcluded simply never releases via this
// coordinator — safe by construction, since a stale/leaked lease still
// expires via the claim TTL backstop, whereas a premature release let a
// concurrent claimant race the still-running loop.
func (c *Coordinator) retire(req Request, state *gaterun.OperationState, result *Result, ctx context.Context) error {
	if req.RetirementConfirmed {
		if state.RetirementState != gaterun.RetirementRetired {
			state.RetirementState = gaterun.RetirementRetired
			if err := state.Save(req.RunDir); err != nil {
				return fmt.Errorf("gatepersist: save retirement state: %w", err)
			}
		}
		if req.RunConcluded {
			released, err := c.Lease.Release(ctx, string(req.EntityType), req.EntityKey, req.Session.ID, req.OutcomeKey, false)
			if err != nil {
				return fmt.Errorf("gatepersist: release lease: %w", err)
			}
			result.LeaseReleased = released
		}
	} else if state.RetirementState == gaterun.RetirementUnknown {
		state.RetirementState = gaterun.RetirementPending
		if err := state.Save(req.RunDir); err != nil {
			return fmt.Errorf("gatepersist: save retirement state: %w", err)
		}
	}
	return nil
}

// verifyClaimSession re-checks req.Session.ID against the live claim/lease
// state, mirroring internal/cli/commands.verifyClaimSession's four checks
// exactly (non-empty session, an active claim exists, the session matches
// it, and it has not TTL-expired) so a caller cannot distinguish which of
// the two checks rejected it. A nil c.ClaimVerifier is a deliberate no-op
// (see the field's doc comment).
func (c *Coordinator) verifyClaimSession(ctx context.Context, req Request) error {
	if c.ClaimVerifier == nil {
		return nil
	}
	sessionID := strings.TrimSpace(req.Session.ID)
	if sessionID == "" {
		return fmt.Errorf("gatepersist: re-verify claim session: a session id is required")
	}
	claim, err := c.ClaimVerifier.Get(ctx, string(req.EntityType), req.EntityKey)
	if err != nil {
		return fmt.Errorf("gatepersist: re-verify claim ownership for %s %s: %w", req.EntityType, req.EntityKey, err)
	}
	if claim == nil {
		return fmt.Errorf("gatepersist: no active claim on %s %s: refusing to persist without a live claim", req.EntityType, req.EntityKey)
	}
	if claim.SessionID != sessionID {
		return fmt.Errorf("gatepersist: session no longer matches the active claim session on %s %s", req.EntityType, req.EntityKey)
	}
	if claim.IsExpired(time.Now().UTC(), c.ClaimVerifier.TTL()) {
		return fmt.Errorf("gatepersist: the claim session on %s %s has expired; refusing to persist", req.EntityType, req.EntityKey)
	}
	return nil
}

// applyOperation performs one target write: a typed note (gate summary,
// finding, sweep, or impact) or a kickback transition.
func (c *Coordinator) applyOperation(ctx context.Context, op operation, subID, digest string, req Request) error {
	if op.kind == kindKickback {
		return c.applyKickback(ctx, op, subID, req)
	}
	return c.writeNote(ctx, op, subID, digest, req)
}

func (c *Coordinator) writeNote(ctx context.Context, op operation, subID, digest string, req Request) error {
	meta := make(map[string]interface{}, len(op.metadata)+6)
	for k, v := range op.metadata {
		meta[k] = v
	}
	meta[metaRunID] = req.RunID
	meta[metaSuboperationID] = subID
	meta[metaOperationDigest] = digest
	meta[metaGate] = req.Gate
	meta[metaParentSession] = req.Session.ID
	meta[metaContentDigest] = op.contentDigest()
	if op.kind == kindGateSummary {
		meta[metaOutcomeKey] = req.OutcomeKey
		meta[metaRole] = string(req.Role)
		if len(req.Evidence) > 0 {
			var evidence interface{}
			if err := json.Unmarshal(req.Evidence, &evidence); err != nil {
				return fmt.Errorf("gatepersist: decode evidence for gate-summary note: %w", err)
			}
			meta[metaEvidence] = evidence
		}
	}

	encoded, err := json.Marshal(meta)
	if err != nil {
		return fmt.Errorf("gatepersist: encode note metadata for %s %q: %w", op.kind, op.itemIdentity, err)
	}

	if _, err := c.Notes.AddNoteWithMetadata(ctx, req.EntityType, req.EntityKey, op.noteType, op.content, req.Session.Agent, string(encoded)); err != nil {
		return fmt.Errorf("gatepersist: write %s note for %q: %w", op.kind, op.itemIdentity, err)
	}
	return nil
}

func (c *Coordinator) applyKickback(ctx context.Context, op operation, subID string, req Request) error {
	k := op.kickback
	entityType, err := kickbackEntityType(k.EntityKey)
	if err != nil {
		return err
	}
	if err := c.checkKickbackQuestion(ctx, entityType, k.EntityKey); err != nil {
		return err
	}
	reason := buildKickbackReason(k.Reason, subID, op.contentDigest(), req.RunID)
	parent := services.ParentLeaseAuthority{
		EntityType: req.EntityType,
		EntityKey:  req.EntityKey,
		SessionID:  req.Session.ID,
	}
	if _, _, err := c.RoutedRework.TransitionReviewRework(ctx, entityType, k.EntityKey, req.OutcomeKey, k.TargetStatus, reason, req.Session.Agent, parent); err != nil {
		return fmt.Errorf("gatepersist: apply kickback to %s: %w", k.EntityKey, err)
	}
	return nil
}
