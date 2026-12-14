package runner

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/jwwelbor/shark-task-manager/internal/gatepersist"
	"github.com/jwwelbor/shark-task-manager/internal/gaterun"
	"github.com/stretchr/testify/require"
)

func TestSuccessorOnlyPathsRequireDirectFreshInspection(t *testing.T) {
	f := newCreditFixture(t, nil)
	delta := f.delta
	delta.ChangedFiles = reviewGitPaths{"leaf-b.md", "restored.go"}
	rawDelta, err := json.Marshal(delta)
	require.NoError(t, err)
	f.scope.SuccessorDelta = rawDelta

	// Full-fresh angle packet (carried_units empty) must directly cover restored.go.
	fullFreshMissing := f.packet(func(a *bugAngle) {
		a.CarriedUnits = nil
		a.ReviewedFiles = reviewGitPaths{"leaf-a.md", "leaf-b.md"}
	})
	err = validateBugReviewAnglesWith(fullFreshMissing, f.scope, &bugReviewDecisionIndex{byFinding: map[bugFindingKey]bugReviewDecision{}}, "PASS", nil)
	require.ErrorContains(t, err, `coverage incomplete: missing "restored.go"`)

	// Partial omission with carried_units reports only the omitting angles in manifest/required order.
	var partialAngles map[string]bugAngle
	require.NoError(t, json.Unmarshal(f.packet(nil), &partialAngles))
	a := partialAngles["a"]
	a.ReviewedFiles = reviewGitPaths{"leaf-b.md", "restored.go"}
	partialAngles["a"] = a
	partialPacket, err := json.Marshal(partialAngles)
	require.NoError(t, err)
	err = validateBugReviewAnglesWith(partialPacket, f.scope, &bugReviewDecisionIndex{byFinding: map[bugFindingKey]bugReviewDecision{}}, "PASS", func(string, bugCarriedUnit) error { return nil })
	require.Error(t, err)
	require.NotContains(t, err.Error(), `angle a: coverage incomplete`)
	for _, name := range []string{"b", "c", "d", "e", "f"} {
		require.ErrorContains(t, err, "angle "+name+`: coverage incomplete: missing "restored.go"`)
	}

	// Positive control: all 6 angles cover restored.go directly while carrying leaf-a.md.
	goodPacket := f.packet(func(a *bugAngle) {
		a.ReviewedFiles = reviewGitPaths{"leaf-b.md", "restored.go"}
	})
	require.NoError(t, validateBugReviewAnglesWith(goodPacket, f.scope, &bugReviewDecisionIndex{byFinding: map[bugFindingKey]bugReviewDecision{}}, "PASS", func(string, bugCarriedUnit) error { return nil }))

	// CLI single-reviewer fallback must also include successor-only paths.
	cliBad := &bugReviewDecisionIndex{byFinding: map[bugFindingKey]bugReviewDecision{}, reviewedFiles: reviewGitPaths{"leaf-a.md", "leaf-b.md"}}
	require.ErrorContains(t, cliBad.validateCLI(f.scope), `coverage incomplete: missing "restored.go"`)
	cliGood := &bugReviewDecisionIndex{byFinding: map[bugFindingKey]bugReviewDecision{}, reviewedFiles: reviewGitPaths{"leaf-a.md", "leaf-b.md", "restored.go"}}
	require.NoError(t, cliGood.validateCLI(f.scope))
}

func TestSuccessorOnlyPreviewPreservesBaselineArithmeticAndRejectsUninspectedReceipt(t *testing.T) {
	f := newCreditFixture(t, nil)
	delta := f.delta
	delta.ChangedFiles = reviewGitPaths{"leaf-b.md", "restored.go", "temp.go"}
	rawDelta, err := json.Marshal(delta)
	require.NoError(t, err)
	f.scope.SuccessorDelta = rawDelta

	assertSuccessorOnlyPreviewCounts(t, f)
	assertHistoricalReceiptRejectsOmittedSuccessorOnly(t, f, delta, rawDelta)
}

