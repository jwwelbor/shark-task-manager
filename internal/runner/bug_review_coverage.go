package runner

import (
	"bytes"
	"context"
	"crypto/sha256"
	"fmt"
	"strings"
	"unicode/utf8"

	"github.com/jwwelbor/shark-task-manager/internal/gatepersist"
	"github.com/jwwelbor/shark-task-manager/internal/gateresult"
	"github.com/jwwelbor/shark-task-manager/internal/gaterun"
	"github.com/jwwelbor/shark-task-manager/internal/models"
	"github.com/jwwelbor/shark-task-manager/internal/workflow"
)

// validateFailedReviewBody accepts a complete failed review without treating it
// as an approval. Its findings are evaluated separately before carry can occur.
func validateFailedReviewBody(header, body string) error {
	if !utf8.ValidString(body) || !statusSafeBody(body) || utf8.RuneCountInString(strings.TrimSpace(body)) < 80 {
		return fmt.Errorf("failed review report is incomplete")
	}
	if err := validateFailedVerdicts(header, body); err != nil {
		return err
	}
	if !bugReviewScopeWord.MatchString(body) || !bugReviewFindingsWord.MatchString(body) {
		return fmt.Errorf("failed review report lacks scope or findings")
	}
	return nil
}

func validateFailedVerdicts(header, body string) error {
	headerVerdict := bugReviewVerdict.FindStringSubmatch(header)
	bodyVerdicts := bugReviewVerdict.FindAllStringSubmatch(body, -1)
	if len(headerVerdict) != 2 || !strings.EqualFold(headerVerdict[1], "FAIL") || len(bodyVerdicts) == 0 {
		return fmt.Errorf("failed review verdict is missing")
	}
	for _, verdict := range bodyVerdicts {
		if !strings.EqualFold(verdict[1], "FAIL") {
			return fmt.Errorf("failed review verdict is inconsistent")
		}
	}
	return nil
}

func buildFailedReviewCoverage(ctx context.Context, req gatepersist.Request, credit *bugCredit) (gaterun.ReviewCoverage, error) {
	var record gaterun.ReviewCoverage
	if !isFailedReview(req) {
		return record, fmt.Errorf("failed coverage outcome or gate mismatch")
	}
	_, scopeData, err := readBugEvidence(req, "bug_review_scope")
	if err != nil {
		return record, err
	}
	var scope bugCandidateScope
	if err := decodeReviewJSON(scopeData, &scope); err != nil {
		return record, err
	}
	scope.EntityKey = req.EntityKey
	_, report, err := readBugEvidence(req, "bug_review_report")
	if err != nil {
		return record, err
	}
	header, body, ok := strings.Cut(string(report), "\n---\n")
	if !ok {
		return record, fmt.Errorf("review report header is missing")
	}
	if err := validateFailedCoverageReport(ctx, req, scope, scopeData, header, body, credit); err != nil {
		return record, err
	}
	return failedCoverageRecord(req, scope, scopeData)
}

func isFailedReview(req gatepersist.Request) bool {
	return req.EntityType == models.EntityTypeBug && req.Gate == "code_review" && req.SourceStatus == req.Gate && req.Role == gateresult.RoleRouteRework && req.OutcomeKey == "fail"
}

func validateFailedCoverageReport(ctx context.Context, req gatepersist.Request, scope bugCandidateScope, scopeData []byte, header, body string, credit *bugCredit) error {
	credit = credit.beginEvaluation()
	if err := validateBugReviewHeader(header, scope); err != nil {
		return err
	}
	if err := verifyReviewArtifactHash(header, "Retained scope", scopeData); err != nil {
		return err
	}
	if err := validateFailedReviewBody(header, body); err != nil {
		return err
	}
	six, err := bugReviewRunnerIsSix(header)
	if err != nil || !six {
		return fmt.Errorf("failed coverage requires six complete angles")
	}
	if err := validateBugReviewArtifacts(ctx, req, scope, header, body, credit); err != nil {
		return err
	}
	return credit.requireExpectedComparison(ctx, req, scope)
}

