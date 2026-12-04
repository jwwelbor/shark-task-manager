package runner

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/jwwelbor/shark-task-manager/internal/gateresult"
	"github.com/stretchr/testify/require"
)

func TestB108MalformedFrozenApplicabilityRejectedAtReviewAdmissionAndQAReplay(t *testing.T) {
	decisionPath := filepath.Join("..", "..", "docs", "plan", "bugs", "B108.material-decisions-r39.md")
	source, err := os.ReadFile(decisionPath)
	require.NoError(t, err)
	malformed := []byte(strings.Replace(string(source), "\nMATERIAL_APPLIES_TO: B108\n", "\nMATERIAL_APPLIES_TO: B108,\n", 1))
	parsed := map[string]*frozenMaterialDecision{}
	require.ErrorContains(t, parseFrozenMaterialSource("decision.md", string(malformed), parsed), "invalid or repeated applicability")
	fixture := newB108MaterialAdmissionFixtureWithSource(t, malformed)
	frozen, err := exec.Command("git", "-C", fixture.root, "show", fixture.scope.CandidateCommit+":docs/plan/bugs/B108.material-decisions-r39.md").Output()
	require.NoError(t, err)
	require.Contains(t, string(frozen), "MATERIAL_APPLIES_TO: B108,")
	_, err = enumerateFrozenMaterialDecisions(context.Background(), fixture.scope)
	require.ErrorContains(t, err, "invalid or repeated applicability")
	for _, gate := range []string{"admission", "QA replay"} {
		t.Run(gate, func(t *testing.T) {
			req, evidence := fixture.reviewRequest(t, "B108", "missing")
			var err error
			if gate == "admission" {
				approval := fixture.approvals["B108"]
				err = admitBugDownstream(context.Background(), req, approval.notes, approval.history, func(value string) string { return value }, defaultBugSuccessTarget)
			} else {
				err = replayReviewForQA(context.Background(), req, gateresult.RoleSuccess, evidence, evidence, nil)
			}
			require.ErrorContains(t, err, "invalid or repeated applicability")
		})
	}
}
