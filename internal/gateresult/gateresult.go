// Package gateresult implements the I-02 GateResult v1 model: the worker-owned
// nested payload of the canonical `kind: final` worker-control envelope,
// carrying gate-specific findings and kickbacks. See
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
// Kickback.TargetStatus is optional and intentionally validated here only as
// bounded text when provided. When omitted, the persistence coordinator derives
// the target status server-side from the target entity's workflow rework route;
// when provided, it is validated against the target entity's configured
// workflow outcomes before a transition is applied.
package gateresult

import (
	"bytes"
	"encoding/json"
	"fmt"
	"strconv"
	"strings"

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

// SeverityBlocker is the finding severity value that represents a blocking defect.
// Non-blocking findings (e.g. "non-blocker") are excluded from rework blocker sets.
const SeverityBlocker = "blocker"

var nonBlockingSeverities = map[string]struct{}{
	"non-blocker":   {},
	"non_blocker":   {},
	"nonblocker":    {},
	"medium":        {},
	"moderate":      {},
	"minor":         {},
	"low":           {},
	"nit":           {},
	"info":          {},
	"informational": {},
	"warning":       {},
}

// IsBlockingSeverity reports whether severity represents a blocking finding.
// Empty/whitespace values return false (and are rejected upstream by Finding
// validation and note decoding). Recognized non-blocking severities return
// false; canonical blocking values ("blocker", "blocking", "critical", "high",
// "major") and any unrecognized non-empty value fail closed by returning true.
func IsBlockingSeverity(severity string) bool {
	s := strings.ToLower(strings.TrimSpace(severity))
	if s == "" {
		return false
	}
	_, nonBlocking := nonBlockingSeverities[s]
	return !nonBlocking
}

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

// Kickback is one I-02 kickback directive. TargetStatus is optional; when
// omitted, the persistence coordinator derives it from the target entity's
// workflow rework route.
type Kickback struct {
	EntityKey    string `json:"entity_key"`
	TargetStatus string `json:"target_status,omitempty"`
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
}

// GateResult is the I-02 GateResult v1 nested payload. Entity, source status,
// observed gate, outer configured outcome, and outer evidence are
// deliberately absent (they are parent-observed, owned by the outer
// worker-control envelope).
//
// RemediationSweeps and ChangeImpacts are retained as optional ignored slices
// so DisallowUnknownFields() does not reject in-flight workers still emitting
// them during the deprecation cycle.
type GateResult struct {
	SchemaVersion     int               `json:"schema_version"`
	Summary           string            `json:"summary"`
	Findings          []Finding         `json:"findings,omitempty"`
	Kickbacks         []Kickback        `json:"kickbacks,omitempty"`
	RemediationSweeps []json.RawMessage `json:"remediation_sweeps,omitempty"`
	ChangeImpacts     []json.RawMessage `json:"change_impacts,omitempty"`
	NoKickbackReason  string            `json:"no_kickback_reason,omitempty"`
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

// rejectDuplicateKeys walks the raw JSON token stream and rejects a document
// that repeats a key within the same JSON object, at any nesting depth.
// encoding/json.Unmarshal silently accepts a duplicate key (the last value
// wins) which would let a hostile or malformed second value for, say,
// schema_version or a nested finding's severity slip past every
// field-level check in this package undetected. REQ-F-001 requires
// rejecting duplicate envelopes; this closes that gap at the token level
// before any typed decoding happens.
func rejectDuplicateKeys(data []byte) error {
	dec := json.NewDecoder(bytes.NewReader(data))
	tok, err := dec.Token()
	if err != nil {
		// Malformed JSON is reported by the typed decode that follows.
		return nil
	}
	return walkDuplicateKeys(dec, tok)
}

// walkDuplicateKeys checks tok (already read from dec) and, if it opens an
// object or array, recurses into dec to check every nested value as well.
// Any decode error encountered while walking is deliberately swallowed: the
// typed decode that runs after this pass is the single source of truth for
// shape/malformed-JSON errors, so this pass only ever reports duplicate keys.
func walkDuplicateKeys(dec *json.Decoder, tok json.Token) error {
	delim, ok := tok.(json.Delim)
	if !ok {
		return nil
	}
	switch delim {
	case '{':
		return walkDuplicateKeysObject(dec)
	case '[':
		return walkDuplicateKeysArray(dec)
	default:
		return nil
	}
}

func walkDuplicateKeysObject(dec *json.Decoder) error {
	seen := make(map[string]struct{})
	for dec.More() {
		keyTok, err := dec.Token()
		if err != nil {
			return nil
		}
		key, ok := keyTok.(string)
		if !ok {
			return nil
		}
		if _, exists := seen[key]; exists {
			return newValidationError(key, ErrorClassDuplicate, "must not appear more than once in the same JSON object")
		}
		seen[key] = struct{}{}

		valTok, err := dec.Token()
		if err != nil {
			return nil
		}
		if err := walkDuplicateKeys(dec, valTok); err != nil {
			return err
		}
	}
	if _, err := dec.Token(); err != nil { // consume closing '}'
		return nil
	}
	return nil
}

func walkDuplicateKeysArray(dec *json.Decoder) error {
	for dec.More() {
		tok, err := dec.Token()
		if err != nil {
			return nil
		}
		if err := walkDuplicateKeys(dec, tok); err != nil {
			return err
		}
	}
	if _, err := dec.Token(); err != nil { // consume closing ']'
		return nil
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
	if err := r.validateFindings(); err != nil {
		return err
	}
	if err := r.validateKickbacks(); err != nil {
		return err
	}
	if r.NoKickbackReason != "" {
		if err := boundedText("no_kickback_reason", r.NoKickbackReason, 1, SummaryMaxBytes); err != nil {
			return err
		}
	}
	return r.validateEncodedSize()
}

func (r *GateResult) validateFindings() error {
	if err := boundCollection("findings", len(r.Findings)); err != nil {
		return err
	}
	seen := make(map[string]struct{}, len(r.Findings))
	for i, f := range r.Findings {
		if err := f.validate(i); err != nil {
			return err
		}
		if _, exists := seen[f.Fingerprint]; exists {
			return newValidationError("findings", ErrorClassDuplicate, "fingerprint must be unique within the result")
		}
		seen[f.Fingerprint] = struct{}{}
	}
	return nil
}

func (r *GateResult) validateKickbacks() error {
	if err := boundCollection("kickbacks", len(r.Kickbacks)); err != nil {
		return err
	}
	ks := keys.NewKeyService()
	seen := make(map[string]struct{}, len(r.Kickbacks))
	for i, k := range r.Kickbacks {
		if err := k.validate(i); err != nil {
			return err
		}
		canonical := ks.Normalize(k.EntityKey)
		if _, exists := seen[canonical]; exists {
			return newValidationError("kickbacks", ErrorClassDuplicate, "entity_key must be unique within the result")
		}
		seen[canonical] = struct{}{}
	}
	return nil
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
	if err := f.validateCoreFields(prefix); err != nil {
		return err
	}
	if err := validateBoundedSlice(prefix+".affected_ids", f.AffectedIDs, IdentityMaxBytes); err != nil {
		return err
	}
	if err := validateBoundedSlice(prefix+".evidence_pointers", f.EvidencePointers, PointerMaxBytes); err != nil {
		return err
	}
	return f.validateDisposition(prefix)
}

func (f Finding) validateCoreFields(prefix string) error {
	for _, fld := range []struct {
		name string
		val  string
		max  int
	}{
		{".severity", f.Severity, IdentityMaxBytes},
		{".class_key", f.ClassKey, IdentityMaxBytes},
		{".class_statement", f.ClassStatement, SummaryMaxBytes},
		{".fingerprint", f.Fingerprint, IdentityMaxBytes},
	} {
		if err := boundedText(prefix+fld.name, fld.val, 1, fld.max); err != nil {
			return err
		}
	}
	return nil
}

func validateBoundedSlice(field string, items []string, maxBytes int) error {
	if err := boundCollection(field, len(items)); err != nil {
		return err
	}
	for i, item := range items {
		if err := boundedText(fmt.Sprintf("%s[%d]", field, i), item, 1, maxBytes); err != nil {
			return err
		}
	}
	return nil
}

func (f Finding) validateDisposition(prefix string) error {
	switch f.Disposition {
	case DispositionOpen, DispositionFixed, DispositionAlreadyDispositioned, DispositionSeverityConflict, DispositionNotReproducible:
	default:
		return newValidationError(prefix+".disposition", ErrorClassSchema, "must be one of open, fixed, already_dispositioned, severity_conflict, not_reproducible")
	}
	requiresPointer := f.Disposition == DispositionAlreadyDispositioned || f.Disposition == DispositionSeverityConflict
	if requiresPointer {
		if err := boundedText(prefix+".disposition_pointer", f.DispositionPointer, 1, PointerMaxBytes); err != nil {
			return newValidationError(prefix+".disposition_pointer", ErrorClassSchema, "is required and must point to a durable decision when disposition is already_dispositioned or severity_conflict")
		}
	} else if f.DispositionPointer != "" {
		if err := boundedText(prefix+".disposition_pointer", f.DispositionPointer, 1, PointerMaxBytes); err != nil {
			return err
		}
	}
	return nil
}

func (k Kickback) validate(index int) error {
	prefix := fmt.Sprintf("kickbacks[%d]", index)
	if err := boundedText(prefix+".entity_key", k.EntityKey, 1, IdentityMaxBytes); err != nil {
		return err
	}
	// target_status is optional; when provided, only bounded-text shape is
	// checked here. Workflow membership validation against the target entity's
	// configured outcomes (or server-side derivation when omitted) is deferred
	// to the persistence coordinator (REQ-F-002).
	if k.TargetStatus != "" {
		if err := boundedText(prefix+".target_status", k.TargetStatus, 1, IdentityMaxBytes); err != nil {
			return err
		}
	}
	if err := boundedText(prefix+".reason", k.Reason, 1, SummaryMaxBytes); err != nil {
		return err
	}
	return nil
}

func boundCollection(field string, n int) error {
	if n > MaxCollectionItems {
		return newValidationError(field, ErrorClassBounds, "must contain at most "+strconv.Itoa(MaxCollectionItems)+" entries")
	}
	return nil
}
