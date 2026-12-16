package gatepersist

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"

	"github.com/jwwelbor/shark-task-manager/internal/models"
)

// conflictingDurableRecordError reports that a durable note already exists
// under a suboperation ID this run would also write, but with different
// content — a conflicting replay (REQ-F-003's "a different digest for the
// same stable identity is a conflict", applied at suboperation granularity
// as defense in depth alongside the whole-envelope gaterun.ConflictError
// check).
type conflictingDurableRecordError struct {
	Kind     string
	Identity string
}

func (e *conflictingDurableRecordError) Error() string {
	return fmt.Sprintf("gatepersist: durable %s record for %q already exists with different content; conflicting replay rejected", e.Kind, e.Identity)
}

// reconciler implements gaterun.TargetRecordReader (see reconcile's single
// method, CompletedSuboperationIDs) by reading durable notes on the bound
// main entity and durable kickback history on every kickback target entity,
// per architecture.md step 7: "Notes store it in typed metadata; kickback
// reasons/history store its bounded machine token." This closes the
// target-commit/sidecar-update crash window (REQ-F-003) without a second
// store: notes and entity history remain the reconciliation authority.
type reconciler struct {
	noteReader    NoteReader
	historyReader HistoryReader

	mainEntityType models.EntityType
	mainEntityKey  string

	// kickbackEntities maps a kickback target entity key to its resolved
	// entity type, for every kickback in the current operation set.
	kickbackEntities map[string]models.EntityType

	ops             []operation
	operationDigest string
	normalizeStatus func(models.EntityType, string) string
}

func (r *reconciler) canonicalStatus(entityType models.EntityType, status string) string {
	if r.normalizeStatus != nil {
		return r.normalizeStatus(entityType, status)
	}
	return status
}

// CompletedSuboperationIDs implements gaterun.TargetRecordReader.
func (r *reconciler) CompletedSuboperationIDs(ctx context.Context, runID string) ([]string, error) {
	opByID := make(map[string]operation, len(r.ops))
	for _, op := range r.ops {
		opByID[op.suboperationID(r.operationDigest)] = op
	}

	noteIDs, err := r.reconcileNotes(ctx, runID, opByID)
	if err != nil {
		return nil, err
	}
	kickbackIDs, err := r.reconcileKickbacks(ctx, runID, opByID)
	if err != nil {
		return nil, err
	}
	return append(noteIDs, kickbackIDs...), nil
}

func (r *reconciler) reconcileNotes(ctx context.Context, runID string, opByID map[string]operation) ([]string, error) {
	notes, err := r.noteReader.ListNotes(ctx, r.mainEntityType, r.mainEntityKey, nil)
	if err != nil {
		return nil, fmt.Errorf("gatepersist: list notes for reconciliation: %w", err)
	}
	var completed []string
	for _, n := range notes {
		subID, ok := matchNoteSuboperation(n, runID)
		if !ok {
			continue
		}
		op, exists := opByID[subID]
		if !exists || op.kind == kindKickback {
			continue
		}
		meta, _ := decodeMetadata(*n.Metadata)
		gotDigest, _ := meta[metaContentDigest].(string)
		if gotDigest != op.contentDigest() {
			return nil, &conflictingDurableRecordError{Kind: op.kind, Identity: op.itemIdentity}
		}
		completed = append(completed, subID)
	}
	return completed, nil
}

func matchNoteSuboperation(n *models.EntityNote, runID string) (string, bool) {
	if n.Metadata == nil {
		return "", false
	}
	meta, ok := decodeMetadata(*n.Metadata)
	if !ok {
		return "", false
	}
	if runIDVal, _ := meta[metaRunID].(string); runIDVal != runID {
		return "", false
	}
	subID, _ := meta[metaSuboperationID].(string)
	return subID, subID != ""
}

func (r *reconciler) reconcileKickbacks(ctx context.Context, runID string, opByID map[string]operation) ([]string, error) {
	var completed []string
	for entityKey, entityType := range r.kickbackEntities {
		ids, err := r.reconcileEntityKickbacks(ctx, runID, entityKey, entityType, opByID)
		if err != nil {
			return nil, err
		}
		completed = append(completed, ids...)
	}
	return completed, nil
}

func (r *reconciler) reconcileEntityKickbacks(ctx context.Context, runID, entityKey string, entityType models.EntityType, opByID map[string]operation) ([]string, error) {
	history, err := r.historyReader.GetHistory(ctx, entityType, entityKey)
	if err != nil {
		return nil, fmt.Errorf("gatepersist: list history for reconciliation: %w", err)
	}
	var completed []string
	for _, h := range history {
		subID, matched, err := r.reconcileKickbackEntry(h, runID, entityKey, entityType, opByID)
		if err != nil {
			return nil, err
		}
		if matched {
			completed = append(completed, subID)
		}
	}
	return completed, nil
}

func (r *reconciler) reconcileKickbackEntry(h *models.EntityHistory, runID, entityKey string, entityType models.EntityType, opByID map[string]operation) (string, bool, error) {
	if h.Notes == nil {
		return "", false, nil
	}
	subID, gotDigest, gotRunID, ok := parseKickbackToken(*h.Notes)
	if !ok || gotRunID != runID {
		return "", false, nil
	}
	op, exists := opByID[subID]
	if !exists || op.kind != kindKickback || op.kickback.EntityKey != entityKey {
		return "", false, nil
	}
	statusMismatch := op.kickback.TargetStatus != "" && !strings.EqualFold(r.canonicalStatus(entityType, h.ToStatus), r.canonicalStatus(entityType, op.kickback.TargetStatus))
	if statusMismatch || gotDigest != op.contentDigest() {
		return "", false, &KickbackConflictError{EntityKey: entityKey}
	}
	return subID, true, nil
}

// decodeMetadata parses a note's metadata JSON string into a generic map.
// Malformed or foreign metadata (from a note this package did not write) is
// tolerated by returning ok=false rather than erroring the whole
// reconciliation pass.
func decodeMetadata(raw string) (map[string]interface{}, bool) {
	var m map[string]interface{}
	if err := json.Unmarshal([]byte(raw), &m); err != nil {
		return nil, false
	}
	return m, true
}
