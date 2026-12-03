package runner

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/jwwelbor/shark-task-manager/internal/gatepersist"
	"github.com/stretchr/testify/require"
)

func initMaterialSourceFixture(t *testing.T, source string) (string, func(...string) string) {
	t.Helper()
	root := t.TempDir()
	git := func(args ...string) string {
		t.Helper()
		out, err := exec.Command("git", append([]string{"-C", root, "-c", "commit.gpgsign=false", "-c", "core.hooksPath=/dev/null"}, args...)...).CombinedOutput()
		require.NoError(t, err, string(out))
		return strings.TrimSpace(string(out))
	}
	git("init", "-b", "main")
	git("config", "user.name", "Test")
	git("config", "user.email", "test@example.invalid")
	git("commit", "--allow-empty", "-m", "baseline")
	require.NoError(t, os.MkdirAll(filepath.Join(root, "docs"), 0o700))
	require.NoError(t, os.WriteFile(filepath.Join(root, "docs", "decision.md"), []byte(source), 0o600))
	git("add", "docs/decision.md")
	git("commit", "-m", "add decision")
	return root, git
}

func TestMaterialDecisionApplicabilityUsesFrozenEntityMarker(t *testing.T) {
	root, git := initMaterialSourceFixture(t, "MATERIAL_DECISION_SOURCE: DEC-1\nMATERIAL_APPLIES_TO: B108\nMATERIAL_AFFECTS_ARTIFACT: docs/plan.md\n")
	envelope := []byte(`{"kind":"final","recommended_outcome":"pass","evidence":[],"gate_result":{"schema_version":1,"summary":"test"}}`)
	request := func(entity string) gatepersist.Request {
		return gatepersist.Request{EntityKey: entity, EnvelopeJSON: envelope}
	}
	scope := func(entity string) bugCandidateScope {
		return bugCandidateScope{EntityKey: entity, ProjectRoot: root, CandidateCommit: git("rev-parse", "HEAD")}
	}
	b108 := scope("B108")
	require.ErrorContains(t, validateBugReviewMaterialImpacts(context.Background(), request("B108"), b108, "", ""), "frozen source declares material decisions")
	require.NoError(t, validateBugReviewMaterialImpacts(context.Background(), request("B119"), scope("B119"), "", ""), "unrelated bug review")

	content := "MATERIAL_DECISION_SOURCE: DEC-1\nMATERIAL_APPLIES_TO: B119\nMATERIAL_AFFECTS_ARTIFACT: docs/plan.md\n"
	require.NoError(t, os.WriteFile(filepath.Join(root, "docs", "decision.md"), []byte(content), 0o600))
	git("add", "docs/decision.md")
	git("commit", "-m", "retarget decision")
	retargetedB108 := scope("B108")
	retargetedB119 := scope("B119")
	require.NoError(t, validateBugReviewMaterialImpacts(context.Background(), request("B108"), retargetedB108, "", ""))
	require.ErrorContains(t, validateBugReviewMaterialImpacts(context.Background(), request("B119"), retargetedB119, "", ""), "frozen source declares material decisions")
}

func TestParseFrozenMaterialSourceRejectsMalformedApplicability(t *testing.T) {
	trials := []string{
		"MATERIAL_DECISION_SOURCE: DEC-1\nMATERIAL_APPLIES_TO: \n",
		"MATERIAL_DECISION_SOURCE: DEC-1\nMATERIAL_APPLIES_TO: B108\nMATERIAL_APPLIES_TO: B119\n",
		"MATERIAL_APPLIES_TO: B108\nMATERIAL_DECISION_SOURCE: DEC-1\n",
		"MATERIAL_DECISION_SOURCE: DEC-1\nMATERIAL_APPLIES_TO: B 108\n",
	}
	for _, source := range trials {
		found := map[string]*frozenMaterialDecision{}
		require.Error(t, parseFrozenMaterialSource("docs/decision.md", source, found))
	}
}

func TestUnscopedLegacyMaterialDeclarationRemainsGlobal(t *testing.T) {
	found := map[string]*frozenMaterialDecision{
		"LEGACY": &frozenMaterialDecision{ID: "LEGACY", Source: "docs/legacy.md"},
	}
	for _, entity := range []string{"", "B108", "B119"} {
		got := map[string]*frozenMaterialDecision{"LEGACY": found["LEGACY"]}
		require.NoError(t, filterApplicableMaterialDecisions(got, entity))
		require.Contains(t, got, "LEGACY")
	}
	scoped := map[string]*frozenMaterialDecision{"SCOPED": &frozenMaterialDecision{ID: "SCOPED", AppliesTo: "B108"}}
	require.ErrorContains(t, filterApplicableMaterialDecisions(scoped, ""), "request entity key is missing")
}

func TestB108R39MaterialDecisionSourcePinsApprovedScopes(t *testing.T) {
	path := filepath.Join("..", "..", "docs", "plan", "bugs", "B108.material-decisions-r39.md")
	content, err := os.ReadFile(path)
	require.NoError(t, err)
	found := map[string]*frozenMaterialDecision{}
	require.NoError(t, parseFrozenMaterialSource(path, string(content), found))
	require.Len(t, found, 2)
	cleanup := found["B108-E40-F04-AC-T4-7096"]
	liveness := found["B108-E40-F04-AC-T2-7094"]
	require.NotNil(t, cleanup)
	require.NotNil(t, liveness)
	require.Equal(t, "B108", cleanup.AppliesTo)
	require.Equal(t, "B108", liveness.AppliesTo)
	require.Len(t, cleanup.Artifacts, 3)
	require.Len(t, cleanup.Criteria, 3)
	require.Len(t, liveness.Artifacts, 3)
	require.Len(t, liveness.Criteria, 4)
}
