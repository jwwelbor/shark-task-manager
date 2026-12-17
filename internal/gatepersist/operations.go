package gatepersist

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"strings"

	"github.com/jwwelbor/shark-task-manager/internal/gateresult"
	"github.com/jwwelbor/shark-task-manager/internal/gaterun"
	"github.com/jwwelbor/shark-task-manager/internal/models"
)

// Operation kinds, per architecture.md step 7's suboperation identity list.
const (
	kindGateSummary      = "gate_summary"
	kindNoKickbackReason = "no_kickback_reason"
	kindFinding          = "finding"
	kindKickback         = "kickback"
)

// gateSummaryIdentity is the literal singleton item identity for the one
// gate-summary/evidence note per run.
const gateSummaryIdentity = "gate_summary"

// noKickbackReasonIdentity is the literal singleton item identity for the
// optional no_kickback_reason note.
const noKickbackReasonIdentity = "no_kickback_reason"

// Note types this package writes.
const (
	noteTypeReview        = "review"
	noteTypeReviewFinding = "review-finding"
)

// Metadata field names shared by every note this package writes. These are
// the cross-task contract T-E34-F05-002's reconciliation read path (via this
// package's own TargetRecordReader implementation, see reconcile.go) depends
// on to find a suboperation's durable record again after a crash.
const (
	metaRunID           = "run_id"
	metaSuboperationID  = "suboperation_id"
	metaOperationDigest = "operation_digest"
	metaRecordKind      = "record_kind"
	metaGate            = "gate"
	metaContentDigest   = "content_digest"
	metaParentSession   = "parent_session"
	metaOutcomeKey      = "outcome_key"
	metaRole            = "role"
	metaEvidence        = "evidence"
	metaEvidenceRoot    = "evidence_root"
	metaSourceStatus    = "source_status"
	metaTargetStatus    = "target_status"
)

// note-only finding metadata fields (REQ-F-002's required finding metadata).
const (
	metaSeverity           = "severity"
	metaClassKey           = "class_key"
	metaClassStatement     = "class_statement"
	metaFingerprint        = "fingerprint"
	metaAffectedIDs        = "affected_ids"
	metaDisposition        = "disposition"
	metaDispositionPointer = "disposition_pointer"
)

// operation is one target write in the REQ-F-002 persistence order: either a
// note on the main entity or a kickback transition on a different entity.
type operation struct {
	kind         string
	itemIdentity string

	// note-write fields (kind != kindKickback)
	noteType string
	content  string
	metadata map[string]interface{}

	// kickback fields (kind == kindKickback)
	kickback *gateresult.Kickback
}

// suboperationID derives this operation's stable ID via gaterun's shared
// contract, given the run's operation digest.
func (op operation) suboperationID(operationDigest string) string {
	return gaterun.DeriveSuboperationID(operationDigest, op.kind, op.itemIdentity)
}

// contentDigest is a bounded, deterministic hash of everything about this
// operation that must not change across a replay under the same
// suboperation ID. A mismatch on resume/reconciliation is a conflicting
// replay and must fail closed (REQ-F-003), never silently apply different
// content under an ID already recorded complete.
func (op operation) contentDigest() string {
	h := sha256.New()
	_, _ = h.Write([]byte(op.kind))
	_, _ = h.Write([]byte{0})
	_, _ = h.Write([]byte(op.itemIdentity))
	_, _ = h.Write([]byte{0})
	if op.kind == kindKickback {
		_, _ = h.Write([]byte(op.kickback.EntityKey))
		_, _ = h.Write([]byte{0})
		_, _ = h.Write([]byte(op.kickback.TargetStatus))
		_, _ = h.Write([]byte{0})
		_, _ = h.Write([]byte(op.kickback.Reason))
	} else {
		_, _ = h.Write([]byte(op.noteType))
		_, _ = h.Write([]byte{0})
		_, _ = h.Write([]byte(op.content))
		// Metadata order must not affect the digest, so marshal via the
		// canonical (lexicographically key-sorted) JSON encoding.
		encoded, err := json.Marshal(op.metadata)
		if err == nil {
			_, _ = h.Write(encoded)
		}
	}
	return hex.EncodeToString(h.Sum(nil))
}

// buildOperations derives the full REQ-F-002 ordered operation list from a
// validated GateResult: gate-summary, the no-kickback reason when present,
// findings, then kickbacks.
func buildOperations(result *gateresult.GateResult, summary string) []operation {
	// Capacity includes the gate summary and the optional reason note.
	ops := make([]operation, 0, 2+len(result.Findings)+len(result.Kickbacks))

	ops = append(ops, gateSummaryOperation(summary))
	if result.NoKickbackReason != "" {
		ops = append(ops, noKickbackReasonOperation(result.NoKickbackReason))
	}
	for _, f := range result.Findings {
		ops = append(ops, findingOperation(f))
	}
	for _, k := range result.Kickbacks {
		ops = append(ops, kickbackOperation(k))
	}

	return ops
}

