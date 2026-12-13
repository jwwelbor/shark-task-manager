// Package gateresult implements the I-02 GateResult v1 model: the worker-owned
// nested payload of the canonical `kind: final` worker-control envelope,
// carrying gate-specific findings, kickbacks, remediation sweeps (I-03), and
// change impacts (I-04). See
// docs/plan/E34-prompt-and-skill-improvements/architecture.md#i-02-gateresult-v1.
//
// This package owns REQ-F-001 (shared model/parser) and REQ-F-004 (gate
// completeness/role validation) for E34-F05. It deliberately does not own:
//   - The outer worker-control envelope (recommended_outcome, EvidenceRef) —
//     that is parent-observed and lives outside this nested payload.
//   - Persistence, replay, or the sidecar result/operation-state protocol
//     (REQ-F-002, REQ-F-003).
//   - Workflow-schema `result_contract`/`outcome_roles` wiring or `shark next`
//     exposure (REQ-F-006).
//   - Rider/core-runner integration (REQ-F-005).
//
// Kickback.TargetStatus is intentionally validated here only as bounded text.
// It is an opaque value that must be validated against the *target* entity's
// configured workflow outcomes before a transition is applied; that check
// belongs to the persistence coordinator (REQ-F-002), not this model — see
// the project convention against hardcoding status names in shared models.
package gateresult

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"strconv"
	"strings"

	"github.com/jwwelbor/shark-task-manager/internal/jsonguard"
	"github.com/jwwelbor/shark-task-manager/internal/keys"
)

// Bounds shared by every GateResult v1 field, per architecture.md I-02.
const (
	// SchemaVersion1 is the only currently accepted schema_version value.
	SchemaVersion1 = 1

	// SummaryMaxBytes bounds any free-text summary/statement/reason field.
	SummaryMaxBytes = 1000
	// PointerMaxBytes bounds any evidence/reference pointer field.
	PointerMaxBytes = 2048
	// IdentityMaxBytes bounds short stable identifier fields (keys,
	// fingerprints, severities, statuses). Not independently specified by
	// architecture.md; chosen to match the existing Question model's
	// identity-field convention (internal/models/question.go).
	IdentityMaxBytes = 256
	// MaxCollectionItems bounds every array field in the GateResult v1 shape.
	MaxCollectionItems = 100
	// MaxTotalBytes bounds the canonical (re-marshaled) size of the entire
	// nested GateResult object.
	MaxTotalBytes = 256 * 1024
)

// Disposition is the closed set of Finding disposition values.
type Disposition string

const (
	DispositionOpen                 Disposition = "open"
	DispositionFixed                Disposition = "fixed"
	DispositionAlreadyDispositioned Disposition = "already_dispositioned"
	DispositionSeverityConflict     Disposition = "severity_conflict"
	DispositionNotReproducible      Disposition = "not_reproducible"
)

// OutcomeRole is the closed set of parent-owned semantic roles a workflow
// step's configured outcome can carry. The role selects validation rules; it
// never selects a transition (the opaque outcome key does that).
type OutcomeRole string

const (
	RoleSuccess        OutcomeRole = "success"
	RoleRouteRework    OutcomeRole = "route_rework"
	RoleKickbackRework OutcomeRole = "kickback_rework"
	RoleBlocked        OutcomeRole = "blocked"
	RoleHold           OutcomeRole = "hold"
	RoleCancelled      OutcomeRole = "cancelled"
)

// ErrorClass classifies a validation failure without echoing rejected
// content, per REQ-NF-001 ("report validation errors by field and class
// without echoing rejected secrets or entire worker output").
type ErrorClass string

const (
	ErrorClassShape            ErrorClass = "shape"
	ErrorClassSchema           ErrorClass = "schema"
	ErrorClassUnknownField     ErrorClass = "unknown_field"
	ErrorClassBounds           ErrorClass = "bounds"
	ErrorClassDuplicate        ErrorClass = "duplicate"
	ErrorClassForbiddenContent ErrorClass = "forbidden_content"
	ErrorClassRole             ErrorClass = "role"
)

