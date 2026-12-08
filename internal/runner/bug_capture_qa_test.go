package runner

import (
	"context"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestCapturedFreshFallbackNeedsNoCoverageButCarriedUnitsDo(t *testing.T) {
	scope := bugCandidateScope{BaseCommit: strings.Repeat("b", 40), CandidateCommit: strings.Repeat("c", 40), CandidateTree: strings.Repeat("d", 40), DiffSHA256: strings.Repeat("e", 64), RepairPlanSHA256: strings.Repeat("f", 64), ChangedFiles: reviewGitPaths{"a.go"}}
	fresh := tc001CoverageFixtureResult(t, t.TempDir(), scope, false, "pass")
	require.NoError(t, verifyQACoverageOrFreshFallback(context.Background(), fresh))
	unit := bugCarriedUnit{Version: 2, Path: "a.go", Inputs: reviewGitPaths{}, DynamicLookup: new(bool)}
	carried := tc001CoverageFixtureCarried(t, t.TempDir(), scope, false, "pass", &unit)
	require.ErrorContains(t, verifyQACoverageOrFreshFallback(context.Background(), carried), "requires parent coverage")
}
