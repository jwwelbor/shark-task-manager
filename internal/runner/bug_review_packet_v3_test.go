package runner

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"github.com/jwwelbor/shark-task-manager/internal/gatepersist"
	"github.com/jwwelbor/shark-task-manager/internal/gaterun"
	"github.com/jwwelbor/shark-task-manager/internal/models"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

func tc003Packets(t *testing.T) (bugCandidateScope, map[string]any, map[string]any) {
	t.Helper()
	scope := bugCandidateScope{CandidateCommit: "commit", CandidateTree: "tree", DiffSHA256: "diff", RepairPlanSHA256: "plan", ChangedFiles: reviewGitPaths{"a.go"}}
	identity := map[string]string{"commit": "commit", "tree": "tree", "diff_sha256": "diff", "repair_plan_sha256": "plan"}
	raw := map[string]any{"file": "a.go", "line": 1, "severity": "blocker", "rule": "BUG", "summary": "incorrect", "diagnosis": "wrong", "impact": "bad", "evidence": "observed", "related_files": []string{"lib.go"}}
	decision := map[string]any{}
	for k, v := range raw {
		decision[k] = v
	}
	decision["finding_id"], decision["origin"], decision["disposition"], decision["reason"] = "F-1", "a", "open", "confirmed"
	angles := map[string]any{}
	for _, name := range []string{"a", "b", "c", "d", "e", "f"} {
		angles[name] = map[string]any{"review_contract_version": 3, "candidate_identity": identity, "reviewed_files": []string{"a.go"}, "findings": []any{}}
	}
	angles["a"].(map[string]any)["findings"] = []any{raw}
	return scope, angles, map[string]any{"review_contract_version": 3, "candidate_identity": identity, "findings": []any{decision}}
}

func TestTC003PacketV3RequiresMatchingKnownFindingScope(t *testing.T) {
	scope, angles, packet := tc003Packets(t)
	encode := func(v any) []byte { data, err := json.Marshal(v); require.NoError(t, err); return data }
	index, err := validateBugReviewDecisions(encode(packet), scope, "FAIL")
	require.NoError(t, err)
	require.NoError(t, validateBugReviewAngles(encode(angles), scope, index, "FAIL"))
	decision := packet["findings"].([]any)[0].(map[string]any)
	for _, bad := range []any{nil, "lib.go", []string{"../escape"}, []string{"lib.go", "lib.go"}} {
		decision["related_files"] = bad
		_, err = validateBugReviewDecisions(encode(packet), scope, "FAIL")
		require.Error(t, err)
	}
	decision["related_files"] = []string{}
	index, err = validateBugReviewDecisions(encode(packet), scope, "FAIL")
	require.NoError(t, err)
	require.Error(t, validateBugReviewAngles(encode(angles), scope, index, "FAIL"), "raw and consolidated scope must agree")
	raw := angles["a"].(map[string]any)["findings"].([]any)[0].(map[string]any)
	raw["related_files"] = []string{}
	require.NoError(t, validateBugReviewAngles(encode(angles), scope, index, "FAIL"), "explicit empty scope is valid")
	angles["b"].(map[string]any)["review_contract_version"] = 2
	require.Error(t, validateBugReviewAngles(encode(angles), scope, index, "FAIL"), "mixed packet versions fail closed")
	angles["b"].(map[string]any)["review_contract_version"] = 3
	decision["file"] = ""
	_, err = validateBugReviewDecisions(encode(packet), scope, "FAIL")
	require.Error(t, err)
	decision["file"] = "a.go"
	delete(decision, "related_files")
	_, err = validateBugReviewDecisions(encode(packet), scope, "FAIL")
	require.Error(t, err)
}

func TestTC003AngleAdmissionRejectsDuplicateFindingMembers(t *testing.T) {
	scope, angles, packet := tc003Packets(t)
	decisions, err := json.Marshal(packet)
	require.NoError(t, err)
	index, err := validateBugReviewDecisions(decisions, scope, "FAIL")
	require.NoError(t, err)
	data, err := json.Marshal(angles)
	require.NoError(t, err)
	// Last-member-wins decoding would hide the narrowed scope from the parent.
	original := `"related_files":["lib.go"]`
	ambiguous := strings.Replace(string(data), original, `"related_files":[],`+original, 1)
	require.NotEqual(t, string(data), ambiguous)
	require.NoError(t, validateBugReviewAngles(data, scope, index, "FAIL"))
	require.Error(t, validateBugReviewAngles([]byte(ambiguous), scope, index, "FAIL"))
}

func TestTC001V3CompleteFailedReviewRecordsCoverage(t *testing.T) {
	req := tc003CoverageFixture(t, true)
	require.NoError(t, recordFailedReviewCoverage(context.Background(), req, nil))
	require.NoError(t, verifyFailedCoverageReceipt(context.Background(), req))
}

func tc003CoverageFixture(t *testing.T, finding bool) gatepersist.Request {
	t.Helper()
	f := newCreditFixture(t, nil)
	scope := bugCandidateScope{BaseCommit: f.scope.BaseCommit, CandidateCommit: f.delta.PredecessorCommit, CandidateTree: f.delta.PredecessorTree, DiffSHA256: strings.Repeat("e", 64), RepairPlanSHA256: strings.Repeat("f", 64), ChangedFiles: reviewGitPaths{"leaf-b.md", "leaf-a.md"}}
	req := tc001CoverageFixtureSetup(t, f.root, scope, finding)
	return tc003UpgradeCoverage(t, req)
}