// ValidationError is the one error type this package returns. Field and
// Class are always safe to log; Message never echoes the rejected value.
type ValidationError struct {
	Field   string
	Class   ErrorClass
	Message string
}

func (e *ValidationError) Error() string {
	if e.Field == "" {
		return fmt.Sprintf("gate result (%s): %s", e.Class, e.Message)
	}
	return fmt.Sprintf("gate result %s (%s): %s", e.Field, e.Class, e.Message)
}

func newValidationError(field string, class ErrorClass, message string) *ValidationError {
	return &ValidationError{Field: field, Class: class, Message: message}
}

// Kickback is one I-02 kickback directive. TargetStatus is opaque; see the
// package doc comment for what this model does and does not validate.
type Kickback struct {
	EntityKey    string `json:"entity_key"`
	TargetStatus string `json:"target_status"`
	Reason       string `json:"reason"`
}

// Finding is one I-02 review/QA finding.
type Finding struct {
	Severity           string      `json:"severity"`
	ClassKey           string      `json:"class_key"`
	ClassStatement     string      `json:"class_statement"`
	Fingerprint        string      `json:"fingerprint"`
	AffectedIDs        []string    `json:"affected_ids,omitempty"`
	EvidencePointers   []string    `json:"evidence_pointers,omitempty"`
	Disposition        Disposition `json:"disposition"`
	DispositionPointer string      `json:"disposition_pointer,omitempty"`
	// ReviewFindingIDs names the review packet decisions that scope this
	// finding's file impact. It is optional here; readers decide what an
	// unlinked finding means.
	ReviewFindingIDs []string `json:"review_finding_ids,omitempty"`
}

// SweepGuard is the I-03 guard describing how a completed sweep's fix class
// is structurally prevented from recurring.
type SweepGuard struct {
	Kind                  string `json:"kind"`
	ImplementationPointer string `json:"implementation_pointer"`
	CounterfactualPointer string `json:"counterfactual_pointer"`
	Status                string `json:"status"`
}

// SweepInstance is one matched site within an I-03 DefectClassSweep.
type SweepInstance struct {
	Fingerprint      string   `json:"fingerprint"`
	SitePointer      string   `json:"site_pointer"`
	Disposition      string   `json:"disposition"`
	EvidencePointers []string `json:"evidence_pointers,omitempty"`
}

// DefectClassSweep is the I-03 DefectClassSweep v1 payload.
type DefectClassSweep struct {
	ClassKey           string          `json:"class_key"`
	ClassStatement     string          `json:"class_statement"`
	SearchScope        []string        `json:"search_scope,omitempty"`
	PriorDesigns       []string        `json:"prior_designs,omitempty"`
	SearchedCount      int             `json:"searched_count"`
	MatchingCount      int             `json:"matching_count"`
	Instances          []SweepInstance `json:"instances,omitempty"`
	FixedCount         int             `json:"fixed_count"`
	DispositionedCount int             `json:"dispositioned_count"`
	OpenCount          int             `json:"open_count"`
	Guard              SweepGuard      `json:"guard"`
	Status             string          `json:"status"`
}

func (s DefectClassSweep) validate(index int) error {
	prefix := fmt.Sprintf("remediation_sweeps[%d]", index)
	if err := boundedFields(prefix,
		textField{"class_key", s.ClassKey, IdentityMaxBytes},
		textField{"class_statement", s.ClassStatement, SummaryMaxBytes}); err != nil {
		return err
	}
	if err := boundedList(prefix+".search_scope", s.SearchScope, PointerMaxBytes); err != nil {
		return err
	}
	if err := boundedList(prefix+".prior_designs", s.PriorDesigns, PointerMaxBytes); err != nil {
		return err
	}
	if err := s.validateCounts(prefix); err != nil {
		return err
	}
	if err := uniqueItems(prefix+".instances", s.Instances,
		func(i int, inst SweepInstance) error { return inst.validate(prefix, i) },
		func(inst SweepInstance) string { return inst.Fingerprint },
		"fingerprint must be unique within the sweep"); err != nil {
		return err
	}
	if err := s.Guard.validate(prefix); err != nil {
		return err
	}
	return s.validateStatus(prefix)
}

