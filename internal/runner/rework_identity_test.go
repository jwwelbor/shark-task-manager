package runner

import (
	"context"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"testing"

	"github.com/jwwelbor/shark-task-manager/internal/config"
	"github.com/jwwelbor/shark-task-manager/internal/workflow"
	"github.com/stretchr/testify/require"
)

func candidateDigestForTest(t *testing.T, root string) string {
	t.Helper()
	pin := pinCheckout(root)
	defer pin.close()
	digest, err := reworkCandidateDigest(context.Background(), RunOptions{ProjectRoot: root, WorkingDir: root}, pin)
	require.NoError(t, err)
	return digest
}

func TestB092_C04_CandidateUntrackedAndStable(t *testing.T) {
	root := reworkRepo(t)
	base := candidateDigestForTest(t, root)
	require.Equal(t, base, candidateDigestForTest(t, root))
	reworkWrite(t, root, "new.txt", "one\n")
	first := candidateDigestForTest(t, root)
	require.NotEqual(t, base, first)
	reworkWrite(t, root, "new.txt", "two\n")
	require.NotEqual(t, first, candidateDigestForTest(t, root))
}

func TestB092_C04_CandidateTrackedDiffs(t *testing.T) {
	t.Run("staged and unstaged", func(t *testing.T) {
		root := reworkRepo(t)
		base := candidateDigestForTest(t, root)
		reworkWrite(t, root, "source.txt", "staged\n")
		reworkGit(t, root, "add", "source.txt")
		staged := candidateDigestForTest(t, root)
		require.NotEqual(t, base, staged)
		reworkWrite(t, root, "source.txt", "unstaged\n")
		require.NotEqual(t, staged, candidateDigestForTest(t, root))
	})
	t.Run("compensating edits", func(t *testing.T) {
		root := reworkRepo(t)
		base := candidateDigestForTest(t, root)
		reworkWrite(t, root, "source.txt", "staged\n")
		reworkGit(t, root, "add", "source.txt")
		reworkWrite(t, root, "source.txt", "one\n")
		require.NotEqual(t, base, candidateDigestForTest(t, root))
	})
}

func TestB092_C04_CandidateHeadAndSelectedCheckout(t *testing.T) {
	root := reworkRepo(t)
	beforeCommit := candidateDigestForTest(t, root)
	reworkGit(t, root, "commit", "--allow-empty", "-qm", "new head")
	require.NotEqual(t, beforeCommit, candidateDigestForTest(t, root))

	parent := reworkRepo(t)
	selected := reworkRepo(t)
	reworkWrite(t, selected, "source.txt", "selected\n")
	reworkGit(t, selected, "add", "source.txt")
	reworkGit(t, selected, "commit", "-qm", "selected change")
	require.NotEqual(t, candidateDigestForTest(t, parent), candidateDigestForTest(t, selected))
}

func TestB092_C07_CandidateIgnoreModeAndSymlinks(t *testing.T) {
	t.Run("ignored output", func(t *testing.T) {
		root := reworkRepo(t)
		reworkWrite(t, root, ".gitignore", "cache/\n")
		reworkGit(t, root, "add", ".gitignore")
		reworkGit(t, root, "commit", "-qm", "ignore cache")
		before := candidateDigestForTest(t, root)
		reworkWrite(t, root, "cache/output.txt", "generated\n")
		require.Equal(t, before, candidateDigestForTest(t, root))
	})
	t.Run("executable modes", func(t *testing.T) {
		root := reworkRepo(t)
		before := candidateDigestForTest(t, root)
		path := filepath.Join(root, "source.txt")
		require.NoError(t, os.Chmod(path, 0o755))
		require.NotEqual(t, before, candidateDigestForTest(t, root))
		reworkWrite(t, root, "new.txt", "plain file\n")
		plain := candidateDigestForTest(t, root)
		require.NoError(t, os.Chmod(filepath.Join(root, "new.txt"), 0o755))
		require.NotEqual(t, plain, candidateDigestForTest(t, root))
	})
	t.Run("symlink target without following", func(t *testing.T) {
		root := reworkRepo(t)
		outside := filepath.Join(t.TempDir(), "outside.txt")
		require.NoError(t, os.WriteFile(outside, []byte("first"), 0o600))
		require.NoError(t, os.Symlink(outside, filepath.Join(root, "outside-link")))
		before := candidateDigestForTest(t, root)
		require.NoError(t, os.WriteFile(outside, []byte("changed outside"), 0o600))
		require.Equal(t, before, candidateDigestForTest(t, root))
		secondOutside := filepath.Join(t.TempDir(), "other.txt")
		require.NoError(t, os.WriteFile(secondOutside, []byte("changed outside"), 0o600))
		require.NoError(t, os.Remove(filepath.Join(root, "outside-link")))
		require.NoError(t, os.Symlink(secondOutside, filepath.Join(root, "outside-link")))
		require.NotEqual(t, before, candidateDigestForTest(t, root))
	})
}

