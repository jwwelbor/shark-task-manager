package runner

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/jwwelbor/shark-task-manager/internal/gatepersist"
	"github.com/jwwelbor/shark-task-manager/internal/keys"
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
	require.False(t, keys.IsBugKey("B108,"))
	trials := []string{
		"MATERIAL_DECISION_SOURCE: DEC-1\nMATERIAL_APPLIES_TO: \n",
		"MATERIAL_DECISION_SOURCE: DEC-1\nMATERIAL_APPLIES_TO: B108\nMATERIAL_APPLIES_TO: B119\n",
		"MATERIAL_APPLIES_TO: B108\nMATERIAL_DECISION_SOURCE: DEC-1\n",
		"MATERIAL_DECISION_SOURCE: DEC-1\nMATERIAL_APPLIES_TO: B 108\n",
		"MATERIAL_DECISION_SOURCE: DEC-1\nMATERIAL_APPLIES_TO: B108\u00a0alias\n",
		"MATERIAL_DECISION_SOURCE: DEC-1\nMATERIAL_APPLIES_TO: B108\u2003alias\n",
		"MATERIAL_DECISION_SOURCE: DEC-1\nMATERIAL_APPLIES_TO: \u00a0B108\n",
		"MATERIAL_DECISION_SOURCE: DEC-1\nMATERIAL_APPLIES_TO: B108\u2003\n",
		"MATERIAL_DECISION_SOURCE: DEC-1\nMATERIAL_APPLIES_TO: B108,\n",
		"MATERIAL_DECISION_SOURCE: DEC-1\nMATERIAL_APPLIES_TO: TD-001\n",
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
	path := "docs/plan/bugs/B108.material-decisions-r39.md"
	root, _, candidate, _, _, _, _ := createB108MaterialCandidate(t)
	content, err := exec.Command("git", "-C", root, "show", candidate+":"+path).Output()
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
	require.Equal(t, map[string]bool{
		"docs/plan/bugs/B108.repair-plan-r39.md":      true,
		"docs/plan/bugs/B108.repair-plan-evidence.md": true,
		"tests/contracts/b108_cleanup_test.go":        true,
	}, cleanup.Artifacts)
	require.Equal(t, map[materialCriterionKey]bool{
		{"T-E40-F04-005", "internal/cli/commands/run_checkout.go", "AC-T4"}: true,
		{"E40-F04", "internal/cli/commands/run_checkout.go", "TC-013"}:      true,
		{"B119", "internal/runner/worktree_owned.go", "R11"}:                true,
	}, cleanup.Criteria)
	require.Equal(t, map[string]bool{
		"docs/plan/bugs/B108.repair-plan-r39.md":      true,
		"docs/plan/bugs/B108.repair-plan-evidence.md": true,
		"tests/contracts/b108_liveness_test.go":       true,
	}, liveness.Artifacts)
	require.Equal(t, map[materialCriterionKey]bool{
		{"T-E40-F04-005", "internal/cli/commands/run_session.go", "AC-T2"}: true,
		{"E40-F04", "internal/cli/commands/run_session.go", "TC-018"}:      true,
		{"E40-F04", "internal/runner/liveness.go", "TC-016a"}:              true,
		{"E40-F04", "internal/cli/commands/run_session.go", "TC-016b"}:     true,
	}, liveness.Criteria)

	assertB108SupersededSourceRejected(t, root, candidate, path, content)
}

func assertB108SupersededSourceRejected(t *testing.T, root, candidate, path string, content []byte) {
	t.Helper()
	assertActualB108SourceInventory(t, path)
	active, err := exec.Command("git", "-C", root, "grep", "-l", "-F", "-e", materialSourceMarker, candidate, "--").Output()
	require.NoError(t, err)
	require.Equal(t, candidate+":"+path+"\n", string(active))
	legacy := filepath.Join(root, "docs", "plan", "bugs", "B108.material-decisions-r38.md")
	require.NoError(t, os.WriteFile(legacy, content, 0o600))
	git := func(args ...string) string {
		out, err := exec.Command("git", append([]string{"-C", root, "-c", "commit.gpgsign=false", "-c", "core.hooksPath=/dev/null"}, args...)...).CombinedOutput()
		require.NoError(t, err, string(out))
		return strings.TrimSpace(string(out))
	}
	git("add", "docs/plan/bugs/B108.material-decisions-r38.md")
	git("commit", "-m", "restore superseded material decision source")
	scope := bugCandidateScope{ProjectRoot: root, CandidateCommit: git("rev-parse", "HEAD"), EntityKey: "B108"}
	_, err = enumerateFrozenMaterialDecisions(context.Background(), scope)
	require.ErrorContains(t, err, "invalid or duplicate decision")
}

func assertActualB108SourceInventory(t *testing.T, approvedPath string) {
	t.Helper()
	repoRoot, err := exec.Command("git", "rev-parse", "--show-toplevel").Output()
	require.NoError(t, err)
	root := strings.TrimSpace(string(repoRoot))
	commit, err := exec.Command("git", "-C", root, "rev-parse", "HEAD").Output()
	require.NoError(t, err)
	candidate := strings.TrimSpace(string(commit))
	paths, err := exec.Command("git", "-C", root, "ls-tree", "-rz", "--name-only", candidate, "--", "docs/plan/bugs/").Output()
	require.NoError(t, err)
	var active []string
	for _, item := range strings.Split(string(paths), "\x00") {
		if !strings.HasPrefix(item, "docs/plan/bugs/B108.material-decisions-") {
			continue
		}
		content, err := exec.Command("git", "-C", root, "show", candidate+":"+item).Output()
		require.NoError(t, err)
		if strings.Contains(string(content), materialSourceMarker) {
			active = append(active, item)
		}
	}
	require.Equal(t, []string{approvedPath}, active, "candidate tree must contain only the approved B108 material declaration")
}
