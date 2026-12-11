package gaterun

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"

	"github.com/jwwelbor/shark-task-manager/internal/checkout"
	"github.com/jwwelbor/shark-task-manager/internal/jsonguard"
)

// ComputeOperationDigest computes the REQ-F-003 operation digest: SHA-256
// over canonical JSON containing the stable bound identity (entity key,
// entity type, source status, gate) and the validated envelope, with object
// keys lexicographically sorted and arrays left in contract (input) order.
//
// envelope is accepted as opaque already-validated JSON bytes (the accepted
// GateResult envelope, or any other structured payload a future caller
// digests) rather than a typed struct, so this package never needs to import
// internal/gateresult.
func ComputeOperationDigest(entityKey, entityType, sourceStatus, gate string, envelope json.RawMessage) (string, error) {
	var envelopeValue interface{}
	if err := jsonguard.Unmarshal(envelope, &envelopeValue); err != nil {
		return "", fmt.Errorf("gaterun: decode envelope for digest: %w", err)
	}

	payload := map[string]interface{}{
		"entity_key":    entityKey,
		"entity_type":   entityType,
		"source_status": sourceStatus,
		"gate":          gate,
		"envelope":      envelopeValue,
	}

	canonical, err := canonicalJSON(payload)
	if err != nil {
		return "", fmt.Errorf("gaterun: canonicalize digest payload: %w", err)
	}

	sum := sha256.Sum256(canonical)
	return hex.EncodeToString(sum[:]), nil
}

// ComputeBoundOperationDigest additionally binds parent-selected plan
// provenance when present. Existing non-plan operations retain their digest.
func ComputeBoundOperationDigest(entityKey, entityType, sourceStatus, gate string, envelope json.RawMessage, planRoot, planCommit, planBlob string) (string, error) {
	base, err := ComputeOperationDigest(entityKey, entityType, sourceStatus, gate, envelope)
	if err != nil {
		return "", err
	}
	if planRoot == "" && planCommit == "" && planBlob == "" {
		return base, nil
	}
	if planRoot == "" || planCommit == "" || planBlob == "" {
		return "", fmt.Errorf("gaterun: incomplete plan provenance")
	}
	payload, err := canonicalJSON(map[string]interface{}{"operation_digest": base, "plan_root": planRoot, "plan_commit": planCommit, "plan_blob": planBlob})
	if err != nil {
		return "", err
	}
	sum := sha256.Sum256(payload)
	return hex.EncodeToString(sum[:]), nil
}

// BindSelectedCheckout folds a selected non-bug checkout binding into an
// operation digest so the same envelope submitted for a different checkout
// registration is a different operation. Any evidence root that is not a
// checkout binding (empty means the parent project; bug runs store a path)
// leaves the digest unchanged, so pre-change identities keep their digest.
func BindSelectedCheckout(digest, evidenceRoot string) (string, error) {
	if !checkout.IsEncoded(evidenceRoot) {
		return digest, nil
	}
	payload, err := canonicalJSON(map[string]interface{}{"operation_digest": digest, "checkout_binding": evidenceRoot})
	if err != nil {
		return "", err
	}
	sum := sha256.Sum256(payload)
	return hex.EncodeToString(sum[:]), nil
}

// canonicalJSON encodes v deterministically: encoding/json already sorts
// map[string]interface{} keys lexicographically on marshal, and preserves
// array/slice order verbatim, so the only extra care needed is disabling
// HTML-escaping (so byte-identical logical content always digests
// identically regardless of what characters it contains) and trimming the
// trailing newline json.Encoder appends.
func canonicalJSON(v interface{}) ([]byte, error) {
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	if err := enc.Encode(v); err != nil {
		return nil, err
	}
	return bytes.TrimRight(buf.Bytes(), "\n"), nil
}
