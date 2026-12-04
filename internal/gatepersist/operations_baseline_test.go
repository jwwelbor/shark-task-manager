package gatepersist

import (
	"testing"

	"github.com/jwwelbor/shark-task-manager/internal/gateresult"
	"github.com/stretchr/testify/require"
)

// This file pins buildOperations output to literals captured from the code at
// baseline commit fd649302 (B097 repair plan, A12). A binary built at that
// commit records these content digests and suboperation IDs on durable notes
// and kickback tokens, so a pending run stays resumable only while they match.
// It uses no symbol that is absent at the baseline.

// baselineGate and baselineDigest are the fixed inputs of the captured literals.
const (
	baselineGate   = "code_review"
	baselineDigest = "b097-baseline-operation-digest"
)

// baselineResult returns this test's own GateResult: no no_kickback_reason,
// and two of every repeated item kind.
func baselineResult() *gateresult.GateResult {
	return &gateresult.GateResult{
		SchemaVersion:     gateresult.SchemaVersion1,
		Summary:           "baseline pinning summary",
		Findings:          baselineFindings(),
		RemediationSweeps: baselineSweeps(),
		ChangeImpacts:     baselineImpacts(),
		Kickbacks: []gateresult.Kickback{
			{EntityKey: "T-E34-F05-101", TargetStatus: "blocked", Reason: "first child needs rework"},
			{EntityKey: "T-E34-F05-102", TargetStatus: "development", Reason: "second child needs rework"},
		},
	}
}

func baselineFindings() []gateresult.Finding {
	return []gateresult.Finding{
		{
			Severity: "high", ClassKey: "missing-error-wrap", ClassStatement: "errors are dropped instead of wrapped",
			Fingerprint: "fp-001", AffectedIDs: []string{"AC-1", "AC-2"},
			Disposition: gateresult.DispositionAlreadyDispositioned, DispositionPointer: "TD-001",
		},
		{
			Severity: "low", ClassKey: "stale-comment", ClassStatement: "comment describes removed behavior",
			Fingerprint: "fp-002", Disposition: gateresult.DispositionFixed,
		},
	}
}

func baselineSweeps() []gateresult.DefectClassSweep {
	return []gateresult.DefectClassSweep{
		{
			ClassKey: "missing-error-wrap", ClassStatement: "errors are dropped instead of wrapped",
			SearchedCount: 9, MatchingCount: 4, FixedCount: 2, DispositionedCount: 1, OpenCount: 1, Status: "open",
		},
		{
			ClassKey: "stale-comment", ClassStatement: "comment describes removed behavior",
			SearchedCount: 8, MatchingCount: 3, FixedCount: 3, Status: "complete",
		},
	}
}

func baselineImpacts() []gateresult.ChangeImpactSet {
	return []gateresult.ChangeImpactSet{
		{SourceKind: "tech_debt", SourceKey: "TD-042", ChangeSummary: "error wrapping helper introduced", Status: "accounted"},
		{SourceKind: "bug", SourceKey: "B042", ChangeSummary: "comment contract changed", Status: "pending"},
	}
}

type pinnedOperation struct {
	kind, itemIdentity string
	noteType, content  string
	metadata           map[string]interface{}
	kickback           *gateresult.Kickback
	contentDigest      string
	suboperationID     string
}

func pin(op operation) pinnedOperation {
	return pinnedOperation{
		kind: op.kind, itemIdentity: op.itemIdentity,
		noteType: op.noteType, content: op.content,
		metadata: op.metadata, kickback: op.kickback,
		contentDigest:  op.contentDigest(),
		suboperationID: op.suboperationID(baselineDigest),
	}
}

func pinnedNotes() []pinnedOperation {
	return []pinnedOperation{
		{
			kind: "gate_summary", itemIdentity: "gate_summary",
			noteType: "review", content: "[code_review] baseline pinning summary",
			metadata:       map[string]interface{}{"record_kind": "gate_summary"},
			contentDigest:  "a1ba0943c5da9321e3f55a05513fcfff0f763324dc505cc210370746f2d4a824",
			suboperationID: "0e24871fb616878313d389b24fe047a9d08bc3b9ac758513b16e68d6371908c3",
		},
		{
			kind: "finding", itemIdentity: "fp-001",
			noteType: "review-finding", content: "[high] errors are dropped instead of wrapped",
			metadata:       map[string]interface{}{"affected_ids": []string{"AC-1", "AC-2"}, "class_key": "missing-error-wrap", "class_statement": "errors are dropped instead of wrapped", "disposition": "already_dispositioned", "disposition_pointer": "TD-001", "fingerprint": "fp-001", "record_kind": "finding", "severity": "high"},
			contentDigest:  "08a6de6d6a4c5949da10f53fa28838dea7107b143aecb98a2b59e5c464f50e2d",
			suboperationID: "6faf4e51389a15caaafde64f29ca8ec15d1ce6da7529d923dff5b99f1f545ddc",
		},
		{
			kind: "finding", itemIdentity: "fp-002",
			noteType: "review-finding", content: "[low] comment describes removed behavior",
			metadata:       map[string]interface{}{"class_key": "stale-comment", "class_statement": "comment describes removed behavior", "disposition": "fixed", "fingerprint": "fp-002", "record_kind": "finding", "severity": "low"},
			contentDigest:  "f0aa28960f39fffec70c03750cc65d5bd508b2405cbe5053f888ce57e9522b21",
			suboperationID: "419636d2a1a85eae687840d7921e69c5ffc5319a342645f3a1f611d087d59dda",
		},
	}
}

