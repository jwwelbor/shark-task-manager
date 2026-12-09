package runner

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"github.com/jwwelbor/shark-task-manager/internal/gateresult"
	"github.com/jwwelbor/shark-task-manager/internal/gaterun"
	"github.com/stretchr/testify/require"
)

func TestTC001PreviouslyRecordedFailedV2ReceiptCannotFundCredit(t *testing.T) {
	scope := bugCandidateScope{BaseCommit: strings.Repeat("b", 40), CandidateCommit: strings.Repeat("c", 40), CandidateTree: strings.Repeat("d", 40), DiffSHA256: strings.Repeat("e", 64), RepairPlanSHA256: strings.Repeat("f", 64), ChangedFiles: reviewGitPaths{"a.go"}}
	req := tc001CoverageFixtureResult(t, t.TempDir(), scope, false, "v2fail")
	_, data, err := readBugEvidence(req, "bug_review_scope")
	require.NoError(t, err)
	require.NoError(t, json.Unmarshal(data, &scope))
	req.Role = gateresult.RoleSuccess
	record, err := failedCoverageRecord(req, scope, data)
	require.NoError(t, err)
	_, err = gaterun.CreateReviewCoverage(req.RunDir, record)
	require.NoError(t, err)
	req.Role = gateresult.RoleRouteRework
	require.ErrorContains(t, verifyFailedCoverageReceipt(context.Background(), req), "version 3")
}

func TestTC001HistoricalSuccessfulV2ReceiptKeepsLegacyFindingScope(t *testing.T) {
	scope := bugCandidateScope{BaseCommit: strings.Repeat("b", 40), CandidateCommit: strings.Repeat("c", 40), CandidateTree: strings.Repeat("d", 40), DiffSHA256: strings.Repeat("e", 64), RepairPlanSHA256: strings.Repeat("f", 64), ChangedFiles: reviewGitPaths{"a.go"}}
	req := tc001CoverageFixtureResult(t, t.TempDir(), scope, false, "pass")
	record, err := buildSuccessfulReviewCoverage(context.Background(), req, nil)
	require.NoError(t, err)
	_, err = gaterun.CreateReviewCoverage(req.RunDir, record)
	require.NoError(t, err)
	event, err := activeReviewEventFromReceipt(context.Background(), req)
	require.NoError(t, err)
	require.False(t, event.complete, "historical v2 success cannot clear unknown finding scope")
}
