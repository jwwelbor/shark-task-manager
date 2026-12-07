package runner

import (
	"github.com/stretchr/testify/require"
	"testing"
)

func TestTC001FailedReviewBodyRequiresCompleteConsistentVerdict(t *testing.T) {
	header := "**Verdict:** FAIL"
	body := "Scope: all candidate files and their related callers were inspected in this review. Findings: no scoped findings were recorded. VERDICT: FAIL"
	require.NoError(t, validateFailedReviewBody(header, body))
	require.Error(t, validateFailedReviewBody(header, body+" VERDICT: PASS"))
	require.Error(t, validateFailedReviewBody(header, body+" This review is unfinished."))
	require.Error(t, validateFailedReviewBody("**Verdict:** PASS", body))
}

func TestTC001CreditV2RequiresValidatedCoverageReceipt(t *testing.T) {
	f := newCreditFixture(t, nil)
	packet := f.packet(func(a *bugAngle) { a.CarriedUnits[0].Version = 2 })
	err := f.check(packet, f.credit(0))
	require.ErrorContains(t, err, "coverage receipt")
}

func TestTC001FailedReviewPreservesOpenBlockerDecision(t *testing.T) {
	finding := bugReviewDecision{File: "a.go", Line: 2, Rule: "BUG", Summary: "broken", Diagnosis: "wrong", Severity: "blocker", Disposition: "open", Reason: "not resolved"}
	require.NoError(t, validateBugReviewDecision(finding, "FAIL"))
	require.Error(t, validateBugReviewDecision(finding, "PASS"))
}

func TestTC001FailedReviewAngleRequiresMatchingOpenBlocker(t *testing.T) {
	finding := bugAngleFinding{File: "a.go", Line: 2, Rule: "BUG", Summary: "broken", Diagnosis: "wrong", Severity: "blocker"}
	decision := bugReviewDecision{File: "a.go", Line: 2, Rule: "BUG", Summary: "broken", Diagnosis: "wrong", Severity: "blocker", Disposition: "open", Reason: "not resolved"}
	match := newBugAngleMatcher(map[string]bugAngle{"a": {Findings: []bugAngleFinding{finding}}}, &bugReviewDecisionIndex{byFinding: map[bugFindingKey]bugReviewDecision{finding.site(): decision}})
	require.NoError(t, validateBugAngleFinding("a", finding, match, "FAIL"))
	require.Error(t, validateBugAngleFinding("a", finding, match, "PASS"))
}
