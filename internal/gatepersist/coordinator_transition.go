package gatepersist

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"github.com/jwwelbor/shark-task-manager/internal/models"
	"github.com/jwwelbor/shark-task-manager/internal/services"
)

func (c *Coordinator) normalizeHistoryStatus(entityType models.EntityType, status string) string {
	if normalizer, ok := c.Validator.(interface {
		NormalizeStatus(models.EntityType, string) string
	}); ok {
		return normalizer.NormalizeStatus(entityType, status)
	}
	return status
}

func (c *Coordinator) sameStatus(entityType models.EntityType, a, b string) bool {
	return strings.EqualFold(c.normalizeHistoryStatus(entityType, a), c.normalizeHistoryStatus(entityType, b))
}

func (c *Coordinator) listNotesInTx(ctx context.Context, tx *sql.Tx, req Request) ([]*models.EntityNote, error) {
	if txReader, ok := c.NoteReader.(NoteTxReader); ok {
		return txReader.ListNotesWithTx(ctx, tx, req.EntityType, req.EntityKey, []string{noteTypeReview})
	}
	if txReader, ok := c.Notes.(NoteTxReader); ok {
		return txReader.ListNotesWithTx(ctx, tx, req.EntityType, req.EntityKey, []string{noteTypeReview})
	}
	return nil, fmt.Errorf("gatepersist: note reader does not support transactions")
}

func (c *Coordinator) checkInTxReplay(ctx context.Context, tx *sql.Tx, req Request, digest string) (bool, error) {
	notes, err := c.listNotesInTx(ctx, tx, req)
	if err != nil {
		return false, fmt.Errorf("gatepersist: read entity review notes in tx: %w", err)
	}
	existing, found, err := FindRunSummaryNote(notes, req.RunID)
	if err != nil {
		return false, err
	}
	if !found {
		return false, nil
	}
	if err := verifyReplayDigest(req.RunID, existing.OperationDigest, digest); err != nil {
		return false, err
	}
	return true, nil
}

func (c *Coordinator) verifyReplayInTx(ctx context.Context, tx *sql.Tx, req Request, digest string) error {
	found, err := c.checkInTxReplay(ctx, tx, req, digest)
	if err != nil {
		return err
	}
	if !found {
		return fmt.Errorf("gatepersist: run %s summary note disappeared before replay commit", req.RunID)
	}
	return nil
}

func (c *Coordinator) verifyPendingSourceStatus(ctx context.Context, req Request) error {
	current, err := c.Status.CurrentStatus(ctx, req.EntityType, req.EntityKey)
	if err != nil {
		return fmt.Errorf("gatepersist: verify source status before main transition: %w", err)
	}
	if !c.sameStatus(req.EntityType, current, req.SourceStatus) {
		return fmt.Errorf("gatepersist: entity %s is recorded at source status %q but is currently at %q; refusing to transition from an unrecorded source", req.EntityKey, req.SourceStatus, current)
	}
	return nil
}

func (c *Coordinator) verifyPendingSourceStatusWithTx(ctx context.Context, tx *sql.Tx, req Request) error {
	txStatus, ok := c.Status.(StatusTxReader)
	if !ok {
		return fmt.Errorf("gatepersist: status reader does not support transactions")
	}
	current, err := txStatus.CurrentStatusWithTx(ctx, tx, req.EntityType, req.EntityKey)
	if err != nil {
		return fmt.Errorf("gatepersist: verify source status before main transition: %w", err)
	}
	if !c.sameStatus(req.EntityType, current, req.SourceStatus) {
		return fmt.Errorf("gatepersist: entity %s is recorded at source status %q but is currently at %q; refusing to transition from an unrecorded source", req.EntityKey, req.SourceStatus, current)
	}
	return nil
}

func (c *Coordinator) verifyTargetStatus(ctx context.Context, req Request) error {
	current, err := c.Status.CurrentStatus(ctx, req.EntityType, req.EntityKey)
	if err != nil {
		return fmt.Errorf("gatepersist: verify already-applied transition target: %w", err)
	}
	if !c.sameStatus(req.EntityType, current, req.TargetStatus) {
		return fmt.Errorf("gatepersist: entity %s is recorded transition_applied to %q but is currently at %q; refusing to repeat or silently diverge from the recorded transition", req.EntityKey, req.TargetStatus, current)
	}
	return nil
}