func gateSummaryOperation(summary string) operation {
	return operation{
		kind:         kindGateSummary,
		itemIdentity: gateSummaryIdentity,
		noteType:     noteTypeReview,
		content:      summary,
		metadata: map[string]interface{}{
			metaRecordKind: kindGateSummary,
		},
	}
}

// noKickbackReasonOperation records the worker's explanation as its own review
// note. Folding it into the gate summary would change that note's content
// digest for a run that is already pending.
func noKickbackReasonOperation(reason string) operation {
	return operation{
		kind:         kindNoKickbackReason,
		itemIdentity: noKickbackReasonIdentity,
		noteType:     noteTypeReview,
		content:      fmt.Sprintf("[%s] %s", kindNoKickbackReason, reason),
		metadata: map[string]interface{}{
			metaRecordKind: kindNoKickbackReason,
		},
	}
}

func findingOperation(f gateresult.Finding) operation {
	return operation{
		kind:         kindFinding,
		itemIdentity: f.Fingerprint,
		noteType:     noteTypeReviewFinding,
		content:      findingContent(f),
		metadata:     findingMetadata(f),
	}
}

// kickbackOperation takes the kickback by value so the operation does not
// alias the result's slice.
func kickbackOperation(k gateresult.Kickback) operation {
	return operation{
		kind:         kindKickback,
		itemIdentity: k.EntityKey,
		kickback:     &k,
	}
}

func findingContent(f gateresult.Finding) string {
	return fmt.Sprintf("[%s] %s", f.Severity, f.ClassStatement)
}

func findingMetadata(f gateresult.Finding) map[string]interface{} {
	m := map[string]interface{}{
		metaRecordKind:     kindFinding,
		metaSeverity:       f.Severity,
		metaClassKey:       f.ClassKey,
		metaClassStatement: f.ClassStatement,
		metaFingerprint:    f.Fingerprint,
		metaDisposition:    string(f.Disposition),
	}
	if len(f.AffectedIDs) > 0 {
		m[metaAffectedIDs] = f.AffectedIDs
	}
	if f.DispositionPointer != "" {
		m[metaDispositionPointer] = f.DispositionPointer
	}
	return m
}

// summaryFrom builds the gate-summary note content from the GateResult's
// bounded summary field plus the observed gate, so the note is
// self-describing without embedding worker prose beyond what was already
// validated bounded text.
func summaryFrom(gate, summary string) string {
	return strings.TrimSpace(fmt.Sprintf("[%s] %s", gate, summary))
}

// RunSummaryMeta describes a previously persisted gate_summary note's metadata
// for idempotent replay detection and checkout identity lookup.
type RunSummaryMeta struct {
	RunID           string
	OperationDigest string
	Gate            string
	OutcomeKey      string
	SourceStatus    string
	TargetStatus    string
	EvidenceRoot    string
}

// FindRunSummaryNote scans entity review notes for a gate_summary note belonging
// to runID and returns its decoded provenance metadata.
func FindRunSummaryNote(notes []*models.EntityNote, runID string) (*RunSummaryMeta, bool, error) {
	for _, note := range notes {
		if note == nil || note.NoteType != models.NoteType(noteTypeReview) || note.Metadata == nil {
			continue
		}
		var meta map[string]interface{}
		if err := json.Unmarshal([]byte(*note.Metadata), &meta); err != nil {
			continue
		}
		rid, _ := meta[metaRunID].(string)
		if rid != runID {
			continue
		}
		kind, _ := meta[metaRecordKind].(string)
		if kind != "" && kind != kindGateSummary {
			continue
		}
		digest, _ := meta[metaOperationDigest].(string)
		if digest == "" {
			return nil, false, fmt.Errorf("gatepersist: persisted summary note for run %q is missing operation_digest", runID)
		}
		out := &RunSummaryMeta{
			RunID:           rid,
			OperationDigest: digest,
		}
		out.Gate, _ = meta[metaGate].(string)
		out.OutcomeKey, _ = meta[metaOutcomeKey].(string)
		out.SourceStatus, _ = meta[metaSourceStatus].(string)
		out.TargetStatus, _ = meta[metaTargetStatus].(string)
		out.EvidenceRoot, _ = meta[metaEvidenceRoot].(string)
		return out, true, nil
	}
	return nil, false, nil
}