func TestB092_C07_CandidateErrorsAndLimits(t *testing.T) {
	_, err := reworkCandidateDigest(context.Background(), RunOptions{WorkingDir: t.TempDir()}, checkoutPin{})
	require.Error(t, err)

	root := reworkRepo(t)
	pin := pinCheckout(root)
	defer pin.close()
	moved := root + "-moved"
	require.NoError(t, os.Rename(root, moved))
	require.NoError(t, os.Mkdir(root, 0o755))
	_, err = reworkCandidateDigest(context.Background(), RunOptions{WorkingDir: root, ProjectRoot: root}, pin)
	require.ErrorContains(t, err, "replaced")

	root = reworkRepo(t)
	reworkWrite(t, root, "new.txt", "some content")
	limits := defaultCandidateLimits
	limits.untracked = 0
	limitedPin := pinCheckout(root)
	_, err = boundedCandidateDigest(context.Background(), RunOptions{WorkingDir: root, ProjectRoot: root}, limitedPin, limits)
	require.ErrorContains(t, err, "untracked files")
	limits = defaultCandidateLimits
	limits.fileBytes = 1
	_, err = boundedCandidateDigest(context.Background(), RunOptions{WorkingDir: root, ProjectRoot: root}, limitedPin, limits)
	limitedPin.close()
	require.Error(t, err)
}

func TestB092_C05_C06_EvidenceIdentity(t *testing.T) {
	route := reworkRoute{outcome: "replan", role: "route_rework", configured: "repair_plan"}
	observationDigest := fmt.Sprintf("sha256:%064d", 1)
	first := fmt.Sprintf(`{"evidence":[{"kind":"bug_parent_triage_observation","pointer":".shark/runs/run-a/triage.json","summary":%q}],"gate_result":{"schema_version":1,"summary":"same","findings":[{"severity":"major","class_key":"C2","class_statement":"second","fingerprint":"f2","affected_ids":["b","a"],"evidence_pointers":["z","a"],"disposition":"open"},{"severity":"blocker","class_key":"C1","class_statement":"first","fingerprint":"f1","disposition":"open"}]}}`, observationDigest)
	second := fmt.Sprintf(`{"gate_result":{"findings":[{"disposition":"open","fingerprint":"f1","class_statement":"first","class_key":"C1","severity":"blocker"},{"disposition":"open","evidence_pointers":["a","z"],"affected_ids":["a","b"],"fingerprint":"f2","class_statement":"second","class_key":"C2","severity":"major"}],"summary":"same","schema_version":1},"evidence":[{"summary":%q,"pointer":".shark/runs/run-b/triage.json","kind":"bug_parent_triage_observation"}]}`, observationDigest)
	firstDigest, err := gateEvidenceDigest([]byte(first), route, "run-a")
	require.NoError(t, err)
	secondDigest, err := gateEvidenceDigest([]byte(second), route, "run-b")
	require.NoError(t, err)
	require.Equal(t, firstDigest, secondDigest)
	changed := fmt.Sprintf(`{"gate_result":{"schema_version":1,"summary":"changed","findings":[{"severity":"blocker","class_key":"C1","class_statement":"first","fingerprint":"f1","disposition":"open"}]},"evidence":[{"kind":"bug_parent_triage_observation","pointer":".shark/runs/run-a/triage.json","summary":"sha256:%064d"}]}`, 2)
	changedDigest, err := gateEvidenceDigest([]byte(changed), route, "run-a")
	require.NoError(t, err)
	require.NotEqual(t, firstDigest, changedDigest)

	reply := reworkRoute{outcome: "fail", role: legacyRouteRework, configured: "draft"}
	bare, err := replyEvidenceDigest("same finding\nRECOMMENDED OUTCOME: fail", reply)
	require.NoError(t, err)
	jsonToken, err := replyEvidenceDigest("same finding\n{\"outcome\":\"fail\"}", reply)
	require.NoError(t, err)
	require.Equal(t, bare, jsonToken)
	changedReply, err := replyEvidenceDigest("different finding\nRECOMMENDED OUTCOME: fail", reply)
	require.NoError(t, err)
	require.NotEqual(t, bare, changedReply)
	otherOutcome := reply
	otherOutcome.outcome = "replan"
	other, err := replyEvidenceDigest("same finding\nRECOMMENDED OUTCOME: replan", otherOutcome)
	require.NoError(t, err)
	require.NotEqual(t, bare, other)
}