func tc003UpgradeCoverage(t *testing.T, req gatepersist.Request) gatepersist.Request {
	t.Helper()
	root := filepath.Dir(filepath.Dir(filepath.Dir(req.RunDir)))
	var envelope map[string]any
	require.NoError(t, json.Unmarshal(req.EnvelopeJSON, &envelope))
	refs := envelope["evidence"].([]any)
	var anglesHash, decisionsHash string
	for _, item := range refs {
		ref := item.(map[string]any)
		kind := ref["kind"].(string)
		if kind != "bug_review_angles" && kind != "bug_review_decisions" {
			continue
		}
		path := filepath.Join(root, ref["pointer"].(string))
		data, err := os.ReadFile(path)
		require.NoError(t, err)
		var packet map[string]any
		require.NoError(t, json.Unmarshal(data, &packet))
		if kind == "bug_review_angles" {
			for _, v := range packet {
				tc003UpgradePacket(v.(map[string]any))
			}
		} else {
			tc003UpgradePacket(packet)
		}
		data, err = json.Marshal(packet)
		require.NoError(t, err)
		require.NoError(t, os.WriteFile(path, data, 0600))
		hash := fmt.Sprintf("%x", sha256.Sum256(data))
		ref["summary"] = "sha256:" + hash
		if kind == "bug_review_angles" {
			anglesHash = hash
		} else {
			decisionsHash = hash
		}
	}
	tc003RewriteReport(t, root, refs, anglesHash, decisionsHash)
	req.EnvelopeJSON, _ = json.Marshal(envelope)
	digest, err := gaterun.ComputeOperationDigest("B001", "bug", "code_review", "code_review", req.EnvelopeJSON)
	require.NoError(t, err)
	require.NoError(t, os.Remove(filepath.Join(req.RunDir, "identity.json")))
	_, err = gaterun.CreateIdentity(req.RunDir, gaterun.RunIdentity{RunID: req.RunID, EntityKey: "B001", EntityType: "bug", SourceStatus: "code_review", Gate: "code_review", OperationDigest: digest})
	require.NoError(t, err)
	return req
}

func tc003UpgradePacket(packet map[string]any) {
	packet["review_contract_version"] = 3
	for _, v := range packet["findings"].([]any) {
		v.(map[string]any)["related_files"] = []string{"lib.go"}
	}
}

func tc003RewriteReport(t *testing.T, root string, refs []any, anglesHash, decisionsHash string) {
	t.Helper()
	for _, item := range refs {
		ref := item.(map[string]any)
		if ref["kind"] != "bug_review_report" {
			continue
		}
		path := filepath.Join(root, ref["pointer"].(string))
		data, err := os.ReadFile(path)
		require.NoError(t, err)
		text := regexp.MustCompile(`(\*\*Angle results SHA-256:\*\* `+"`"+`)[0-9a-f]{64}`).ReplaceAllString(string(data), "${1}"+anglesHash)
		text = regexp.MustCompile(`(\*\*Review decisions SHA-256:\*\* `+"`"+`)[0-9a-f]{64}`).ReplaceAllString(text, "${1}"+decisionsHash)
		require.NoError(t, os.WriteFile(path, []byte(text), 0600))
		ref["summary"] = fmt.Sprintf("sha256:%x", sha256.Sum256([]byte(text)))
	}
}

func TestTC003V3FindingReopensOnlyAffectedUnits(t *testing.T) {
	f := newCreditFixture(t, nil)
	scope := bugCandidateScope{BaseCommit: f.scope.BaseCommit, CandidateCommit: f.delta.PredecessorCommit, CandidateTree: f.delta.PredecessorTree, DiffSHA256: strings.Repeat("e", 64), RepairPlanSHA256: strings.Repeat("f", 64), ChangedFiles: reviewGitPaths{"leaf-b.md", "leaf-a.md"}}
	f.scope.RepairPlanSHA256 = scope.RepairPlanSHA256
	req := tc003UpgradeCoverage(t, tc001CoverageFixtureSetup(t, f.root, scope, true))
	require.NoError(t, recordFailedReviewCoverage(context.Background(), req, nil))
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
	unit := f.packet(func(a *bugAngle) { a.CarriedUnits[0].Version = 2 })
	require.NoError(t, f.check(unit, f.credit(0)), "unrelated finding leaves a.go eligible")
	input := f.packet(func(a *bugAngle) { a.CarriedUnits[0].Version = 2; a.CarriedUnits[0].Inputs = reviewGitPaths{"lib.go"} })
	require.ErrorContains(t, f.check(input, f.credit(0)), "finding")
	f.delta.ChangedFiles = reviewGitPaths{}
	f.scope.SuccessorDelta, _ = json.Marshal(f.delta)
	primary := f.packet(func(a *bugAngle) {
		a.CarriedUnits[0].Version = 2
		a.CarriedUnits[0].Path = "leaf-b.md"
		a.ReviewedFiles = reviewGitPaths{"leaf-a.md"}
	})
	require.ErrorContains(t, f.check(primary, f.credit(0)), "finding")
}

func TestTC003ExcludedFindingDoesNotEraseImpact(t *testing.T) {
	finding := bugReviewDecision{File: "a.go", Disposition: "excluded", RelatedFiles: json.RawMessage(`[]`)}
	impacts, err := collectV3FindingImpacts([]bugReviewDecision{finding})
	require.NoError(t, err)
	require.Equal(t, []reviewGitPaths{{"a.go"}}, impacts)
}