func (s DefectClassSweep) validateCounts(prefix string) error {
	if min(s.SearchedCount, s.MatchingCount, s.FixedCount, s.DispositionedCount, s.OpenCount) < 0 {
		return newValidationError(prefix, ErrorClassSchema, "counts must be non-negative")
	}
	if s.MatchingCount > s.SearchedCount {
		return newValidationError(prefix+".matching_count", ErrorClassSchema, "must not exceed searched_count")
	}
	if s.FixedCount+s.DispositionedCount+s.OpenCount != s.MatchingCount {
		return newValidationError(prefix, ErrorClassSchema, "fixed_count plus dispositioned_count plus open_count must equal matching_count")
	}
	return nil
}

func (s DefectClassSweep) validateStatus(prefix string) error {
	switch s.Status {
	case "open":
		return nil
	case "complete":
	default:
		return newValidationError(prefix+".status", ErrorClassSchema, "must be open or complete")
	}
	if s.OpenCount != 0 {
		return newValidationError(prefix+".status", ErrorClassSchema, "a complete sweep must have open_count 0")
	}
	if len(s.Instances) != s.MatchingCount {
		return newValidationError(prefix+".instances", ErrorClassSchema, "a complete sweep must represent every matching instance exactly once")
	}
	if s.Guard.Status != "verified" {
		return newValidationError(prefix+".guard.status", ErrorClassSchema, "a complete sweep requires a verified guard")
	}
	return nil
}

func (i SweepInstance) validate(prefix string, index int) error {
	p := fmt.Sprintf("%s.instances[%d]", prefix, index)
	if err := boundedFields(p,
		textField{"fingerprint", i.Fingerprint, IdentityMaxBytes},
		textField{"site_pointer", i.SitePointer, PointerMaxBytes},
		textField{"disposition", i.Disposition, IdentityMaxBytes}); err != nil {
		return err
	}
	return boundedList(p+".evidence_pointers", i.EvidencePointers, PointerMaxBytes)
}

func (g SweepGuard) validate(prefix string) error {
	return boundedFields(prefix+".guard",
		textField{"kind", g.Kind, IdentityMaxBytes},
		textField{"implementation_pointer", g.ImplementationPointer, PointerMaxBytes},
		textField{"counterfactual_pointer", g.CounterfactualPointer, PointerMaxBytes},
		textField{"status", g.Status, IdentityMaxBytes})
}

// GateResult is the I-02 GateResult v1 nested payload. Entity, source status,
// observed gate, outer configured outcome, and outer evidence are
// deliberately absent (they are parent-observed, owned by the outer
// worker-control envelope).
type GateResult struct {
	SchemaVersion     int                `json:"schema_version"`
	Summary           string             `json:"summary"`
	Findings          []Finding          `json:"findings,omitempty"`
	Kickbacks         []Kickback         `json:"kickbacks,omitempty"`
	RemediationSweeps []DefectClassSweep `json:"remediation_sweeps,omitempty"`
	ChangeImpacts     []ChangeImpactSet  `json:"change_impacts,omitempty"`
	NoKickbackReason  string             `json:"no_kickback_reason,omitempty"`
}

// Decode parses and fully structurally validates a candidate GateResult v1
// document. It rejects unknown top-level fields (which catches the outer
// envelope's gate/outcome/evidence/recommended_outcome fields leaking into
// the nested payload — the "second envelope"/alias case), malformed JSON
// shapes, and trailing content after the object.
func Decode(data []byte) (*GateResult, error) {
	if err := rejectDuplicateKeys(data); err != nil {
		return nil, err
	}

	dec := json.NewDecoder(bytes.NewReader(data))
	dec.DisallowUnknownFields()

	var result GateResult
	if err := dec.Decode(&result); err != nil {
		if field, ok := unknownFieldName(err); ok {
			return nil, newValidationError(field, ErrorClassUnknownField, "is not a recognized GateResult v1 field")
		}
		return nil, newValidationError("", ErrorClassShape, "must be a well-formed JSON object matching the GateResult v1 shape")
	}
	if dec.More() {
		return nil, newValidationError("", ErrorClassShape, "must contain exactly one JSON object; a second top-level value is not permitted")
	}

	if err := result.Validate(); err != nil {
		return nil, err
	}
	return &result, nil
}

