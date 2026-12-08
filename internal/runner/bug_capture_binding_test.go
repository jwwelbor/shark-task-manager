package runner

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestCaptureReceiptBindsScopeAndRun(t *testing.T) {
	_, req := tc001ParentCoverageFixture(t, "fail")
	_, data, err := readBugEvidence(req, "bug_review_scope")
	require.NoError(t, err)
	var scope bugCandidateScope
	require.NoError(t, json.Unmarshal(data, &scope))
	digest, err := boundCaptureDigest(req, scope, data)
	require.NoError(t, err)
	require.NotEmpty(t, digest)
	scope.CandidateTree = strings.Repeat("c", 40)
	_, err = boundCaptureDigest(req, scope, data)
	require.Error(t, err)
}