func assertSuccessorOnlyPreviewCounts(t *testing.T, f *creditFixture) {
	t.Helper()
	preview := &ReviewPreview{Units: []ReviewPreviewUnit{}, Reviewers: []string{}, CarryUnits: map[string][]bugCarriedUnit{}}
	units := previewProposals{}
	for _, name := range reviewAngleNames {
		units[name] = map[string]bugCarriedUnit{}
	}
	req := f.fixtureCurrentCapture(f.packet(nil))
	require.NoError(t, evaluatePreview(context.Background(), req, f.scope, f.credit(0), nil, units, preview, previewCapture{}, "test-fresh"))
	require.Equal(t, 2, preview.FreshCount)
	require.Equal(t, 0, preview.CarriedCount)
	require.Equal(t, 2, preview.FreshCount+preview.CarriedCount)
	require.Equal(t, []string{"restored.go", "temp.go"}, preview.SuccessorOnlyPaths)
	require.Equal(t, 2, preview.SuccessorOnlyCount)
	previewMixed := &ReviewPreview{
		Units:              []ReviewPreviewUnit{{Path: "leaf-a.md", Angle: "a", Disposition: "carried"}, {Path: "leaf-b.md", Angle: "a", Disposition: "fresh"}},
		SuccessorOnlyPaths: []string{"restored.go", "temp.go"},
		SuccessorOnlyCount: 2,
	}
	countPreviewPaths(previewMixed, f.scope.ChangedFiles)
	require.Equal(t, 1, previewMixed.FreshCount)
	require.Equal(t, 1, previewMixed.CarriedCount)
}

func assertHistoricalReceiptRejectsOmittedSuccessorOnly(t *testing.T, f *creditFixture, _ bugSuccessorDelta, rawDelta json.RawMessage) {
	t.Helper()
	_ = f.seedCreditedSuccessor(3, f.packet(nil))
	priorDir, err := gaterun.ExistingRunDir(f.root, "review-c")
	require.NoError(t, err)
	priorEnv, exists, err := gaterun.ReadResult(priorDir)
	require.NoError(t, err)
	require.True(t, exists)
	priorReq := gatepersist.Request{EntityKey: "B001", RunDir: priorDir, EvidenceRoot: f.root, EnvelopeJSON: priorEnv}
	err = verifyReceiptSuccessorOnlyCoverage(priorReq, f.scope)
	require.ErrorContains(t, err, `angle a: coverage incomplete: missing "restored.go"`)

	assertBoundedFullFreshConsumerRequiresSuccessorOnly(t, rawDelta)
}

func assertBoundedFullFreshConsumerRequiresSuccessorOnly(t *testing.T, rawDelta json.RawMessage) {
	t.Helper()
	g := newCreditFixture(t, nil)
	g.scope.RuntimeProject = "."
	g.scope.SuccessorDelta = rawDelta
	g.scope.Source = &bugSourceSnapshot{RuntimeProject: "."}
	req := seedBoundedCaptureRun(t, g.root, []byte(`["leaf-a.md","leaf-b.md","selected.go"]`))
	allCovered := decodeAnglesMap(t, g.packet(func(a *bugAngle) {
		a.CarriedUnits, a.CrossFileFresh = nil, true
		a.ReviewedFiles = reviewGitPaths{"leaf-a.md", "leaf-b.md", "restored.go", "temp.go", "selected.go"}
	}))
	indexes := make(map[*bugPredecessor]map[string]reviewInspectionIndex)
	covered := boundedFullFreshCoverage(context.Background(), req, &bugPredecessor{scope: g.scope, angles: allCovered}, indexes)
	require.NotNil(t, covered)
	require.True(t, covered["restored.go"] && covered["temp.go"])

	omitted := decodeAnglesMap(t, g.packet(func(a *bugAngle) {
		a.CarriedUnits, a.CrossFileFresh = nil, true
		a.ReviewedFiles = reviewGitPaths{"leaf-a.md", "leaf-b.md", "restored.go", "temp.go", "selected.go"}
	}))
	fAngle := omitted["f"]
	fAngle.ReviewedFiles = reviewGitPaths{"leaf-a.md", "leaf-b.md", "temp.go", "selected.go"}
	omitted["f"] = fAngle
	require.Nil(t, boundedFullFreshCoverage(context.Background(), req, &bugPredecessor{scope: g.scope, angles: omitted}, indexes))
}

func seedBoundedCaptureRun(t *testing.T, root string, paths []byte) gatepersist.Request {
	t.Helper()
	runDir, err := gaterun.RunDir(root, "bounded-check")
	require.NoError(t, err)
	require.NoError(t, os.MkdirAll(runDir, 0700))
	_, err = gaterun.CreateCapturePaths(runDir, paths)
	require.NoError(t, err)
	h40, h64 := strings.Repeat("a", 40), strings.Repeat("b", 64)
	_, err = gaterun.CreateCaptureReceipt(runDir, gaterun.CaptureReceipt{
		Version: 1, RunID: "bounded-check", EntityKey: "B001", EntityType: "bug", SessionID: "s1",
		Gate: "code_review", SourceStatus: "code_review", SourceRoot: root, CandidateRoot: root,
		SourceCommit: h40, CandidateCommit: h40, CandidateTree: h40, Baseline: h40,
		PlanDigest: h64, ScopeDigest: h64, PathsDigest: fmt.Sprintf("%x", sha256.Sum256(paths)),
		IndexDigest: h64, InventoryDigest: h64,
	})
	require.NoError(t, err)
	return gatepersist.Request{EntityKey: "B001", RunID: "bounded-check", RunDir: runDir, EvidenceRoot: root}
}

