package runner

import (
	"context"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestTC004ReviewerAssignmentsSeparateFreshAndSuccessorContext(t *testing.T) {
	scope := bugCandidateScope{ChangedFiles: reviewGitPaths{"fresh.go", "carried.go"}, SuccessorDelta: json.RawMessage(`{"predecessor_commit":"p","changed_files":["fresh.go","restored.go"]}`)}
	preview := &ReviewPreview{Units: []ReviewPreviewUnit{{Path: "fresh.go", Angle: "a", Disposition: "fresh"}, {Path: "carried.go", Angle: "a", Disposition: "carried"}}}
	fresh, delta, err := reviewAssignmentPaths(scope, preview, "a")
	require.NoError(t, err)
	require.Equal(t, []string{"fresh.go"}, fresh)
	require.Equal(t, []string{"fresh.go", "restored.go"}, delta)
}

func TestTC004FrozenAssignmentsContainOnlyFreshPatchAndSuccessorDelta(t *testing.T) {
	root := t.TempDir()
	git := func(args ...string) string {
		t.Helper()
		command := exec.Command("git", append([]string{"-C", root, "-c", "user.name=Test", "-c", "user.email=test@example.invalid", "-c", "commit.gpgsign=false"}, args...)...)
		out, err := command.CombinedOutput()
		require.NoError(t, err, string(out))
		return strings.TrimSpace(string(out))
	}
	git("init", "-q")
	require.NoError(t, os.WriteFile(filepath.Join(root, "fresh"), []byte("base\n"), 0600))
	require.NoError(t, os.WriteFile(filepath.Join(root, "carry"), []byte("base\n"), 0600))
	require.NoError(t, os.WriteFile(filepath.Join(root, "old-name"), []byte("renamed content\n"), 0600))
	git("add", ".")
	git("commit", "-qm", "base")
	base := git("rev-parse", "HEAD")
	require.NoError(t, os.WriteFile(filepath.Join(root, "fresh"), []byte("candidate\n"), 0600))
	require.NoError(t, os.WriteFile(filepath.Join(root, "carry"), []byte("candidate\n"), 0600))
	git("commit", "-qam", "predecessor")
	predecessor := git("rev-parse", "HEAD")
	require.NoError(t, os.Rename(filepath.Join(root, "old-name"), filepath.Join(root, "new-name")))
	require.NoError(t, os.WriteFile(filepath.Join(root, "fresh"), []byte("successor\n"), 0600))
	git("add", "-A")
	git("commit", "-qam", "candidate")
	candidate := git("rev-parse", "HEAD")
	delta, err := json.Marshal(bugSuccessorDelta{PredecessorCommit: predecessor, ChangedFiles: reviewGitPaths{"fresh", "new-name"}})
	require.NoError(t, err)
	scope := bugCandidateScope{ProjectRoot: root, BaseCommit: base, CandidateCommit: candidate, ChangedFiles: reviewGitPaths{"carry", "fresh", "new-name"}, SuccessorDelta: delta}
	preview := &ReviewPreview{RunID: "run", ScopeDigest: "digest", CandidateCommit: candidate, SuccessorOnlyPaths: []string{"old-name"}, SuccessorOnlyCount: 1, CarryUnits: map[string][]bugCarriedUnit{}}
	for _, angle := range []string{"a", "b", "c", "d", "e", "f"} {
		preview.Units = append(preview.Units, ReviewPreviewUnit{Path: "carry", Angle: angle, Disposition: "carried"}, ReviewPreviewUnit{Path: "fresh", Angle: angle, Disposition: "fresh"}, ReviewPreviewUnit{Path: "new-name", Angle: angle, Disposition: "fresh"})
		preview.CarryUnits[angle] = []bugCarriedUnit{{Path: "carry"}}
	}
	assignments, err := writeReviewAssignments(context.Background(), scope, preview, t.TempDir())
	require.NoError(t, err)
	require.Equal(t, []string{"fresh", "new-name"}, assignments.Angles["a"].FreshPaths)
	require.Equal(t, []string{"fresh", "new-name"}, assignments.Angles["a"].DeltaPaths)
	require.Equal(t, []string{"old-name"}, assignments.Angles["a"].SuccessorOnlyPaths)
	require.Equal(t, []string{"old-name"}, assignments.Angles["a"].DeltaContext)
	countPreviewPaths(preview, scope.ChangedFiles)
	require.Equal(t, 2, preview.FreshCount)
	require.Equal(t, 1, preview.CarriedCount)
	assertRenamedAssignmentPatches(t, assignments.Angles["a"])
	assertRenamedAssignmentHandoff(t, scope, preview, assignments)
}

func assertRenamedAssignmentPatches(t *testing.T, assignment reviewAngleAssignment) {
	t.Helper()
	patch, err := os.ReadFile(assignment.BaseDiffPath)
	require.NoError(t, err)
	require.Contains(t, string(patch), "fresh")
	require.NotContains(t, string(patch), "carry")
	require.Contains(t, string(patch), "old-name")
	require.Equal(t, coverageDigest(patch), assignment.BaseDiffSHA256)
	successorPatch, err := os.ReadFile(assignment.DeltaDiffPath)
	require.NoError(t, err)
	require.Contains(t, string(successorPatch), "old-name")
	require.Contains(t, string(successorPatch), "new-name")
}

func assertRenamedAssignmentHandoff(t *testing.T, scope bugCandidateScope, preview *ReviewPreview, assignments *reviewAssignments) {
	t.Helper()
	preview.Assignments = assignments
	payload, err := json.Marshal(map[string]any{"scope": scope, "preview": preview, "receipt": map[string]string{"run_id": preview.RunID, "scope_digest": preview.ScopeDigest}, "dir": filepath.Dir(assignments.Angles["a"].BaseDiffPath)})
	require.NoError(t, err)
	command := exec.Command("python3", "-c", "import json,sys; from pathlib import Path; from review_assignments import verify_assignments; p=json.load(sys.stdin); verify_assignments(p['scope'],p['preview'],p['receipt'],Path(p['dir']))")
	command.Dir = "../../skills/shark-rider/skills/deep-review/scripts"
	command.Stdin = strings.NewReader(string(payload))
	output, err := command.CombinedOutput()
	require.NoError(t, err, string(output))
}