func failedCoverageRecord(req gatepersist.Request, scope bugCandidateScope, scopeData []byte) (gaterun.ReviewCoverage, error) {
	var record gaterun.ReviewCoverage
	angles, decisions, err := readUnambiguousReviewPackets(req)
	if err != nil {
		return record, err
	}
	return failedCoverageRecordFromPackets(req, scope, scopeData, angles, decisions)
}

func failedCoverageRecordFromPackets(req gatepersist.Request, scope bugCandidateScope, scopeData, angles, decisions []byte) (gaterun.ReviewCoverage, error) {
	var record gaterun.ReviewCoverage
	var packet bugReviewDecisions
	if err := decodeReviewJSON(decisions, &packet); err != nil || (packet.ReviewContractVersion != 2 && packet.ReviewContractVersion != 3) {
		return record, fmt.Errorf("failed coverage requires current packet")
	}
	if isFailedReview(req) && packet.ReviewContractVersion != 3 {
		return record, fmt.Errorf("failed coverage requires review packet version 3")
	}
	identity, err := coverageRunIdentity(req)
	if err != nil {
		return record, err
	}
	captureDigest, err := boundCaptureDigest(req, scope, scopeData)
	if err != nil {
		return record, err
	}
	return gaterun.ReviewCoverage{Version: 1, EntityKey: req.EntityKey, EntityType: string(req.EntityType), Gate: req.Gate, Outcome: req.OutcomeKey,
		SourceStatus: req.SourceStatus, RunID: req.RunID, OperationDigest: identity.OperationDigest, Baseline: scope.BaseCommit, PlanDigest: scope.RepairPlanSHA256,
		CandidateCommit: scope.CandidateCommit, CandidateTree: scope.CandidateTree, DiffDigest: scope.DiffSHA256,
		ScopeDigest: coverageDigest(scopeData), CaptureDigest: captureDigest, AnglesDigest: coverageDigest(angles), DecisionsDigest: coverageDigest(decisions)}, nil
}

func coverageRunIdentity(req gatepersist.Request) (*gaterun.RunIdentity, error) {
	identity, exists, err := gaterun.ReadIdentity(req.RunDir)
	if err != nil || !exists {
		return nil, fmt.Errorf("failed coverage run identity unavailable")
	}
	digest, err := gaterun.ComputeBoundOperationDigest(req.EntityKey, string(req.EntityType), req.SourceStatus, req.Gate, req.EnvelopeJSON, req.PlanRoot, req.PlanCommit, req.PlanBlob)
	if err != nil {
		return nil, err
	}
	digest, err = gaterun.BindSelectedCheckout(digest, req.EvidenceRoot)
	if err != nil {
		return nil, err
	}
	want := gaterun.RunIdentity{RunID: req.RunID, EntityKey: req.EntityKey, EntityType: string(req.EntityType), SourceStatus: req.SourceStatus, Gate: req.Gate, OperationDigest: digest, EvidenceRoot: req.EvidenceRoot, PlanRoot: req.PlanRoot, PlanCommit: req.PlanCommit, PlanBlob: req.PlanBlob}
	if identity.RunID != req.RunID || gaterun.VerifyRunIdentity(identity, want) != nil {
		return nil, fmt.Errorf("failed coverage run identity mismatch")
	}
	return identity, nil
}

func coverageDigest(data []byte) string { return fmt.Sprintf("%x", sha256.Sum256(data)) }

func verifyFailedCoverageReceipt(ctx context.Context, req gatepersist.Request) error {
	return verifyCoverageReceipt(ctx, req, false)
}

func verifyCoverageReceipt(ctx context.Context, req gatepersist.Request, success bool) error {
	retained, exists, err := gaterun.ReadReviewCoverage(req.RunDir)
	if err != nil || !exists {
		return fmt.Errorf("validated coverage receipt is unavailable")
	}
	if (success && !isSuccessfulReview(req)) || (!success && !isFailedReview(req)) {
		return fmt.Errorf("validated coverage receipt outcome mismatch")
	}
	// The immutable parent receipt attests that the complete predecessor was
	// validated at its own gate. Re-read all bound artifacts here, but do not
	// recursively re-admit unrelated units it carried in that earlier review.
	current, err := coverageRecordFromEvidenceWithContext(ctx, req)
	if err != nil {
		return err
	}
	if *retained != current {
		return fmt.Errorf("validated coverage receipt does not match the retained review")
	}
	return nil
}

