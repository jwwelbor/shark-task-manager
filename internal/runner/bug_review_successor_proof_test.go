package runner

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/jwwelbor/shark-task-manager/internal/gatepersist"
	"github.com/jwwelbor/shark-task-manager/internal/gateresult"
	"github.com/jwwelbor/shark-task-manager/internal/gaterun"
	"github.com/jwwelbor/shark-task-manager/internal/models"
	"github.com/jwwelbor/shark-task-manager/internal/workercontrol"
	"github.com/stretchr/testify/require"
)

func TestUnavailablePredecessorTreeFailsClosedAcrossAllConsumers(t *testing.T) {
	t.Parallel()
	root, base, predCommit, _, candCommit, candTree := buildRenameTestRepo(t)
	missing := strings.Repeat("deadbeef", 5)
	rawDelta, err := json.Marshal(bugSuccessorDelta{PredecessorCommit: missing, PredecessorTree: missing, ChangedFiles: reviewGitPaths{"moved_temp.go"}})
	require.NoError(t, err)
	scope := bugCandidateScope{
		ProjectRoot: root, RuntimeProject: ".", BaseCommit: base, CandidateCommit: candCommit, CandidateTree: candTree,
		ChangedFiles: reviewGitPaths{"moved_temp.go"}, SuccessorDelta: rawDelta, Source: &bugSourceSnapshot{SourceRoot: root, RuntimeProject: ".", SourceCommit: predCommit},
	}
	req := seedBoundedCaptureRun(t, root, []byte(`["moved_temp.go"]`))
	packet := buildProofPacket(t, scope, reviewGitPaths{"moved_temp.go"})
	decisions := &bugReviewDecisionIndex{version: 3, reviewedFiles: reviewGitPaths{"moved_temp.go"}, byFinding: map[bugFindingKey]bugReviewDecision{}}

	require.Error(t, validateBugReviewAnglesWithContext(context.Background(), req, packet, scope, decisions, "PASS", nil))
	require.Error(t, decisions.validateCLIContext(context.Background(), req, scope))
	var angles map[string]bugAngle
	require.NoError(t, decodeReviewAngles(packet, &angles))
	require.Nil(t, boundedFullFreshCoverage(context.Background(), req, &bugPredecessor{scope: scope, angles: angles}, map[*bugPredecessor]map[string]reviewInspectionIndex{}))
	require.Error(t, verifyReceiptSuccessorOnlyCoverageBytes(context.Background(), req, scope, packet))
	preview := &ReviewPreview{Units: []ReviewPreviewUnit{}, Reviewers: []string{}, CarryUnits: map[string][]bugCarriedUnit{}}
	require.Error(t, evaluatePreview(context.Background(), req, scope, &bugCredit{}, nil, previewProposals{}, preview, previewCapture{}, "fresh"))
	assertFullFreshFallbackFailsClosed(t, root, scope)
}

func TestSuccessorObligationsSingleLookupAndRenameReadPerValidation(t *testing.T) {
	root, base, predCommit, predTree, candCommit, candTree := buildRenameTestRepo(t)
	rawDelta, err := json.Marshal(bugSuccessorDelta{PredecessorCommit: predCommit, PredecessorTree: predTree, ChangedFiles: reviewGitPaths{"moved_temp.go"}})
	require.NoError(t, err)
	scope := bugCandidateScope{
		ProjectRoot: root, RuntimeProject: ".", BaseCommit: base, CandidateCommit: candCommit, CandidateTree: candTree,
		ChangedFiles: reviewGitPaths{"moved_temp.go"}, SuccessorDelta: rawDelta, Source: &bugSourceSnapshot{SourceRoot: root, RuntimeProject: ".", SourceCommit: predCommit},
	}
	req := seedBoundedCaptureRun(t, root, []byte(`["moved_temp.go"]`))
	packet := buildProofPacket(t, scope, reviewGitPaths{"moved_temp.go", "pre_temp.go"})
	decisions := &bugReviewDecisionIndex{version: 3, reviewedFiles: reviewGitPaths{"moved_temp.go", "pre_temp.go"}, byFinding: map[bugFindingKey]bugReviewDecision{}}

	ctx := newReviewEvaluation(context.Background())
	require.NoError(t, validateBugReviewAnglesWithContext(ctx, req, packet, scope, decisions, "PASS", nil))
	require.NoError(t, decisions.validateCLIContext(ctx, req, scope))
	require.NoError(t, verifyReceiptSuccessorOnlyCoverageBytes(ctx, req, scope, packet))
	cache := evalTreeCache(ctx)
	require.NotNil(t, cache)
	require.Equal(t, 1, cache.repoLookups)
	require.Equal(t, 1, cache.renameReads)

	countFile := filepath.Join(t.TempDir(), "diff-calls.txt")
	installRenameCounterGit(t, countFile)
	require.NoError(t, validateBugReviewAnglesWithContext(context.Background(), req, packet, scope, decisions, "PASS", nil))
	lines, err := os.ReadFile(countFile)
	require.NoError(t, err)
	require.Equal(t, 1, strings.Count(string(lines), "diff"))

	assignCtx := newReviewEvaluation(context.Background())
	assignPreview := &ReviewPreview{RunID: "assign-check", ScopeDigest: strings.Repeat("a", 64), Units: []ReviewPreviewUnit{}, Reviewers: []string{}, CarryUnits: map[string][]bugCarriedUnit{}}
	require.NoError(t, evaluatePreview(assignCtx, req, scope, &bugCredit{}, nil, previewProposals{}, assignPreview, previewCapture{}, "fresh"))
	_, err = writeReviewAssignments(assignCtx, scope, assignPreview, t.TempDir())
	require.NoError(t, err)
	assignCache := evalTreeCache(assignCtx)
	require.NotNil(t, assignCache)
	require.Equal(t, 2, assignCache.renameReads)
}

