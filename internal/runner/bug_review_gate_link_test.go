package runner

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/jwwelbor/shark-task-manager/internal/gatepersist"
	"github.com/jwwelbor/shark-task-manager/internal/gaterun"
	"github.com/jwwelbor/shark-task-manager/internal/models"
	"github.com/stretchr/testify/require"
)

// tc003GateFinding builds one GateResult finding; ids is omitted when nil.
func tc003GateFinding(fingerprint string, ids ...string) map[string]any {
	finding := map[string]any{"severity": "blocker", "class_key": "c", "class_statement": "broken", "fingerprint": fingerprint, "disposition": "open"}
	if ids != nil {
		finding["review_finding_ids"] = ids
	}
	return finding
}

// tc003SetGateFindings rewrites the stored result and rebinds the run identity
// to the new operation digest.
func tc003SetGateFindings(t *testing.T, req gatepersist.Request, findings ...any) gatepersist.Request {
	t.Helper()
	var envelope map[string]any
	require.NoError(t, json.Unmarshal(req.EnvelopeJSON, &envelope))
	envelope["gate_result"].(map[string]any)["findings"] = findings
	data, err := json.Marshal(envelope)
	require.NoError(t, err)
	req.EnvelopeJSON = data
	digest, err := gaterun.ComputeOperationDigest("B001", "bug", "code_review", "code_review", data)
	require.NoError(t, err)
	require.NoError(t, os.Remove(filepath.Join(req.RunDir, "identity.json")))
	_, err = gaterun.CreateIdentity(req.RunDir, gaterun.RunIdentity{RunID: req.RunID, EntityKey: "B001", EntityType: "bug", SourceStatus: "code_review", Gate: "code_review", OperationDigest: digest})
	require.NoError(t, err)
	return req
}

func TestTC003ScopedGateFindingsRequireValidDecisionLinks(t *testing.T) {
	decisions := []bugReviewDecision{
		{FindingID: "F-1", Disposition: "open"},
		{FindingID: "F-2", Disposition: "excluded"},
		{FindingID: "F-3", Disposition: "refuted"},
		{FindingID: "", Disposition: "open"},
	}
	tests := []struct {
		name     string
		gate     string
		findings []any
		ok       bool
	}{
		{name: "no gate findings", gate: "code_review", ok: true},
		{name: "linked", gate: "code_review", findings: []any{tc003GateFinding("a", "F-1"), tc003GateFinding("b", "F-2")}, ok: true},
		{name: "absent", gate: "code_review", findings: []any{tc003GateFinding("a")}},
		{name: "empty", gate: "code_review", findings: []any{tc003GateFinding("a", []string{}...)}},
		{name: "one of two unlinked", gate: "code_review", findings: []any{tc003GateFinding("a", "F-1"), tc003GateFinding("b")}},
		{name: "duplicate across findings", gate: "code_review", findings: []any{tc003GateFinding("a", "F-1"), tc003GateFinding("b", "F-1")}},
		{name: "unknown", gate: "code_review", findings: []any{tc003GateFinding("a", "F-9")}},
		{name: "known and unknown", gate: "code_review", findings: []any{tc003GateFinding("a", "F-1", "F-9")}},
		{name: "refuted", gate: "code_review", findings: []any{tc003GateFinding("a", "F-3")}},
		{name: "other gate", gate: "qa", findings: []any{tc003GateFinding("a", "F-1")}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			data, err := json.Marshal(map[string]any{"kind": "final", "recommended_outcome": "fail", "gate_result": map[string]any{"schema_version": 1, "summary": "checked", "findings": tt.findings}})
			require.NoError(t, err)
			err = requireScopedV3GateFindings(gatepersist.Request{Gate: tt.gate, EnvelopeJSON: data}, decisions)
			if tt.ok {
				require.NoError(t, err)
				return
			}
			require.ErrorIs(t, err, errReviewUnknownScope)
		})
	}
}