func (c *Coordinator) verifyTargetStatusWithTx(ctx context.Context, tx *sql.Tx, req Request) error {
	txStatus, ok := c.Status.(StatusTxReader)
	if !ok {
		return fmt.Errorf("gatepersist: status reader does not support transactions")
	}
	current, err := txStatus.CurrentStatusWithTx(ctx, tx, req.EntityType, req.EntityKey)
	if err != nil {
		return fmt.Errorf("gatepersist: verify already-applied transition target: %w", err)
	}
	if !c.sameStatus(req.EntityType, current, req.TargetStatus) {
		return fmt.Errorf("gatepersist: entity %s is recorded transition_applied to %q but is currently at %q; refusing to repeat or silently diverge from the recorded transition", req.EntityKey, req.TargetStatus, current)
	}
	return nil
}

func (c *Coordinator) applyMainTransition(ctx context.Context, req Request, result *Result) error {
	reason := fmt.Sprintf("gate %s outcome %s", req.Gate, req.OutcomeKey)
	guard := TransitionGuard{
		SessionID:         req.Session.ID,
		FromStatus:        req.SourceStatus,
		Outcome:           req.OutcomeKey,
		AdmissionVerified: true,
		ResearchRoot:      req.EvidenceRoot,
	}
	from, transitioned, err := c.Transition.Transition(ctx, req.EntityType, req.EntityKey, req.TargetStatus, reason, req.Session.Agent, guard)
	if err != nil {
		return fmt.Errorf("gatepersist: apply main transition: %w", err)
	}
	result.FromStatus = from
	result.Transitioned = transitioned
	return nil
}

func (c *Coordinator) applyMainTransitionWithTx(ctx context.Context, tx *sql.Tx, req Request, result *Result) ([]func(), error) {
	txTrans, ok := c.Transition.(TransitionerTx)
	if !ok {
		return nil, fmt.Errorf("gatepersist: transitioner does not support transactions")
	}
	reason := fmt.Sprintf("gate %s outcome %s", req.Gate, req.OutcomeKey)
	guard := TransitionGuard{
		SessionID:         req.Session.ID,
		FromStatus:        req.SourceStatus,
		Outcome:           req.OutcomeKey,
		AdmissionVerified: true,
		ResearchRoot:      req.EvidenceRoot,
	}
	from, transitioned, hooks, err := txTrans.TransitionWithTx(ctx, tx, req.EntityType, req.EntityKey, req.TargetStatus, reason, req.Session.Agent, guard)
	if err != nil {
		return nil, fmt.Errorf("gatepersist: apply main transition: %w", err)
	}
	result.FromStatus = from
	result.Transitioned = transitioned
	return hooks, nil
}

// retire releases the claim/lease only once BOTH RetirementConfirmed and
// RunConcluded are set. Runs after tx.Commit() so Lease.Release never
// executes inside an open write transaction.
func (c *Coordinator) retire(ctx context.Context, req Request, result *Result) error {
	if req.RetirementConfirmed && req.RunConcluded {
		released, err := c.Lease.Release(ctx, string(req.EntityType), req.EntityKey, req.Session.ID, req.OutcomeKey, false)
		if err != nil {
			return fmt.Errorf("gatepersist: release lease: %w", err)
		}
		result.LeaseReleased = released
	}
	return nil
}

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

func (c *Coordinator) verifyClaimSessionWithTx(ctx context.Context, tx *sql.Tx, req Request) error {
	if c.ClaimVerifier == nil {
		return nil
	}
	sessionID := strings.TrimSpace(req.Session.ID)
	if sessionID == "" {
		return fmt.Errorf("gatepersist: re-verify claim session: a session id is required")
	}
	txVerifier, ok := c.ClaimVerifier.(ClaimTxVerifier)
	if !ok {
		return fmt.Errorf("gatepersist: claim verifier does not support transactions")
	}
	if err := txVerifier.VerifySessionWithTx(ctx, tx, req.EntityType, req.EntityKey, sessionID); err != nil {
		return fmt.Errorf("gatepersist: verify claim ownership in tx for %s %s: %w", req.EntityType, req.EntityKey, err)
	}
	return nil
}

func (c *Coordinator) applyOperation(ctx context.Context, op operation, subID, digest string, req Request) error {
	if op.kind == kindKickback {
		return c.applyKickback(ctx, op, subID, req)
	}
	return c.writeNote(ctx, op, subID, digest, req)
}