func TestLegacyRetainedFindRenamesCompatibleForRetryAndQA(t *testing.T) {
	t.Parallel()
	root, base, predCommit, predTree, candCommit, candTree := buildRenameTestRepo(t)
	deltaDigest := diffDigest(t, root, predCommit, candCommit)
	rawDelta, err := json.Marshal(bugSuccessorDelta{PredecessorCommit: predCommit, PredecessorTree: predTree, DiffSHA256: deltaDigest, ChangedFiles: reviewGitPaths{"moved_temp.go"}})
	require.NoError(t, err)
	plan := []byte("# repair plan\n")
	planSHA := fmt.Sprintf("%x", sha256.Sum256(plan))
	scope := bugCandidateScope{
		ProjectRoot: root, RuntimeProject: ".", BaseCommit: base, CandidateCommit: candCommit, CandidateTree: candTree,
		DiffSHA256: diffDigest(t, root, base, candCommit), RepairPlanSHA256: planSHA, ChangedFiles: reviewGitPaths{"moved_temp.go"}, ChangedFileCount: 1,
		SuccessorDelta: rawDelta,
	}
	qaScopeData, err := json.Marshal(scope)
	require.NoError(t, err)
	require.ErrorContains(t, verifyBugCandidate(context.Background(), root, qaScopeData), "successor delta")

	qaReq := seedQAReadScopeRequest(t, root, base, plan, qaScopeData)
	_, err = readBugReviewScope(context.Background(), qaReq)
	require.NoError(t, err)
	reviewReq := qaReq
	reviewReq.Gate, reviewReq.SourceStatus = "code_review", "code_review"
	_, err = readBugReviewScope(context.Background(), reviewReq)
	require.ErrorContains(t, err, "successor delta")

	assertCapturedLegacyRename(t, root, base, predCommit, predTree, planSHA, rawDelta)
}

func buildRenameTestRepo(t *testing.T) (root, base, predCommit, predTree, candCommit, candTree string) {
	t.Helper()
	root = t.TempDir()
	git := func(args ...string) string {
		cmd := exec.Command("git", append([]string{"-c", "user.name=T", "-c", "user.email=t@e.invalid", "-c", "commit.gpgsign=false", "-C", root}, args...)...)
		out, err := cmd.CombinedOutput()
		require.NoError(t, err, string(out))
		return strings.TrimSpace(string(out))
	}
	git("init", "-b", "main")
	body := "package p\n// line 1\n// line 2\nfunc preTemp() {}\n"
	require.NoError(t, os.WriteFile(filepath.Join(root, ".gitignore"), []byte(".shark/\n"), 0600))
	require.NoError(t, os.WriteFile(filepath.Join(root, "keep.go"), []byte("package p\n"), 0600))
	git("add", ".gitignore", "keep.go")
	git("commit", "-m", "base")
	base = git("rev-parse", "HEAD")
	require.NoError(t, os.WriteFile(filepath.Join(root, "pre_temp.go"), []byte(body), 0600))
	git("add", "pre_temp.go")
	git("commit", "-m", "pred")
	predCommit, predTree = git("rev-parse", "HEAD"), git("rev-parse", "HEAD^{tree}")
	git("mv", "pre_temp.go", "moved_temp.go")
	git("commit", "-m", "cand")
	candCommit, candTree = git("rev-parse", "HEAD"), git("rev-parse", "HEAD^{tree}")
	return root, base, predCommit, predTree, candCommit, candTree
}