func TestTC003ReceiptReadersAcceptOnlyLinkedV3GateFindings(t *testing.T) {
	for _, tt := range []struct {
		name, id       string
		unknownPrimary bool
		unknownRelated bool
		ok             bool
	}{
		{name: "linked", id: "F-1", ok: true},
		{name: "unknown id", id: "F-9"},
		{name: "unknown primary", id: "F-1", unknownPrimary: true},
		{name: "unknown related", id: "F-1", unknownRelated: true},
	} {
		t.Run(tt.name, func(t *testing.T) {
			f := newCreditFixture(t, nil)
			scope := bugCandidateScope{BaseCommit: f.scope.BaseCommit, CandidateCommit: f.delta.PredecessorCommit, CandidateTree: f.delta.PredecessorTree, DiffSHA256: strings.Repeat("e", 64), RepairPlanSHA256: strings.Repeat("f", 64), ChangedFiles: reviewGitPaths{"leaf-b.md", "leaf-a.md"}}
			req := tc003UpgradeCoverage(t, tc001CoverageFixtureSetup(t, f.root, scope, true))
			if tt.unknownPrimary || tt.unknownRelated {
				req = tc003RewriteFindingPaths(t, f.root, req, tt.unknownPrimary, tt.unknownRelated)
			}
			req = tc003SetGateFindings(t, req, tc003GateFinding("a", tt.id))
			if tt.unknownPrimary || tt.unknownRelated {
				require.ErrorIs(t, recordFailedReviewCoverage(context.Background(), req, nil), errReviewUnknownScope)
				rec, err := coverageRecordFromEvidence(req)
				require.NoError(t, err)
				_, err = gaterun.CreateReviewCoverage(req.RunDir, rec)
				require.NoError(t, err)
			} else {
				require.NoError(t, recordFailedReviewCoverage(context.Background(), req, nil))
			}
			impacts, predecessorErr := predecessorFindingImpacts(context.Background(), req)
			event, activeErr := activeReviewEventFromReceipt(context.Background(), req)
			if !tt.ok {
				require.ErrorIs(t, predecessorErr, errReviewUnknownScope)
				require.ErrorIs(t, activeErr, errReviewUnknownScope)
				return
			}
			require.NoError(t, predecessorErr)
			require.Equal(t, []reviewGitPaths{{"leaf-b.md", "lib.go"}}, impacts)
			require.NoError(t, activeErr)
			require.True(t, event.complete)
			require.Len(t, event.findings, 1)
		})
	}
}

func tc003RewriteFindingPaths(t *testing.T, root string, req gatepersist.Request, unknownPrimary, unknownRelated bool) gatepersist.Request {
	t.Helper()
	var envelope map[string]any
	require.NoError(t, json.Unmarshal(req.EnvelopeJSON, &envelope))
	refs := envelope["evidence"].([]any)
	hashes := map[string]string{}
	rewrite := func(item map[string]any) {
		if unknownPrimary {
			item["file"] = "unresolved-review-path.go"
		}
		if unknownRelated {
			item["related_files"] = []string{"unresolved-review-path.go"}
		}
	}
	for _, entry := range refs {
		ref := entry.(map[string]any)
		kind := ref["kind"].(string)
		if kind != "bug_review_angles" && kind != "bug_review_decisions" {
			continue
		}
		path := filepath.Join(root, ref["pointer"].(string))
		data, err := os.ReadFile(path)
		require.NoError(t, err)
		var doc map[string]any
		require.NoError(t, json.Unmarshal(data, &doc))
		if kind == "bug_review_angles" {
			for _, item := range doc["a"].(map[string]any)["findings"].([]any) {
				rewrite(item.(map[string]any))
			}
		} else {
			for _, item := range doc["findings"].([]any) {
				rewrite(item.(map[string]any))
			}
		}
		updated, err := json.Marshal(doc)
		require.NoError(t, err)
		require.NoError(t, os.WriteFile(path, updated, 0600))
		hashes[kind] = fmt.Sprintf("%x", sha256.Sum256(updated))
		ref["summary"] = "sha256:" + hashes[kind]
	}
	tc003RewriteReport(t, root, refs, hashes["bug_review_angles"], hashes["bug_review_decisions"])
	data, err := json.Marshal(envelope)
	require.NoError(t, err)
	req.EnvelopeJSON = data
	digest, err := gaterun.ComputeOperationDigest("B001", "bug", "code_review", "code_review", data)
	require.NoError(t, err)
	require.NoError(t, os.Remove(filepath.Join(req.RunDir, "identity.json")))
	_, err = gaterun.CreateIdentity(req.RunDir, gaterun.RunIdentity{RunID: req.RunID, EntityKey: "B001", EntityType: "bug", SourceStatus: "code_review", Gate: "code_review", OperationDigest: digest})
	require.NoError(t, err)
	return req
}

func TestTC003ActiveResultScopeByGateAndLink(t *testing.T) {
	for _, tt := range []struct {
		name, gate string
		finding    map[string]any
		unknown    bool
	}{
		{"linked code review", "code_review", tc003GateFinding("a", "F-1"), false},
		{"unlinked code review", "code_review", tc003GateFinding("a"), true},
		{"linked other gate", "qa", tc003GateFinding("a", "F-1"), true},
	} {
		t.Run(tt.name, func(t *testing.T) {
			data, err := json.Marshal(map[string]any{"kind": "final", "recommended_outcome": "fail", "gate_result": map[string]any{"schema_version": 1, "summary": "checked", "findings": []any{tt.finding}}})
			require.NoError(t, err)
			summary := bugIntervalSummary{Gate: tt.gate, Role: "route_rework", Outcome: "fail"}
			unknown, err := activeResultScopeUnknown(gatepersist.Request{EntityKey: "B001"}, summary, data)
			require.NoError(t, err)
			require.Equal(t, tt.unknown, unknown)
		})
	}
}

