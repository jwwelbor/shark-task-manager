package gateresult

import (
	"encoding/json"
	"strings"
	"testing"
)

// validPayload returns a canonical, schema-valid GateResult v1 JSON document.
// Each test mutates a copy so failures are isolated to the field under test.
func validPayload() map[string]interface{} {
	return map[string]interface{}{
		"schema_version": 1,
		"summary":        "code review found two findings",
		"findings": []interface{}{
			map[string]interface{}{
				"severity":        "major",
				"class_key":       "missing-input-validation",
				"class_statement": "Handlers accept unbounded free text without a length check",
				"fingerprint":     "fp-001",
				"disposition":     "open",
			},
		},
		"kickbacks": []interface{}{
			map[string]interface{}{
				"entity_key":    "T-E34-F05-002",
				"target_status": "todo",
				"reason":        "Missing input validation must be fixed before merge",
			},
		},
	}
}

func encode(t *testing.T, payload map[string]interface{}) []byte {
	t.Helper()
	data, err := json.Marshal(payload)
	if err != nil {
		t.Fatalf("marshal fixture: %v", err)
	}
	return data
}

func TestDecode_ValidPayloadAccepted(t *testing.T) {
	result, err := Decode(encode(t, validPayload()))
	if err != nil {
		t.Fatalf("expected valid payload to decode, got error: %v", err)
	}
	if result.SchemaVersion != 1 {
		t.Fatalf("expected schema_version 1, got %d", result.SchemaVersion)
	}
	if len(result.Findings) != 1 || len(result.Kickbacks) != 1 {
		t.Fatalf("expected one finding and one kickback, got %d findings, %d kickbacks", len(result.Findings), len(result.Kickbacks))
	}
}

func TestDecode_SchemaVersion(t *testing.T) {
	cases := []struct {
		name    string
		version interface{}
		wantErr bool
	}{
		{"exactly one accepted", 1, false},
		{"zero rejected", 0, true},
		{"two rejected as unknown version", 2, true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			payload := validPayload()
			payload["schema_version"] = tc.version
			_, err := Decode(encode(t, payload))
			if tc.wantErr && err == nil {
				t.Fatalf("expected error for schema_version=%v", tc.version)
			}
			if !tc.wantErr && err != nil {
				t.Fatalf("expected no error for schema_version=%v, got %v", tc.version, err)
			}
		})
	}
}

func TestDecode_SummaryBounds(t *testing.T) {
	cases := []struct {
		name    string
		length  int
		wantErr bool
	}{
		{"limit-1 accepted", SummaryMaxBytes - 1, false},
		{"limit accepted", SummaryMaxBytes, false},
		{"limit+1 rejected", SummaryMaxBytes + 1, true},
		{"empty rejected", 0, true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			payload := validPayload()
			payload["summary"] = strings.Repeat("a", tc.length)
			_, err := Decode(encode(t, payload))
			if tc.wantErr && err == nil {
				t.Fatalf("expected error for summary length %d", tc.length)
			}
			if !tc.wantErr && err != nil {
				t.Fatalf("expected no error for summary length %d, got %v", tc.length, err)
			}
		})
	}
}

func TestDecode_CollectionBounds(t *testing.T) {
	buildFindings := func(n int) []interface{} {
		findings := make([]interface{}, 0, n)
		for i := 0; i < n; i++ {
			findings = append(findings, map[string]interface{}{
				"severity":        "minor",
				"class_key":       "class",
				"class_statement": "statement",
				"fingerprint":     stringsRepeatUnique("fp-", i),
				"disposition":     "fixed",
			})
		}
		return findings
	}
	cases := []struct {
		name    string
		count   int
		wantErr bool
	}{
		{"limit-1 accepted", MaxCollectionItems - 1, false},
		{"limit accepted", MaxCollectionItems, false},
		{"limit+1 rejected", MaxCollectionItems + 1, true},
		{"empty accepted", 0, false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			payload := validPayload()
			payload["findings"] = buildFindings(tc.count)
			_, err := Decode(encode(t, payload))
			if tc.wantErr && err == nil {
				t.Fatalf("expected error for findings count %d", tc.count)
			}
			if !tc.wantErr && err != nil {
				t.Fatalf("expected no error for findings count %d, got %v", tc.count, err)
			}
		})
	}
}