// rejectDuplicateKeys refuses a document with two members that the typed decode
// would read as one field, or nesting too deep to check. Malformed JSON is left
// to that decode, which classifies it.
func rejectDuplicateKeys(data []byte) error {
	err := jsonguard.CheckMembers(data)
	var duplicate *jsonguard.DuplicateMemberError
	if errors.As(err, &duplicate) {
		return newValidationError(duplicate.Key, ErrorClassDuplicate, "must not appear more than once in the same JSON object")
	}
	if errors.Is(err, jsonguard.ErrTooDeep) {
		return newValidationError("", ErrorClassBounds, "must not exceed the maximum JSON nesting depth")
	}
	return nil
}

// unknownFieldName extracts the rejected field name from the stdlib
// DisallowUnknownFields error message. The message never contains rejected
// values, only the field name, so surfacing it does not violate REQ-NF-001.
func unknownFieldName(err error) (string, bool) {
	const marker = `json: unknown field "`
	msg := err.Error()
	idx := strings.Index(msg, marker)
	if idx < 0 {
		return "", false
	}
	rest := msg[idx+len(marker):]
	end := strings.Index(rest, `"`)
	if end < 0 {
		return "", false
	}
	return rest[:end], true
}

// Validate checks every REQ-F-001 structural invariant: schema version,
// bounded text, bounded/duplicate-free collections, and the aggregate size
// bound. It does not evaluate role-dependent completeness rules; call
// ValidateRole for those (REQ-F-004).
func (r *GateResult) Validate() error {
	if r.SchemaVersion != SchemaVersion1 {
		return newValidationError("schema_version", ErrorClassSchema, "must equal 1")
	}
	if err := boundedText("summary", r.Summary, 1, SummaryMaxBytes); err != nil {
		return err
	}
	if err := r.validateCollections(); err != nil {
		return err
	}
	if err := optionalText("no_kickback_reason", r.NoKickbackReason, SummaryMaxBytes); err != nil {
		return err
	}
	return r.validateEncodedSize()
}

func (r *GateResult) validateCollections() error {
	if err := uniqueItems("findings", r.Findings,
		func(i int, f Finding) error { return f.validate(i) },
		func(f Finding) string { return f.Fingerprint },
		"fingerprint must be unique within the result"); err != nil {
		return err
	}
	if err := r.validateKickbacks(); err != nil {
		return err
	}
	if err := uniqueItems("remediation_sweeps", r.RemediationSweeps,
		func(i int, s DefectClassSweep) error { return s.validate(i) },
		func(s DefectClassSweep) string { return s.ClassKey },
		"class_key must be unique within the result"); err != nil {
		return err
	}
	return uniqueItems("change_impacts", r.ChangeImpacts,
		func(i int, c ChangeImpactSet) error { return c.validate(i) },
		func(c ChangeImpactSet) [2]string { return [2]string{c.SourceKind, c.SourceKey} },
		"source_kind plus source_key must be unique within the result")
}