// tc003AppliedFailedReview applies a failed packet v3 review whose single
// decision F-1 affects leaf-b.md and lib.go.
func tc003AppliedFailedReview(t *testing.T, unknownPrimary, unknownRelated bool, findings ...any) *creditFixture {
	t.Helper()
	f := newCreditFixture(t, nil)
	scope := bugCandidateScope{BaseCommit: f.scope.BaseCommit, CandidateCommit: f.delta.PredecessorCommit, CandidateTree: f.delta.PredecessorTree, DiffSHA256: strings.Repeat("e", 64), RepairPlanSHA256: strings.Repeat("f", 64), ChangedFiles: reviewGitPaths{"leaf-b.md", "leaf-a.md"}}
	f.scope.RepairPlanSHA256 = scope.RepairPlanSHA256
	req := tc003UpgradeCoverage(t, tc001CoverageFixtureSetup(t, f.root, scope, true))
	if unknownPrimary || unknownRelated {
		req = tc003RewriteFindingPaths(t, f.root, req, unknownPrimary, unknownRelated)
	}
	req = tc003SetGateFindings(t, req, findings...)
	if unknownPrimary || unknownRelated {
		require.ErrorIs(t, recordFailedReviewCoverage(context.Background(), req, nil), errReviewUnknownScope)
		rec, err := coverageRecordFromEvidence(req)
		require.NoError(t, err)
		_, err = gaterun.CreateReviewCoverage(req.RunDir, rec)
		require.NoError(t, err)
	} else {
		require.NoError(t, recordFailedReviewCoverage(context.Background(), req, nil))
	}
	_, err := gaterun.CreateResult(req.RunDir, req.EnvelopeJSON)
	require.NoError(t, err)
	digest, err := gaterun.ComputeOperationDigest("B001", "bug", "code_review", "code_review", req.EnvelopeJSON)
	require.NoError(t, err)
	state := gaterun.NewOperationState(req.RunID, "B001", "bug", "code_review", "code_review", digest)
	state.AdmissionVersion = gatepersist.CurrentAdmissionVersion
	require.NoError(t, state.MarkPersistenceComplete())
	require.NoError(t, state.MarkTransitionApplied())
	require.NoError(t, state.Save(req.RunDir))
	meta, err := json.Marshal(bugApprovalNote{Gate: "code_review", Role: "route_rework", Outcome: "fail", RunID: req.RunID, Digest: digest})
	require.NoError(t, err)
	metadata, from := string(meta), "code_review"
	reason := gatepersist.BoundTransitionReason("code_review", "fail", req.RunID, digest)
	f.run, f.digest = req.RunID, digest
	f.notes = bugApprovalNotes{items: []*models.EntityNote{{ID: 1, Metadata: &metadata}}}
	f.history = bugApprovalHistory{items: []*models.EntityHistory{{ID: 2, FromStatus: &from, ToStatus: "development", Notes: &reason}}}
	tc004BindSummary(t, f)
	return f
}

func TestTC003LinkedGateFindingPreservesUnaffectedCredit(t *testing.T) {
	for _, tt := range []struct {
		name           string
		ids            []string
		unknownPrimary bool
		unknownRelated bool
		want           string // empty means leaf-a.md carries
	}{
		{name: "linked", ids: []string{"F-1"}},
		{name: "unlinked", want: "unknown"},
		{name: "unknown id", ids: []string{"F-9"}, want: "unknown finding scope in review history"},
		{name: "unknown primary", ids: []string{"F-1"}, unknownPrimary: true, want: "unknown finding scope in review history"},
		{name: "unknown related", ids: []string{"F-1"}, unknownRelated: true, want: "unknown finding scope in review history"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			f := tc003AppliedFailedReview(t, tt.unknownPrimary, tt.unknownRelated, tc003GateFinding("a", tt.ids...))
			unit := f.packet(func(a *bugAngle) { a.CarriedUnits[0].Version = 2 })
			err := f.check(unit, f.credit(0))
			if tt.want != "" {
				require.ErrorContains(t, err, "scope")
				require.ErrorContains(t, err, tt.want)
				return
			}
			require.NoError(t, err)
			affected := f.packet(func(a *bugAngle) {
				a.CarriedUnits[0].Version = 2
				a.CarriedUnits[0].Inputs = reviewGitPaths{"lib.go"}
			})
			require.ErrorContains(t, f.check(affected, f.credit(0)), fmt.Sprintf("review finding affects %q", "lib.go"))
		})
	}
}