func stringsRepeatUnique(prefix string, i int) string {
	return prefix + string(rune('a'+(i%26))) + string(rune('A'+((i/26)%26)))
}

func TestDecode_AggregateSizeBound(t *testing.T) {
	payload := validPayload()
	// Every field individually stays within its own bound, and every
	// collection stays within the 100-entry cap, but the combination
	// (100 findings x 2 max-size evidence pointers each, plus max-size
	// class_statement) blows the 256 KiB canonical aggregate bound.
	findings := make([]interface{}, 0, MaxCollectionItems)
	for i := 0; i < MaxCollectionItems; i++ {
		findings = append(findings, map[string]interface{}{
			"severity":        "minor",
			"class_key":       "class",
			"class_statement": strings.Repeat("b", SummaryMaxBytes),
			"fingerprint":     stringsRepeatUnique("agg-", i),
			"disposition":     "fixed",
			"evidence_pointers": []interface{}{
				strings.Repeat("p", PointerMaxBytes),
				strings.Repeat("q", PointerMaxBytes),
			},
		})
	}
	payload["findings"] = findings
	_, err := Decode(encode(t, payload))
	if err == nil {
		t.Fatalf("expected aggregate size bound to reject oversized result")
	}
}

func TestDecode_DuplicateFindingFingerprintRejected(t *testing.T) {
	payload := validPayload()
	finding := map[string]interface{}{
		"severity":        "minor",
		"class_key":       "class",
		"class_statement": "statement",
		"fingerprint":     "dup-fp",
		"disposition":     "fixed",
	}
	payload["findings"] = []interface{}{finding, finding}
	if _, err := Decode(encode(t, payload)); err == nil {
		t.Fatalf("expected duplicate finding fingerprint to be rejected")
	}
}

func TestDecode_DuplicateKickbackEntityKeyRejected(t *testing.T) {
	payload := validPayload()
	kickback := map[string]interface{}{
		"entity_key":    "T-E34-F05-002",
		"target_status": "todo",
		"reason":        "dup",
	}
	payload["kickbacks"] = []interface{}{kickback, kickback}
	if _, err := Decode(encode(t, payload)); err == nil {
		t.Fatalf("expected duplicate kickback entity_key to be rejected")
	}
}

func TestDecode_AliasedDuplicateKickbackEntityKeyRejected(t *testing.T) {
	// code-review round 12: raw string equality on entity_key let two
	// textually-different aliases of the SAME real entity ("T-E34-F05-002"
	// and its short form "E34-F05-002") both pass Validate()'s dedup check,
	// each getting its own independently-applied kickback transition on one
	// real entity within a single gate result. keys.KeyService.Normalize
	// folds the short/T-prefixed task alias pair to the same canonical form,
	// so this syntactic-layer dedup must reject it -- matching
	// ValidateRole's main-entity-kickback alias handling.
	payload := validPayload()
	payload["kickbacks"] = []interface{}{
		map[string]interface{}{
			"entity_key":    "T-E34-F05-002",
			"target_status": "todo",
			"reason":        "first",
		},
		map[string]interface{}{
			"entity_key":    "E34-F05-002",
			"target_status": "todo",
			"reason":        "second",
		},
	}
	if _, err := Decode(encode(t, payload)); err == nil {
		t.Fatalf("expected aliased duplicate kickback entity_key (short-form vs T-prefixed) to be rejected")
	}
}