func coverageRecordFromEvidence(req gatepersist.Request) (gaterun.ReviewCoverage, error) {
	return coverageRecordFromEvidenceWithContext(context.Background(), req)
}

func coverageRecordFromEvidenceWithContext(ctx context.Context, req gatepersist.Request) (gaterun.ReviewCoverage, error) {
	var empty gaterun.ReviewCoverage
	if _, _, err := readBugEvidence(req, "bug_review_report"); err != nil {
		return empty, err
	}
	_, scopeData, err := readBugEvidence(req, "bug_review_scope")
	if err != nil {
		return empty, err
	}
	var scope bugCandidateScope
	if err := decodeReviewJSON(scopeData, &scope); err != nil {
		return empty, err
	}
	angles, decisions, err := readUnambiguousReviewPackets(req)
	if err != nil {
		return empty, err
	}
	if err := verifyReceiptSuccessorOnlyCoverageBytes(ctx, req, scope, angles); err != nil {
		return empty, err
	}
	return failedCoverageRecordFromPackets(req, scope, scopeData, angles, decisions)
}

func (c *bugCredit) verifyFailedPredecessor(ctx context.Context, req gatepersist.Request, meta bugApprovalNote, entry *models.EntityHistory) error {
	if !c.matchesFailedCoverageTransition(entry, meta) {
		return fmt.Errorf("failed coverage is not bound to an applied transition")
	}
	if !matchesFailedCoverageMetadata(meta, req) {
		return fmt.Errorf("failed coverage metadata mismatch")
	}
	state, exists, err := gaterun.LoadOperationState(req.RunDir)
	if err != nil || !exists || !matchesBugApprovalState(state, req, meta, "code_review") {
		return fmt.Errorf("failed coverage operation is not committed")
	}
	data, exists, err := gaterun.ReadResult(req.RunDir)
	if err != nil || !exists || !bytes.Equal(data, req.EnvelopeJSON) {
		return fmt.Errorf("failed coverage result mismatch")
	}
	return verifyFailedCoverageReceipt(ctx, req)
}

func matchesFailedCoverageMetadata(meta bugApprovalNote, req gatepersist.Request) bool {
	return meta.Gate == "code_review" && meta.Role == "route_rework" && meta.Outcome == "fail" && meta.RunID == req.RunID
}

func (c *bugCredit) matchesFailedCoverageTransition(entry *models.EntityHistory, meta bugApprovalNote) bool {
	if c.normalize == nil || entry == nil || entry.Forced || entry.FromStatus == nil || entry.Notes == nil {
		return false
	}
	role, bound := c.boundDestination(entry, "code_review", "fail")
	return bound && role == gateresult.RoleRouteRework && c.normalize(*entry.FromStatus) == "code_review" && *entry.Notes == gatepersist.BoundTransitionReason("code_review", "fail", meta.RunID, meta.Digest)
}

// reviewDestinationBound requires a code review event, the only kind that can
// clear findings, to have reached its configured target. Other gates only
// invalidate, and must stay readable after their routes are edited.
func (c *bugCredit) reviewDestinationBound(entry *models.EntityHistory, summary bugIntervalSummary) bool {
	if summary.Gate != "code_review" {
		return true
	}
	_, bound := c.boundDestination(entry, summary.Gate, summary.Outcome)
	return bound
}

// boundDestination reports whether entry moved to the configured target of the
// gate outcome, and that outcome's role. A bound reason alone does not prove
// which transition was applied; an unknown route proves nothing.
func (c *bugCredit) boundDestination(entry *models.EntityHistory, gate, outcome string) (gateresult.OutcomeRole, bool) {
	if c.route == nil || c.normalize == nil {
		return "", false
	}
	target, role, ok := c.route(gate, outcome)
	return role, ok && strings.EqualFold(c.normalize(entry.ToStatus), c.normalize(target))
}

