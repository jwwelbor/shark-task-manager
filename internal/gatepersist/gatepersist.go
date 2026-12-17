// Package gatepersist implements the parent-owned GateResult persistence
// coordinator: it turns a validated internal/gateresult.GateResult into
// durable Shark notes, review findings, and child kickback transitions in the
// feature-defined order, followed by the guarded main-entity transition, all
// inside a single SQLite database transaction.
//
// Scope boundaries:
//   - This package owns entity/run/session binding, transaction atomicity,
//     notes + kickback ordering (including the target-entity workflow-
//     membership check internal/gateresult defers here), idempotent/conflict
//     replay verification via entity_notes, the guarded main-entity transition,
//     and lease release gated on worker-retirement evidence.
//   - It does NOT own gate reasoning, workflow outcome-role definitions
//     (internal/gateresult.ValidateRole), digest/suboperation primitives
//     (internal/gaterun), or Rider/runner CLI wiring.
package gatepersist

import (
	"encoding/json"
	"fmt"

	"github.com/jwwelbor/shark-task-manager/internal/gateresult"
	"github.com/jwwelbor/shark-task-manager/internal/models"
)

// Session identifies the parent-owned claim/lease session driving this
// persistence run. The session ID is associated provenance (recorded on
// writes for audit), never the replay identity.
type Session struct {
	// ID is the authorized claim/lease session ID (e.g. from `shark claim`).
	ID string
	// Agent is the acting agent identity recorded on notes/history.
	Agent string
}

// Request binds one validated GateResult to the parent-observed entity,
// route, and durable run identity it must be persisted and transitioned
// against. Every field here is parent-observed; none are trusted from
// worker output.
type Request struct {
	// EvidenceRoot is parent-observed; empty means the parent project root.
	EvidenceRoot string
	PlanRoot     string
	PlanCommit   string
	PlanBlob     string
	// RunID is the durable run identity (see gaterun.ValidateRunID).
	RunID string

	// EntityKey and EntityType identify the bound main entity the parent
	// observed this gate result for.
	EntityKey  string
	EntityType models.EntityType
	// SourceStatus is the entity's status at dispatch time (the guarded
	// source of the eventual transition).
	SourceStatus string
	// Gate names the observed gate (e.g. "code_review", "qa", "uat").
	Gate string

	// Session is the current authorized claim/lease session.
	Session Session

	// EnvelopeJSON is the exact accepted outer worker-control envelope bytes
	// (kind: final, including recommended_outcome, evidence, and the nested
	// gate_result).
	EnvelopeJSON json.RawMessage

	// Result is the already-decoded, already-validated (Decode + Validate +
	// ValidateRole) nested GateResult payload from EnvelopeJSON.
	Result *gateresult.GateResult
	// Role is the semantic outcome role the parent's workflow configuration
	// assigned to OutcomeKey.
	Role gateresult.OutcomeRole
	// OutcomeKey is the opaque configured outcome the worker returned.
	OutcomeKey string

	// Evidence is the outer worker-control envelope's common EvidenceRef
	// collection, folded into the gate-summary note's metadata.
	Evidence json.RawMessage
	// ParentObservationInjected is set only by a host adapter that observed
	// the action and appended its run-scoped receipt after worker completion.
	ParentObservationInjected bool

	// TargetStatus is the resolved main-entity transition target for
	// OutcomeKey, already resolved by the caller from workflow configuration.
	TargetStatus string

	// RetirementConfirmed attests that terminal worker-retirement evidence
	// has been observed for the worker process THIS Persist call spawned.
	RetirementConfirmed bool

	// RunConcluded attests that the parent-owned run process itself is
	// concluding for this entity — no further Persist call will follow under
	// the currently-held claim/lease session. The lease is released only when
	// both RetirementConfirmed AND RunConcluded are true.
	RunConcluded bool
}

// Result reports what Persist did for caller diagnostics/logging and
// status projection.
type Result struct {
	OperationDigest        string
	CompletedSuboperations []string
	PersistenceComplete    bool
	TransitionApplied      bool
	FromStatus             string
	ToStatus               string
	Transitioned           bool
	LeaseReleased          bool
}

// validate checks the structural preconditions Persist requires before
// computing digests or touching injected stores.
func (r *Request) validate() error {
	if r.RunID == "" {
		return fmt.Errorf("gatepersist: run_id is required")
	}
	if r.EntityKey == "" {
		return fmt.Errorf("gatepersist: entity key is required")
	}
	if r.EntityType == "" {
		return fmt.Errorf("gatepersist: entity type is required")
	}
	if r.Gate == "" {
		return fmt.Errorf("gatepersist: gate is required")
	}
	if len(r.EnvelopeJSON) == 0 {
		return fmt.Errorf("gatepersist: envelope JSON is required")
	}
	if r.Result == nil {
		return fmt.Errorf("gatepersist: a decoded GateResult is required")
	}
	if r.TargetStatus == "" {
		return fmt.Errorf("gatepersist: target status is required")
	}
	if r.Session.ID == "" {
		return fmt.Errorf("gatepersist: session id is required")
	}
	return nil
}