func buildProofPacket(t *testing.T, scope bugCandidateScope, files reviewGitPaths) []byte {
	t.Helper()
	m := map[string]bugAngle{}
	id := bugReviewIdentity{Commit: scope.CandidateCommit, Tree: scope.CandidateTree, Diff: scope.DiffSHA256, Plan: scope.RepairPlanSHA256}
	for _, n := range reviewAngleNames {
		m[n] = bugAngle{ReviewContractVersion: 3, CandidateIdentity: id, ReviewedFiles: files, Findings: []bugAngleFinding{}}
	}
	data, err := json.Marshal(m)
	require.NoError(t, err)
	return data
}

func assertFullFreshFallbackFailsClosed(t *testing.T, root string, scope bugCandidateScope) {
	t.Helper()
	scopeData, err := json.Marshal(scope)
	require.NoError(t, err)
	capture := parentCaptureResult{RunDir: filepath.Join(root, ".shark", "runs", "bounded-check"), Scope: scopeData}
	_, err = fullFreshCapturePreview(context.Background(), spawnStage{stageRun: stageRun{key: "B001"}}, capture)
	require.Error(t, err)
}

func installRenameCounterGit(t *testing.T, logPath string) {
	t.Helper()
	realGit, err := exec.LookPath("git")
	require.NoError(t, err)
	binDir := t.TempDir()
	script := fmt.Sprintf("#!/bin/sh\nfor arg in \"$@\"; do\n  if [ \"$arg\" = \"--name-status\" ]; then echo diff >> %q; fi\ndone\nexec %q \"$@\"\n", logPath, realGit)
	require.NoError(t, os.WriteFile(filepath.Join(binDir, "git"), []byte(script), 0700))
	t.Setenv("PATH", binDir+string(os.PathListSeparator)+os.Getenv("PATH"))
}

func diffDigest(t *testing.T, root, start, end string) string {
	t.Helper()
	out, err := exec.Command("git", "-C", root, "diff", "--no-ext-diff", "--binary", start, end).Output()
	require.NoError(t, err)
	return coverageDigest(out)
}

func assertCapturedLegacyRename(t *testing.T, root, base, predCommit, predTree, planSHA string, legacyDelta json.RawMessage) {
	t.Helper()
	skillDir, err := filepath.Abs("../../skills/shark-rider/skills/deep-review")
	require.NoError(t, err)
	seed := &reviewPredecessorSeed{
		RunID: "pred-1", OperationDigest: strings.Repeat("e", 64), Commit: predCommit, Tree: predTree,
		SourceCommit: base, PlanDigest: planSHA, Baseline: base, Snapshot: true,
	}
	res, err := prepareParentReviewCapture(context.Background(), parentCaptureRequest{
		ProjectRoot: root, WorkingDir: root, SkillDir: skillDir, RunID: "fresh-cap", EntityKey: "B001",
		SessionID: "s1", Baseline: base, PlanDigest: planSHA, Predecessor: seed,
	})
	require.NoError(t, err)
	t.Cleanup(func() {
		_ = exec.Command("git", "-C", root, "worktree", "remove", "--force", res.WorkingDir).Run()
		_ = os.RemoveAll(filepath.Dir(res.WorkingDir))
	})

	var captured bugCandidateScope
	require.NoError(t, json.Unmarshal(res.Scope, &captured))
	captured.SuccessorDelta = legacyDelta
	legacyScopeBytes, err := json.Marshal(captured)
	require.NoError(t, err)
	require.ErrorContains(t, verifyBugCandidate(context.Background(), root, legacyScopeBytes), "successor delta")

	receipt, ok, err := gaterun.ReadCaptureReceipt(res.RunDir)
	require.NoError(t, err)
	require.True(t, ok)
	pathsBytes, ok, err := gaterun.ReadCapturePaths(res.RunDir)
	require.NoError(t, err)
	require.True(t, ok)
	legacyDir := filepath.Join(root, ".shark", "runs", "legacy-retry")
	require.NoError(t, os.MkdirAll(legacyDir, 0750))
	_, err = gaterun.CreateCapturePaths(legacyDir, pathsBytes)
	require.NoError(t, err)
	if unitsBytes, hasUnits, uErr := gaterun.ReadCaptureUnits(res.RunDir); uErr == nil && hasUnits {
		_, err = gaterun.CreateCaptureUnits(legacyDir, unitsBytes)
		require.NoError(t, err)
	}
	_, err = gaterun.CreateCaptureScope(legacyDir, legacyScopeBytes)
	require.NoError(t, err)
	updated := *receipt
	updated.RunID, updated.ScopeDigest = "legacy-retry", coverageDigest(legacyScopeBytes)
	_, err = gaterun.CreateCaptureReceipt(legacyDir, updated)
	require.NoError(t, err)

	req := gatepersist.Request{
		RunDir: legacyDir, RunID: "legacy-retry", EntityKey: "B001", EntityType: "bug",
		Gate: "code_review", SourceStatus: "code_review", Session: gatepersist.Session{ID: "s1"},
	}
	require.NoError(t, verifyCapturedCandidate(context.Background(), req, captured, legacyScopeBytes))
}

