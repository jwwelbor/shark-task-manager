package contracts

import (
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"testing"

	"github.com/stretchr/testify/require"
)

// The operator preview must refuse a Git path that JSON cannot carry, instead of
// printing U+FFFD and merging it with a genuinely different name.
func TestTC007CLIReviewPreviewRejectsUnrepresentableGitBytes(t *testing.T) {
	t.Parallel()
	if runtime.GOOS != "linux" {
		t.Skip("needs a filesystem that accepts non-UTF-8 names")
	}
	f := prepareTC001CompleteReview(t)
	f.shark("release", "B001", "--session", "fixture-session")
	tc004PauseWorkflow(t, f)
	require.NoError(t, os.WriteFile(filepath.Join(f.project, "x\xff.go"), []byte("package p\n"), 0600))
	selection := filepath.Join(t.TempDir(), "paths.json")
	require.NoError(t, os.WriteFile(selection, []byte(`["x\udcff.go"]`), 0600))
	skill, err := filepath.Abs("../../skills/shark-rider/skills/deep-review")
	require.NoError(t, err)
	cmd := exec.Command(f.binary, "run", "B001", "--harness", "codex", "--candidate-paths-file", selection, "--db", f.dbPath, "--json")
	cmd.Dir = f.project
	cmd.Env = append(os.Environ(), "DEEP_REVIEW_SKILL_DIR="+skill)
	output, err := cmd.CombinedOutput()
	require.NoError(t, err, string(output))
	_, receipt := tc004FindCapture(t, f.project)
	t.Cleanup(func() { tc004RemoveSnapshot(f.project, receipt.CandidateRoot) })
	require.Contains(t, string(output), "not valid UTF-8")

	preview := exec.Command(f.binary, "run", "B001", "--review-preview", receipt.RunID, "--db", f.dbPath, "--json")
	preview.Dir = f.project
	stdout, err := preview.Output()
	require.Error(t, err, string(stdout))
	require.NotContains(t, string(stdout), `�`)
	require.NotContains(t, string(stdout), `"units"`)
	exit, ok := err.(*exec.ExitError)
	require.True(t, ok)
	require.Contains(t, string(exit.Stderr)+string(stdout), "not valid UTF-8")
}