// Dedup is canonical-identity-aware, not raw string equality: entity_key
// is arbitrary bounded free text (boundedText performs no key-shape
// validation), and two kickbacks whose entity_key values are different
// textual aliases of the SAME real entity (e.g. a task's short-form vs.
// its T-prefixed form) both passing this check let a worker apply two
// SEQUENTIAL, independently workflow-legal transitions to one real
// entity within a single gate result -- defeating the
// one-kickback-per-entity design intent this dedup exists to enforce
// (code-review round 12 finding). keys.KeyService.Normalize folds the
// slugged/short-form/T-prefixed alias pairs it recognizes to the same
// canonical form, matching ValidateRole's main-entity-kickback
// comparison immediately above it in this package.
//
// IMPORTANT -- this is a SYNTACTIC FIRST PASS ONLY, not the authoritative
// check: this package has no database access (by design), and Normalize
// cannot fold every alias production repository resolution folds -- a
// feature's bare suffix form ("F05") has no epic context for Normalize
// to resolve against, but FeatureRepository.GetByKey's suffix-match
// resolves it to the same row as its full form ("E34-F05"), a gap this
// check cannot catch. The authoritative, repository-backed cross-kickback
// dedup lives in internal/gatepersist.validateKickbacks via the same
// gatepersist.IdentityResolver pattern used for the main-entity
// self-kickback check; this check here exists only to reject cheaply,
// defense-in-depth, before gatepersist is ever reached.
func (r *GateResult) validateKickbacks() error {
	ks := keys.NewKeyService()
	return uniqueItems("kickbacks", r.Kickbacks,
		func(i int, k Kickback) error { return k.validate(i) },
		func(k Kickback) string { return ks.Normalize(k.EntityKey) },
		"entity_key must be unique within the result")
}

func (r *GateResult) validateEncodedSize() error {
	encoded, err := json.Marshal(r)
	if err != nil {
		return newValidationError("", ErrorClassShape, "could not be canonically encoded")
	}
	if len(encoded) > MaxTotalBytes {
		return newValidationError("", ErrorClassBounds, "must be at most "+strconv.Itoa(MaxTotalBytes)+" bytes canonically encoded")
	}
	return nil
}

func (f Finding) validate(index int) error {
	prefix := fmt.Sprintf("findings[%d]", index)
	if err := boundedFields(prefix,
		textField{"severity", f.Severity, IdentityMaxBytes},
		textField{"class_key", f.ClassKey, IdentityMaxBytes},
		textField{"class_statement", f.ClassStatement, SummaryMaxBytes},
		textField{"fingerprint", f.Fingerprint, IdentityMaxBytes}); err != nil {
		return err
	}
	if err := boundedList(prefix+".affected_ids", f.AffectedIDs, IdentityMaxBytes); err != nil {
		return err
	}
	if err := boundedList(prefix+".evidence_pointers", f.EvidencePointers, PointerMaxBytes); err != nil {
		return err
	}
	if err := f.validateReviewFindingIDs(prefix + ".review_finding_ids"); err != nil {
		return err
	}
	return f.validateDisposition(prefix)
}

func (f Finding) validateReviewFindingIDs(field string) error {
	return uniqueItems(field, f.ReviewFindingIDs,
		func(i int, id string) error {
			return boundedText(fmt.Sprintf("%s[%d]", field, i), id, 1, IdentityMaxBytes)
		},
		func(id string) string { return id },
		"entries must be unique within the finding")
}

func (f Finding) validateDisposition(prefix string) error {
	switch f.Disposition {
	case DispositionOpen, DispositionFixed, DispositionAlreadyDispositioned, DispositionSeverityConflict, DispositionNotReproducible:
	default:
		return newValidationError(prefix+".disposition", ErrorClassSchema, "must be one of open, fixed, already_dispositioned, severity_conflict, not_reproducible")
	}
	requiresPointer := f.Disposition == DispositionAlreadyDispositioned || f.Disposition == DispositionSeverityConflict
	if !requiresPointer {
		return optionalText(prefix+".disposition_pointer", f.DispositionPointer, PointerMaxBytes)
	}
	if err := boundedText(prefix+".disposition_pointer", f.DispositionPointer, 1, PointerMaxBytes); err != nil {
		return newValidationError(prefix+".disposition_pointer", ErrorClassSchema, "is required and must point to a durable decision when disposition is already_dispositioned or severity_conflict")
	}
	return nil
}

func (k Kickback) validate(index int) error {
	// target_status is opaque here: only bounded-text shape is checked. See
	// the package doc comment — workflow membership validation against the
	// target entity's configured outcomes is deferred to the persistence
	// coordinator (REQ-F-002).
	return boundedFields(fmt.Sprintf("kickbacks[%d]", index),
		textField{"entity_key", k.EntityKey, IdentityMaxBytes},
		textField{"target_status", k.TargetStatus, IdentityMaxBytes},
		textField{"reason", k.Reason, SummaryMaxBytes})
}