func TestDecode_OptionalRemediationSweepsAndChangeImpactsIgnored(t *testing.T) {
	t.Run("arbitrary legacy sweep and impact payloads accepted without mandatory validation", func(t *testing.T) {
		payload := validPayload()
		payload["remediation_sweeps"] = []interface{}{
			map[string]interface{}{"class_key": "legacy-sweep", "status": "open"},
			map[string]interface{}{"arbitrary": 123},
		}
		payload["change_impacts"] = []interface{}{
			map[string]interface{}{"source_kind": "adr", "partial": true},
		}
		result, err := Decode(encode(t, payload))
		if err != nil {
			t.Fatalf("expected deprecated remediation_sweeps/change_impacts to be accepted and ignored, got: %v", err)
		}
		if len(result.RemediationSweeps) != 2 || len(result.ChangeImpacts) != 1 {
			t.Fatalf("expected raw slices preserved on struct, got sweeps=%d impacts=%d", len(result.RemediationSweeps), len(result.ChangeImpacts))
		}
	})

	t.Run("omitted or empty slices accepted", func(t *testing.T) {
		payload := validPayload()
		delete(payload, "remediation_sweeps")
		delete(payload, "change_impacts")
		if _, err := Decode(encode(t, payload)); err != nil {
			t.Fatalf("expected omitted sweeps/impacts to be accepted, got: %v", err)
		}
		payload["remediation_sweeps"] = []interface{}{}
		payload["change_impacts"] = []interface{}{}
		if _, err := Decode(encode(t, payload)); err != nil {
			t.Fatalf("expected empty sweeps/impacts to be accepted, got: %v", err)
		}
	})
}

func TestDecode_KickbackTargetStatusOptional(t *testing.T) {
	t.Run("omitted target_status accepted", func(t *testing.T) {
		payload := validPayload()
		payload["kickbacks"] = []interface{}{
			map[string]interface{}{
				"entity_key": "T-E34-F05-002",
				"reason":     "server-derived target",
			},
		}
		result, err := Decode(encode(t, payload))
		if err != nil {
			t.Fatalf("expected omitted kickback target_status to be accepted, got: %v", err)
		}
		if result.Kickbacks[0].TargetStatus != "" {
			t.Fatalf("expected empty TargetStatus, got %q", result.Kickbacks[0].TargetStatus)
		}
	})

	t.Run("empty target_status accepted", func(t *testing.T) {
		payload := validPayload()
		payload["kickbacks"] = []interface{}{
			map[string]interface{}{
				"entity_key":    "T-E34-F05-002",
				"target_status": "",
				"reason":        "server-derived target",
			},
		}
		if _, err := Decode(encode(t, payload)); err != nil {
			t.Fatalf("expected empty kickback target_status to be accepted, got: %v", err)
		}
	})

	t.Run("explicit oversized target_status rejected", func(t *testing.T) {
		payload := validPayload()
		payload["kickbacks"] = []interface{}{
			map[string]interface{}{
				"entity_key":    "T-E34-F05-002",
				"target_status": strings.Repeat("s", IdentityMaxBytes+1),
				"reason":        "oversized target",
			},
		}
		if _, err := Decode(encode(t, payload)); err == nil {
			t.Fatalf("expected oversized explicit target_status to be rejected")
		}
	})
}

func TestDecode_DuplicateJSONKeyRejected(t *testing.T) {
	// REQ-F-001 requires rejecting duplicate envelopes. Standard
	// encoding/json.Unmarshal silently accepts a duplicate object key
	// (last one wins), which lets a second, conflicting value for a field
	// like schema_version or summary slip past every other check in this
	// package undetected. This must be rejected at decode time regardless
	// of whether the duplicate values happen to also be individually valid.
	cases := map[string]string{
		"top-level duplicate summary":                  `{"schema_version":1,"summary":"first summary value","summary":"second summary value"}`,
		"top-level duplicate schema_version":           `{"schema_version":1,"schema_version":1,"summary":"a valid summary"}`,
		"duplicate gate_result-shaped key":             `{"schema_version":1,"summary":"ok","summary":"ok"}`,
		"duplicate key inside a nested finding object": `{"schema_version":1,"summary":"ok","findings":[{"severity":"minor","severity":"major","class_key":"k","class_statement":"s","fingerprint":"fp","disposition":"open"}]}`,
	}
	for name, raw := range cases {
		t.Run(name, func(t *testing.T) {
			if _, err := Decode([]byte(raw)); err == nil {
				t.Fatalf("expected duplicate JSON key to be rejected: %s", raw)
			}
		})
	}
}

func TestDecode_UnknownTopLevelFieldRejected(t *testing.T) {
	// This is the "second envelope"/alias case: gate, outcome, and evidence are
	// deliberately owned by the outer worker-control envelope and must never
	// be accepted as GateResult fields (architecture.md I-02).
	for _, alias := range []string{"gate", "outcome", "evidence", "recommended_outcome"} {
		t.Run(alias, func(t *testing.T) {
			payload := validPayload()
			payload[alias] = "unexpected"
			if _, err := Decode(encode(t, payload)); err == nil {
				t.Fatalf("expected unknown top-level field %q to be rejected", alias)
			}
		})
	}
}