var expectedRolelessOutcomeInventory = map[string]bool{
	"bug research fail":               true,
	"change research fail":            true,
	"task development fail":           true,
	"epic assessment fail":            true,
	"epic refinement fail":            true,
	"epic research fail":              true,
	"epic design fail":                true,
	"epic design needs_refinement":    true,
	"epic decomposition fail":         true,
	"epic integration_review fail":    true,
	"feature assessment fail":         true,
	"feature research fail":           true,
	"feature task_generation fail":    true,
	"tech_debt research fail":         true,
	"bug research blocked":            false,
	"bug research on_hold":            false,
	"bug research pass":               false,
	"change research blocked":         false,
	"change research on_hold":         false,
	"change research pass":            false,
	"task development blocked":        false,
	"task development on_hold":        false,
	"task development pass":           false,
	"epic assessment blocked":         false,
	"epic assessment cancelled":       false,
	"epic assessment on_hold":         false,
	"epic assessment pass":            false,
	"epic refinement blocked":         false,
	"epic refinement on_hold":         false,
	"epic refinement pass":            false,
	"epic research blocked":           false,
	"epic research on_hold":           false,
	"epic research pass":              false,
	"epic design blocked":             false,
	"epic design cancelled":           false,
	"epic design on_hold":             false,
	"epic design pass":                false,
	"epic decomposition blocked":      false,
	"epic decomposition cancelled":    false,
	"epic decomposition on_hold":      false,
	"epic decomposition pass":         false,
	"epic integration_review blocked": false,
	"epic integration_review on_hold": false,
	"epic integration_review pass":    false,
	"feature assessment blocked":      false,
	"feature assessment cancelled":    false,
	"feature assessment on_hold":      false,
	"feature assessment pass":         false,
	"feature research blocked":        false,
	"feature research on_hold":        false,
	"feature research simple":         false,
	"feature research standard":       false,
	"feature research pass":           false,
	"feature task_generation blocked": false,
	"feature task_generation on_hold": false,
	"feature task_generation pass":    false,
	"tech_debt research blocked":      false,
	"tech_debt research cancelled":    false,
	"tech_debt research pass":         false,
	"tech_debt research wont_fix":     false,
}

// rolelessInventory classifies every undeclared outcome of the worker steps in
// the owner-named workflows.
func rolelessInventory(root *workflow.Service) map[string]bool {
	found := map[string]bool{}
	for _, level := range rolelessReworkLevels {
		maps.Copy(found, rolelessLevelInventory(level, root.ForLevel(level)))
	}
	return found
}

func rolelessLevelInventory(level string, flow *workflow.Service) map[string]bool {
	found := map[string]bool{}
	eachWorkerOutcome(flow, func(step, outcome, target string, declared bool) {
		if !declared {
			found[level+" "+step+" "+outcome] = rolelessRework(flow, step, outcome, target)
		}
	})
	return found
}

func eachWorkerOutcome(flow *workflow.Service, visit func(step, outcome, target string, declared bool)) {
	for name, step := range flow.GetWorkflow().Steps {
		if step.Action != config.ActionSpawnAgent && step.Action != config.ActionCheckOrResume {
			continue
		}
		for outcome, target := range step.Outcomes {
			_, declared := step.OutcomeRoles[outcome]
			visit(name, outcome, target, declared)
		}
	}
}

func TestB092_C08_C18_RolelessOutcomeInventory(t *testing.T) {
	root := workflow.NewService("")
	require.Equal(t, expectedRolelessOutcomeInventory, rolelessInventory(root))

	t.Run("an added back-route fails the inventory", func(t *testing.T) {
		flow := root.ForLevel("task")
		step, ok := flow.GetWorkflow().Steps["development"]
		require.True(t, ok)
		step.Outcomes["redo"] = "draft"
		defer delete(step.Outcomes, "redo")
		found := rolelessLevelInventory("task", flow)
		require.True(t, found["task development redo"])
		require.NotContains(t, expectedRolelessOutcomeInventory, "task development redo")
	})
}