func decodeAnglesMap(t *testing.T, raw []byte) map[string]bugAngle {
	t.Helper()
	var angles map[string]bugAngle
	require.NoError(t, json.Unmarshal(raw, &angles))
	return angles
}

func TestActiveFindingsRequireUnaffectedDeterministicOrder(t *testing.T) {
	findings := &activeReviewFindings{
		bounded: map[string]bool{"other.go": true, "a.go": true},
		impacts: map[activeFindingKey]reviewGitPaths{{path: "f.go", rule: "R1"}: {"b.go", "m.go"}},
	}
	unit := bugCarriedUnit{Path: "z.go", Inputs: reviewGitPaths{"a.go", "m.go", "b.go"}}
	for range 20 {
		err := findings.requireUnaffected(unit)
		require.EqualError(t, err, `review path "z.go" is outside the bounded fresh scope`)
	}
	findings.bounded = nil
	for range 20 {
		err := findings.requireUnaffected(unit)
		require.EqualError(t, err, `review finding affects "m.go"`)
	}
}

func TestRetainedOlderRenameSourceRequiredInBoundedAndReceiptChecks(t *testing.T) {
	root := t.TempDir()
	git := func(args ...string) string {
		out, err := exec.Command("git", append([]string{"-C", root, "-c", "user.name=T", "-c", "user.email=t@e.invalid", "-c", "commit.gpgsign=false"}, args...)...).CombinedOutput()
		require.NoError(t, err, string(out))
		return strings.TrimSpace(string(out))
	}
	git("init", "-b", "main")
	require.NoError(t, os.WriteFile(filepath.Join(root, "keep.go"), []byte("package p\n"), 0600))
	git("add", "keep.go")
	git("commit", "-m", "base")
	base := git("rev-parse", "HEAD")
	require.NoError(t, os.WriteFile(filepath.Join(root, "pre_temp.go"), []byte("package p\nfunc f() {}\n"), 0600))
	git("add", "pre_temp.go")
	git("commit", "-m", "pred")
	predCommit, predTree := git("rev-parse", "HEAD"), git("rev-parse", "HEAD^{tree}")
	require.NoError(t, os.Rename(filepath.Join(root, "pre_temp.go"), filepath.Join(root, "moved_temp.go")))
	git("add", "-A")
	git("commit", "-m", "cand")
	candCommit, candTree := git("rev-parse", "HEAD"), git("rev-parse", "HEAD^{tree}")
	rawDelta, err := json.Marshal(bugSuccessorDelta{PredecessorCommit: predCommit, PredecessorTree: predTree, ChangedFiles: reviewGitPaths{"moved_temp.go"}})
	require.NoError(t, err)
	scope := bugCandidateScope{ProjectRoot: root, RuntimeProject: ".", BaseCommit: base, CandidateCommit: candCommit, CandidateTree: candTree, ChangedFiles: reviewGitPaths{"moved_temp.go"}, SuccessorDelta: rawDelta, Source: &bugSourceSnapshot{RuntimeProject: "."}}
	assertRetainedRenameBoundedAndReceipt(t, root, scope)
}

func assertRetainedRenameBoundedAndReceipt(t *testing.T, root string, scope bugCandidateScope) {
	t.Helper()
	req := seedBoundedCaptureRun(t, root, []byte(`["moved_temp.go"]`))
	buildAngles := func(files reviewGitPaths) map[string]bugAngle {
		m := map[string]bugAngle{}
		for _, n := range reviewAngleNames {
			m[n] = bugAngle{ReviewContractVersion: 3, CandidateIdentity: bugReviewIdentity{Commit: scope.CandidateCommit, Tree: scope.CandidateTree}, ReviewedFiles: files, CrossFileFresh: true}
		}
		return m
	}
	omittedAngles, err := json.Marshal(buildAngles(reviewGitPaths{"moved_temp.go"}))
	require.NoError(t, err)
	err = verifyReceiptSuccessorOnlyCoverageBytes(context.Background(), req, scope, omittedAngles)
	require.ErrorContains(t, err, `angle a: coverage incomplete: missing "pre_temp.go"`)
	require.Nil(t, boundedFullFreshCoverage(context.Background(), req, &bugPredecessor{scope: scope, angles: buildAngles(reviewGitPaths{"moved_temp.go"})}, map[*bugPredecessor]map[string]reviewInspectionIndex{}))
	covered := boundedFullFreshCoverage(context.Background(), req, &bugPredecessor{scope: scope, angles: buildAngles(reviewGitPaths{"moved_temp.go", "pre_temp.go"})}, map[*bugPredecessor]map[string]reviewInspectionIndex{})
	require.True(t, covered != nil && covered["pre_temp.go"])
}