func TestDecode_MalformedTopLevelShapeRejected(t *testing.T) {
	cases := map[string]string{
		"array":         `[]`,
		"string":        `"not an object"`,
		"number":        `42`,
		"truncated":     `{"schema_version":1,`,
		"trailing_data": `{"schema_version":1,"summary":"ok"} {}`,
	}
	for name, raw := range cases {
		t.Run(name, func(t *testing.T) {
			if _, err := Decode([]byte(raw)); err == nil {
				t.Fatalf("expected malformed shape %q to be rejected", name)
			}
		})
	}
}

func TestDecode_ForbiddenCredentialContentRejected(t *testing.T) {
	cases := []string{
		"password=hunter2 was used to reproduce this",
		"Authorization: Bearer abc123",
		"api_key leaked in logs",
	}
	for _, summary := range cases {
		t.Run(summary, func(t *testing.T) {
			payload := validPayload()
			payload["summary"] = summary
			if _, err := Decode(encode(t, payload)); err == nil {
				t.Fatalf("expected forbidden content in summary to be rejected: %q", summary)
			}
		})
	}
}

func TestDecode_FindingDispositionEnum(t *testing.T) {
	valid := []string{"open", "fixed", "already_dispositioned", "severity_conflict", "not_reproducible"}
	for _, d := range valid {
		t.Run("valid_"+d, func(t *testing.T) {
			payload := validPayload()
			finding := payload["findings"].([]interface{})[0].(map[string]interface{})
			finding["disposition"] = d
			if d == "already_dispositioned" || d == "severity_conflict" {
				finding["disposition_pointer"] = "docs/decisions/DEC-001.md"
			}
			if _, err := Decode(encode(t, payload)); err != nil {
				t.Fatalf("expected disposition %q to be accepted, got %v", d, err)
			}
		})
	}
	t.Run("unknown_rejected", func(t *testing.T) {
		payload := validPayload()
		finding := payload["findings"].([]interface{})[0].(map[string]interface{})
		finding["disposition"] = "wontfix"
		if _, err := Decode(encode(t, payload)); err == nil {
			t.Fatalf("expected unknown disposition to be rejected")
		}
	})
}

func TestDecode_DispositionPointerRequiredForCitedDecisions(t *testing.T) {
	for _, d := range []string{"already_dispositioned", "severity_conflict"} {
		t.Run(d, func(t *testing.T) {
			payload := validPayload()
			finding := payload["findings"].([]interface{})[0].(map[string]interface{})
			finding["disposition"] = d
			delete(finding, "disposition_pointer")
			if _, err := Decode(encode(t, payload)); err == nil {
				t.Fatalf("expected missing disposition_pointer to be rejected for disposition %q", d)
			}
		})
	}
}

func TestDecode_NoKickbackReasonBoundedWhenPresent(t *testing.T) {
	payload := validPayload()
	payload["kickbacks"] = []interface{}{}
	payload["no_kickback_reason"] = strings.Repeat("c", SummaryMaxBytes+1)
	if _, err := Decode(encode(t, payload)); err == nil {
		t.Fatalf("expected oversized no_kickback_reason to be rejected")
	}
}

func TestValidateRole_SelfTargetNormalizationTechDebtAndIdea(t *testing.T) {
	cases := []struct {
		name     string
		mainKey  string
		kickback string
	}{
		{name: "tech_debt lowercase alias", mainKey: "TD-001", kickback: "td-001"},
		{name: "idea lowercase alias", mainKey: "I-2026-01-01-01", kickback: "i-2026-01-01-01"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			res := &GateResult{
				SchemaVersion: SchemaVersion1,
				Summary:       "rework required",
				Kickbacks:     []Kickback{{EntityKey: tc.kickback, Reason: "self-target"}},
			}
			if err := ValidateRole(RoleKickbackRework, res, tc.mainKey); err == nil {
				t.Fatalf("expected self-target kickback %q for main entity %q to be rejected", tc.kickback, tc.mainKey)
			}
		})
	}
}
