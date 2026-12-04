// A comparable digest of the evidence behind one applied failure route (B092).
// Nothing here rewrites the persisted evidence.

package runner

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"slices"
	"strings"

	"github.com/jwwelbor/shark-task-manager/internal/gateresult"
)

const reworkEvidenceVersion = "rework-evidence/v1"

const parentTriageKind = "bug_parent_triage_observation"

// gateEvidenceDigest identifies a validated structured result: its semantic
// fields and the route it took, independent of ordering, line endings and the
// per-stage run directory of the parent's triage observation.
func gateEvidenceDigest(envelope []byte, route reworkRoute, runID string) (string, error) {
	var body struct {
		GateResult any              `json:"gate_result"`
		Evidence   []map[string]any `json:"evidence"`
	}
	decoder := json.NewDecoder(bytes.NewReader(envelope))
	decoder.UseNumber()
	if err := decoder.Decode(&body); err != nil {
		return "", fmt.Errorf("read rework evidence: %w", err)
	}
	refs := make([]any, 0, len(body.Evidence))
	for _, ref := range body.Evidence {
		normalized, err := normalizeEvidenceRef(ref, runID)
		if err != nil {
			return "", err
		}
		refs = append(refs, normalized)
	}
	result, err := normalizeGateResult(body.GateResult)
	if err != nil {
		return "", fmt.Errorf("normalize rework result: %w", err)
	}
	if refs, err = sortedByEncoding(refs); err != nil {
		return "", fmt.Errorf("order rework evidence: %w", err)
	}
	return digestEvidence(route, map[string]any{"gate_result": result, "evidence": refs})
}

// normalizeEvidenceRef keeps every field of a reference. Counts and skip lists
// keep their order.
func normalizeEvidenceRef(ref map[string]any, runID string) (map[string]any, error) {
	out := map[string]any{}
	for name, value := range ref {
		out[name] = normalizeText(value)
	}
	if out["kind"] != parentTriageKind {
		return out, nil
	}
	summary, _ := out["summary"].(string)
	if !strings.HasPrefix(summary, "sha256:") || len(summary) != len("sha256:")+2*sha256.Size {
		return nil, fmt.Errorf("parent triage observation has no content digest")
	}
	if _, err := hex.DecodeString(strings.TrimPrefix(summary, "sha256:")); err != nil {
		return nil, fmt.Errorf("parent triage observation has an invalid content digest")
	}
	pointer, _ := out["pointer"].(string)
	out["pointer"] = strings.Replace(pointer, "/"+runID+"/", "/", 1)
	return out, nil
}

// normalizeText canonicalizes line endings in every string of a JSON value.
func normalizeText(value any) any {
	switch typed := value.(type) {
	case string:
		return strings.ReplaceAll(typed, "\r\n", "\n")
	case []any:
		out := make([]any, len(typed))
		for i, item := range typed {
			out[i] = normalizeText(item)
		}
		return out
	case map[string]any:
		out := make(map[string]any, len(typed))
		for name, item := range typed {
			out[name] = normalizeText(item)
		}
		return out
	default:
		return value
	}
}

// normalizeGateResult sorts only the arrays that represent sets. It preserves
// the order of ordered instructions, kickbacks, sweep instances, and impact
// records while normalizing set-like finding IDs and evidence pointers.
func normalizeGateResult(value any) (any, error) {
	encoded, err := json.Marshal(value)
	if err != nil {
		return nil, err
	}
	result, err := gateresult.Decode(encoded)
	if err != nil {
		return nil, err
	}
	for i := range result.Findings {
		slices.Sort(result.Findings[i].AffectedIDs)
		slices.Sort(result.Findings[i].EvidencePointers)
	}
	slices.SortFunc(result.Findings, func(a, b gateresult.Finding) int {
		aJSON, _ := json.Marshal(a)
		bJSON, _ := json.Marshal(b)
		return bytes.Compare(aJSON, bJSON)
	})
	canonical, err := json.Marshal(result)
	if err != nil {
		return nil, err
	}
	var normalized any
	decoder := json.NewDecoder(bytes.NewReader(canonical))
	decoder.UseNumber()
	if err := decoder.Decode(&normalized); err != nil {
		return nil, err
	}
	return normalizeText(normalized), nil
}

// sortedByEncoding orders values by their canonical JSON, whose map keys
// encoding/json already sorts.
func sortedByEncoding(values []any) ([]any, error) {
	type entry struct {
		encoded []byte
		value   any
	}
	entries := make([]entry, len(values))
	for i, value := range values {
		encoded, err := json.Marshal(value)
		if err != nil {
			return nil, err
		}
		entries[i] = entry{encoded, value}
	}
	slices.SortFunc(entries, func(a, b entry) int { return bytes.Compare(a.encoded, b.encoded) })
	out := make([]any, len(entries))
	for i, e := range entries {
		out[i] = e.value
	}
	return out, nil
}

// replyEvidenceDigest identifies a legacy reply: all of its text except the
// token that selected the outcome.
func replyEvidenceDigest(reply string, route reworkRoute) (string, error) {
	lines := strings.Split(strings.TrimSpace(strings.ReplaceAll(reply, "\r\n", "\n")), "\n")
	for i := range lines {
		lines[i] = strings.TrimRight(lines[i], " \t\r")
	}
	lines, err := withoutOutcomeToken(lines)
	if err != nil {
		return "", err
	}
	return digestEvidence(route, map[string]any{"reply": strings.TrimSpace(strings.Join(lines, "\n"))})
}

// withoutOutcomeToken removes the last bare outcome line or, when there is
// none, the outcome field of the final JSON line, keeping its other fields.
func withoutOutcomeToken(lines []string) ([]string, error) {
	for i := len(lines) - 1; i >= 0; i-- {
		if _, bare, err := outcomeFromLines(lines[i]); err == nil && bare {
			return slices.Delete(lines, i, i+1), nil
		}
	}
	last := len(lines) - 1
	var fields map[string]json.RawMessage
	if err := json.Unmarshal([]byte(strings.TrimSpace(lines[last])), &fields); err != nil {
		return nil, fmt.Errorf("read rework reply outcome: %w", err)
	}
	delete(fields, "outcome")
	if len(fields) == 0 {
		return lines[:last], nil
	}
	rest, err := json.Marshal(fields)
	if err != nil {
		return nil, fmt.Errorf("encode rework reply fields: %w", err)
	}
	lines[last] = string(rest)
	return lines, nil
}

func digestEvidence(route reworkRoute, content map[string]any) (string, error) {
	content["version"] = reworkEvidenceVersion
	content["outcome"] = route.outcome
	content["role"] = route.role
	content["target"] = route.configured
	content["applied_target"] = route.applied
	encoded, err := json.Marshal(content)
	if err != nil {
		return "", fmt.Errorf("encode rework evidence: %w", err)
	}
	sum := sha256.Sum256(encoded)
	return hex.EncodeToString(sum[:]), nil
}