func seedQAReadScopeRequest(t *testing.T, root, base string, plan, scopeData []byte) gatepersist.Request {
	t.Helper()
	planRoot := t.TempDir()
	require.NoError(t, os.MkdirAll(filepath.Join(root, ".shark"), 0750))
	require.NoError(t, os.MkdirAll(filepath.Join(planRoot, "docs", "plan", "bugs"), 0750))
	require.NoError(t, os.WriteFile(filepath.Join(planRoot, "docs", "plan", "bugs", "B001.repair-plan.md"), plan, 0600))
	require.NoError(t, os.WriteFile(filepath.Join(root, ".shark", "scope.json"), scopeData, 0600))
	envelope, err := json.Marshal(workercontrol.Envelope{
		Kind: "final", RecommendedOutcome: "pass",
		Evidence: []workercontrol.EvidenceRef{
			{Kind: "bug_review_baseline", Pointer: base},
			{Kind: "bug_repair_plan", Pointer: "docs/plan/bugs/B001.repair-plan.md", Summary: fmt.Sprintf("sha256:%x", sha256.Sum256(plan))},
			{Kind: "bug_review_scope", Pointer: ".shark/scope.json", Summary: "sha256:" + coverageDigest(scopeData)},
		},
	})
	require.NoError(t, err)
	return gatepersist.Request{
		RunDir: filepath.Join(root, ".shark", "runs", "qa-check"), RunID: "qa-check", EntityKey: "B001", EntityType: "bug",
		Gate: "qa", SourceStatus: "qa", EvidenceRoot: root, PlanRoot: planRoot, EnvelopeJSON: envelope,
	}
}

func TestWrappedComparisonUnverifiedPreservesCause(t *testing.T) {
	err := wrapComparisonUnverified("run-42", fmt.Errorf("missing capture-scope"))
	require.True(t, errors.Is(err, errReviewComparisonUnverified))
	require.Contains(t, err.Error(), "run-42")
	require.Contains(t, err.Error(), "missing capture-scope")
}

func TestDispatchComparisonSkipsDuplicateSnapshotProof(t *testing.T) {
	f := tc002Fixture(t)
	tc004BindSummary(t, f)
	seed := &reviewPredecessorSeed{RunID: f.run, OperationDigest: f.digest, Commit: "deadbeef", SourceCommit: "deadbeef", Snapshot: true}
	credit := f.credit(0)
	comp := &comparisonFoldState{required: true, anchors: []*reviewPredecessorSeed{{RunID: f.run, OperationDigest: f.digest, Commit: "deadbeef", SourceCommit: "deadbeef", Snapshot: true}}}
	credit.activeHistoryLoaded = true
	credit.comparisonState = comp
	ctrl := &RunController{}
	got, err := ctrl.dispatchComparisonSeed(context.Background(), spawnStage{stageRun: stageRun{key: "B001", opts: RunOptions{ProjectRoot: f.root, RunID: "same"}}, stageN: 1}, "", t.TempDir(), seed, credit)
	require.NoError(t, err)
	require.Equal(t, comp.anchors, got)
}