func PrepareBugReviewCoverage(ctx context.Context, req gatepersist.Request, notes gatepersist.NoteReader, history gatepersist.HistoryReader, wf *workflow.Service) error {
	if !isFailedReview(req) && !isSuccessfulReview(req) {
		return nil
	}
	_, retained, err := gaterun.ReadReviewCoverage(req.RunDir)
	if err != nil {
		return err
	}
	if !retained {
		_, captured, err := gaterun.ReadCaptureReceipt(req.RunDir)
		if err != nil {
			return err
		}
		if !captured {
			return nil
		}
	}
	record, err := prepareFailedReviewCoverage(ctx, req, notes, history, wf)
	if err != nil {
		_, exists, readErr := gaterun.ReadReviewCoverage(req.RunDir)
		if readErr != nil || exists {
			return fmt.Errorf("existing review coverage no longer validates: %w", err)
		}
		// Incomplete failure evidence still routes to rework without credit.
		return nil
	}
	_, err = gaterun.CreateReviewCoverage(req.RunDir, record)
	return err
}

func prepareFailedReviewCoverage(ctx context.Context, req gatepersist.Request, notes gatepersist.NoteReader, history gatepersist.HistoryReader, wf *workflow.Service) (gaterun.ReviewCoverage, error) {
	var empty gaterun.ReviewCoverage
	if notes == nil || history == nil {
		return empty, fmt.Errorf("review coverage requires parent approval readers")
	}
	normalize := func(value string) string { return value }
	resolve := defaultBugSuccessTarget
	if wf != nil {
		normalize, resolve = wf.NormalizeStatus, BugApprovalTargetResolver(wf)
	}
	if err := verifyBugEvidenceRoot(ctx, req); err != nil {
		return empty, err
	}
	if err := verifyBugPriorGate(ctx, req, notes, history, bugPriorSpec{"plan_review", "bug_repair_plan"}, normalize, resolve); err != nil {
		return empty, err
	}
	if _, err := readBugReviewScope(ctx, req); err != nil {
		return empty, err
	}
	var route bugOutcomeTarget
	if wf != nil {
		route = bugOutcomeResolver(wf)
	}
	credit := &bugCredit{notes: notes, history: history, normalize: normalize, resolve: resolve, route: route}
	if isSuccessfulReview(req) {
		return buildSuccessfulReviewCoverage(ctx, req, credit)
	}
	return buildFailedReviewCoverage(ctx, req, credit)
}

func isSuccessfulReview(req gatepersist.Request) bool {
	return req.EntityType == models.EntityTypeBug && req.Gate == "code_review" && req.SourceStatus == req.Gate && req.Role == gateresult.RoleSuccess && req.OutcomeKey != ""
}

func buildSuccessfulReviewCoverage(ctx context.Context, req gatepersist.Request, credit *bugCredit) (gaterun.ReviewCoverage, error) {
	var record gaterun.ReviewCoverage
	if !isSuccessfulReview(req) {
		return record, fmt.Errorf("successful coverage outcome or gate mismatch")
	}
	if err := verifyBugReviewEvidence(ctx, req, credit); err != nil {
		return record, err
	}
	_, report, err := readBugEvidence(req, "bug_review_report")
	if err != nil {
		return record, err
	}
	header, _, ok := strings.Cut(string(report), "\n---\n")
	if !ok {
		return record, fmt.Errorf("review report header is missing")
	}
	six, err := bugReviewRunnerIsSix(header)
	if err != nil || !six {
		return record, fmt.Errorf("coverage requires six complete angles")
	}
	_, scopeData, err := readBugEvidence(req, "bug_review_scope")
	if err != nil {
		return record, err
	}
	var scope bugCandidateScope
	if err := decodeReviewJSON(scopeData, &scope); err != nil {
		return record, err
	}
	return failedCoverageRecord(req, scope, scopeData)
}