func (c *Coordinator) applyOperationWithTx(ctx context.Context, tx *sql.Tx, op operation, subID, digest string, req Request) ([]func(), error) {
	if op.kind == kindKickback {
		return c.applyKickbackWithTx(ctx, tx, op, subID, req)
	}
	hook, err := c.writeNoteWithTx(ctx, tx, op, subID, digest, req)
	if err != nil {
		return nil, err
	}
	if hook == nil {
		return nil, nil
	}
	return []func(){hook}, nil
}

func buildNoteMetadata(op operation, subID, digest string, req Request) (string, error) {
	meta := make(map[string]interface{}, len(op.metadata)+9)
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
		meta[metaSourceStatus] = req.SourceStatus
		meta[metaTargetStatus] = req.TargetStatus
		if req.EvidenceRoot != "" {
			meta[metaEvidenceRoot] = req.EvidenceRoot
		}
		if len(req.Evidence) > 0 {
			var evidence interface{}
			if err := json.Unmarshal(req.Evidence, &evidence); err != nil {
				return "", fmt.Errorf("gatepersist: decode evidence for gate-summary note: %w", err)
			}
			meta[metaEvidence] = evidence
		}
	}
	encoded, err := json.Marshal(meta)
	if err != nil {
		return "", fmt.Errorf("gatepersist: encode note metadata for %s %q: %w", op.kind, op.itemIdentity, err)
	}
	return string(encoded), nil
}

func (c *Coordinator) writeNote(ctx context.Context, op operation, subID, digest string, req Request) error {
	encoded, err := buildNoteMetadata(op, subID, digest, req)
	if err != nil {
		return err
	}
	if _, err := c.Notes.AddNoteWithMetadata(ctx, req.EntityType, req.EntityKey, op.noteType, op.content, req.Session.Agent, encoded); err != nil {
		return fmt.Errorf("gatepersist: write %s note for %q: %w", op.kind, op.itemIdentity, err)
	}
	return nil
}

func (c *Coordinator) writeNoteWithTx(ctx context.Context, tx *sql.Tx, op operation, subID, digest string, req Request) (func(), error) {
	txWriter, ok := c.Notes.(NoteTxWriter)
	if !ok {
		return nil, fmt.Errorf("gatepersist: note writer does not support transactions")
	}
	encoded, err := buildNoteMetadata(op, subID, digest, req)
	if err != nil {
		return nil, err
	}
	if c.ClaimVerifier != nil {
		_, hook, err := txWriter.AddNoteForSessionWithTx(ctx, tx, req.EntityType, req.EntityKey, op.noteType, op.content, req.Session.Agent, encoded, req.Session.ID, c.ClaimVerifier.TTL())
		if err != nil {
			return nil, fmt.Errorf("gatepersist: write %s note for %q: %w", op.kind, op.itemIdentity, err)
		}
		return hook, nil
	}
	_, hook, err := txWriter.AddNoteWithMetadataWithTx(ctx, tx, req.EntityType, req.EntityKey, op.noteType, op.content, req.Session.Agent, encoded)
	if err != nil {
		return nil, fmt.Errorf("gatepersist: write %s note for %q: %w", op.kind, op.itemIdentity, err)
	}
	return hook, nil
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

func (c *Coordinator) applyKickbackWithTx(ctx context.Context, tx *sql.Tx, op operation, subID string, req Request) ([]func(), error) {
	txRework, ok := c.RoutedRework.(RoutedReworkTxTransitioner)
	if !ok {
		return nil, fmt.Errorf("gatepersist: routed rework transitioner does not support transactions")
	}
	k := op.kickback
	entityType, err := kickbackEntityType(k.EntityKey)
	if err != nil {
		return nil, err
	}
	if err := c.checkKickbackQuestionWithTx(ctx, tx, entityType, k.EntityKey); err != nil {
		return nil, err
	}
	reason := buildKickbackReason(k.Reason, subID, op.contentDigest(), req.RunID)
	parent := services.ParentLeaseAuthority{
		EntityType: req.EntityType,
		EntityKey:  req.EntityKey,
		SessionID:  req.Session.ID,
	}
	_, _, hooks, err := txRework.TransitionReviewReworkWithTx(ctx, tx, entityType, k.EntityKey, req.OutcomeKey, k.TargetStatus, reason, req.Session.Agent, parent)
	if err != nil {
		return nil, fmt.Errorf("gatepersist: apply kickback to %s: %w", k.EntityKey, err)
	}
	return hooks, nil
}