func TestUnreadableLaterCoveragePreservesComparisonAnchorAndFailsScopeCause(t *testing.T) {
	f := tc002Fixture(t)
	missingScopeDir, err := gaterun.RunDir(f.root, "missing-scope")
	require.NoError(t, err)
	_, _, err = verifyParentCaptureSeed(gatepersist.Request{RunDir: missingScopeDir}, bugIntervalSummary{}, &gaterun.CaptureReceipt{})
	require.ErrorContains(t, err, "capture scope is missing")

	_, _, err = verifyParentCaptureSeed(gatepersist.Request{RunDir: filepath.Join(f.root, ".shark", "runs", "no-such-dir")}, bugIntervalSummary{}, &gaterun.CaptureReceipt{})
	require.ErrorContains(t, err, "read capture scope:")

	c := newRemovalCapture(t).selectPaths(t, `["a.go"]`)
	c.write(t, "a.go", "package sample\n// captured bad coverage\n")
	capRes, err := prepareParentReviewCapture(context.Background(), c.input)
	require.NoError(t, err)
	t.Cleanup(func() {
		_ = exec.Command("git", "-C", c.root, "worktree", "remove", "--force", capRes.WorkingDir).Run()
		_ = os.RemoveAll(filepath.Dir(capRes.WorkingDir))
	})
	receipt, exists, err := gaterun.ReadCaptureReceipt(capRes.RunDir)
	require.NoError(t, err)
	require.True(t, exists)
	require.NoError(t, os.WriteFile(filepath.Join(capRes.RunDir, "review-coverage.json"), []byte("{"), 0600))
	prior := gatepersist.Request{
		RunDir: capRes.RunDir, RunID: receipt.RunID, EntityKey: receipt.EntityKey,
		EntityType: models.EntityTypeBug, Gate: "code_review", SourceStatus: "code_review",
		Session: gatepersist.Session{ID: receipt.SessionID}, Role: gateresult.RoleSuccess,
	}
	require.False(t, capturedReviewPaidCoverage(context.Background(), prior, activeReviewEvent{}))
	cand, err := verifyCapturedComparisonCandidate(context.Background(), prior, bugIntervalSummary{RunID: receipt.RunID, Digest: strings.Repeat("a", 64)}, receipt, activeReviewEvent{}, true)
	require.NoError(t, err)
	require.NotNil(t, cand.seed)
	require.Equal(t, receipt.CandidateCommit, cand.seed.Commit)
	require.False(t, cand.paid)

	_, uncapReq := tc001ParentCoverageFixture(t, "fail")
	require.NoError(t, os.WriteFile(filepath.Join(uncapReq.RunDir, "review-coverage.json"), []byte("{"), 0600))
	uncapCand, err := verifyUncapturedComparisonCandidate(context.Background(), uncapReq, bugIntervalSummary{RunID: uncapReq.RunID, Digest: strings.Repeat("a", 64)}, activeReviewEvent{rootVerified: true})
	require.NoError(t, err)
	require.NotNil(t, uncapCand.seed)
	require.False(t, uncapCand.paid)
}

func TestHistoricalScopeErrorsPreserveReadCause(t *testing.T) {
	missingErr := checkPreEventComparison(&activeReviewEvent{review: true}, &comparisonFoldState{})
	require.ErrorContains(t, missingErr, "missing historical review scope")

	root := t.TempDir()
	scopeDir := filepath.Join(root, ".shark", "runs", "r1")
	require.NoError(t, os.MkdirAll(scopeDir, 0750))
	require.NoError(t, os.WriteFile(filepath.Join(scopeDir, "scope.json"), []byte("{"), 0600))
	envMalformed, err := json.Marshal(map[string]any{
		"kind": "final", "recommended_outcome": "fail",
		"evidence": []map[string]string{{"kind": "bug_review_scope", "pointer": ".shark/runs/r1/scope.json", "summary": "sha256:" + coverageDigest([]byte("{"))}},
	})
	require.NoError(t, err)
	decodeErr := checkPreEventComparison(&activeReviewEvent{review: true, prior: &gatepersist.Request{EvidenceRoot: root, EnvelopeJSON: envMalformed}}, &comparisonFoldState{})
	require.ErrorContains(t, decodeErr, "decode historical review scope:")

	envMissingFile, err := json.Marshal(map[string]any{
		"kind": "final", "recommended_outcome": "fail",
		"evidence": []map[string]string{{"kind": "bug_review_scope", "pointer": ".shark/runs/r1/absent.json", "summary": "sha256:" + coverageDigest([]byte("x"))}},
	})
	require.NoError(t, err)
	readErr := checkPreEventComparison(&activeReviewEvent{review: true, prior: &gatepersist.Request{EvidenceRoot: root, EnvelopeJSON: envMissingFile}}, &comparisonFoldState{})
	require.ErrorContains(t, readErr, "read historical review scope:")
}