func pinnedReferences() []pinnedOperation {
	return []pinnedOperation{
		{
			kind: "sweep", itemIdentity: "missing-error-wrap",
			noteType: "reference", content: "[open] errors are dropped instead of wrapped (matching=4 fixed=2 dispositioned=1 open=1)",
			metadata:       map[string]interface{}{"class_key": "missing-error-wrap", "matching_count": 4, "open_count": 1, "record_kind": "remediation_sweep", "status": "open"},
			contentDigest:  "53195334bf5eba280c04ce04aba6848063f4c16c74cc55b62919a412e1c82e3c",
			suboperationID: "61b747aa1d5f321bedd601cabe53d6673ba73db16970eac1be9f0b2960c9fde8",
		},
		{
			kind: "sweep", itemIdentity: "stale-comment",
			noteType: "reference", content: "[complete] comment describes removed behavior (matching=3 fixed=3 dispositioned=0 open=0)",
			metadata:       map[string]interface{}{"class_key": "stale-comment", "matching_count": 3, "open_count": 0, "record_kind": "remediation_sweep", "status": "complete"},
			contentDigest:  "4ae8fdff519b1362399ad3d5fe1f40364535f7ef6238f631f786321f8a33a450",
			suboperationID: "10d6fc33aca3d4d1cf626e7fa634e611bdbc15f48f51239489c2a5cf9882a03e",
		},
		{
			kind: "impact", itemIdentity: "tech_debt\x00TD-042",
			noteType: "reference", content: "[tech_debt/TD-042] error wrapping helper introduced (accounted)",
			metadata:       map[string]interface{}{"record_kind": "change_impact", "source_key": "TD-042", "source_kind": "tech_debt", "status": "accounted"},
			contentDigest:  "57741fce174ddb93ac4cee5d67832f43a50f8d59bb8921a98bef1a3b6677ca1c",
			suboperationID: "9879ca4284279d92e8b5c42d4b1b6aca8c1ff05803b131ac530262aa4f1cbf0d",
		},
		{
			kind: "impact", itemIdentity: "bug\x00B042",
			noteType: "reference", content: "[bug/B042] comment contract changed (pending)",
			metadata:       map[string]interface{}{"record_kind": "change_impact", "source_key": "B042", "source_kind": "bug", "status": "pending"},
			contentDigest:  "b022cd4b51cd66a9cec71c4f263292a9bd0daa4ea8dc4b3a83bda802cc57478e",
			suboperationID: "34d432e7fa47bbc4b264d3535b163d73105f5130d6816260b0cb8f9d8210c428",
		},
	}
}

func pinnedKickbacks() []pinnedOperation {
	return []pinnedOperation{
		{
			kind: "kickback", itemIdentity: "T-E34-F05-101",
			contentDigest:  "45896e5851b94cea7fd80bb482d36b09d7fcdbade31eaafae666b55056febb95",
			suboperationID: "05b64d1c0c752b8c63c7459e6d0b33ec9d1b39d4a8c8aa490fff8eec7f961292",
			kickback:       &gateresult.Kickback{EntityKey: "T-E34-F05-101", TargetStatus: "blocked", Reason: "first child needs rework"},
		},
		{
			kind: "kickback", itemIdentity: "T-E34-F05-102",
			contentDigest:  "2cd19cbe565ef75cbfbcc1f065087a6d76fa219fdbccc82b09b177c3f55db94a",
			suboperationID: "caee7bca589d78f5b1801805bc9749a32185bc8710ab307d5922c0357f9d46d4",
			kickback:       &gateresult.Kickback{EntityKey: "T-E34-F05-102", TargetStatus: "development", Reason: "second child needs rework"},
		},
	}
}

func TestBuildOperations_MatchesBaselineLiterals(t *testing.T) {
	var want []pinnedOperation
	want = append(want, pinnedNotes()...)
	want = append(want, pinnedReferences()...)
	want = append(want, pinnedKickbacks()...)

	for _, tc := range []struct{ name, noKickbackReason string }{
		{name: "without_reason"},
		{name: "with_reason", noKickbackReason: "b097 baseline sentinel reason"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			result := baselineResult()
			result.NoKickbackReason = tc.noKickbackReason

			var got []pinnedOperation
			for _, op := range buildOperations(result, summaryFrom(baselineGate, result.Summary)) {
				if tc.noKickbackReason != "" && op.kind == "no_kickback_reason" {
					continue
				}
				got = append(got, pin(op))
			}

			require.Equal(t, want, got)
		})
	}
}

func TestNoteWriterMetadataKeys_MatchBaselineLiterals(t *testing.T) {
	require.Equal(t,
		[]string{"run_id", "suboperation_id", "operation_digest", "gate", "content_digest", "parent_session", "outcome_key", "role", "evidence"},
		[]string{metaRunID, metaSuboperationID, metaOperationDigest, metaGate, metaContentDigest, metaParentSession, metaOutcomeKey, metaRole, metaEvidence})
}
