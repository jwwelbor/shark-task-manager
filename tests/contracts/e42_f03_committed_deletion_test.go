package contracts

import (
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"testing"

	"github.com/jwwelbor/shark-task-manager/internal/gaterun"
	"github.com/stretchr/testify/require"
)

// A baseline-to-HEAD range that already contains a removal must still reach
// review and QA: the removed name is part of the change, not a capture error.
// A rename lists its new name; the old name reaches reviewers as rename context.
func TestTC007CommittedRemovalCapturesImplicitlyAndReachesQA(t *testing.T) {
	t.Parallel()
	cases := map[string]struct {
		git                      []string
		removed, listed, omitted string
	}{
		"deletion": {git: []string{"rm", "go.mod"}, removed: "go.mod", listed: "go.mod"},
		"rename": {git: []string{"mv", "scripts/check_file_length.go", "scripts/moved.go"},
			removed: "scripts/check_file_length.go", listed: "scripts/moved.go", omitted: "scripts/check_file_length.go"},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			f := prepareTC001CompleteReview(t)
			f.shark("release", "B001", "--session", "fixture-session")
			tc004PauseWorkflow(t, f)
			tc007CommitRemoval(t, f.project, tc.git...)
			receipt, resultPath, preview := tc007ImplicitReview(t, f)
			require.Contains(t, preview, tc.listed)
			if tc.omitted != "" {
				require.NotContains(t, preview, tc.omitted)
			}
			tc007AssertFrozenRemoval(t, receipt, tc.removed)
			tc007ApplyQA(t, f, resultPath, receipt)
		})
	}
}

func tc007CommitRemoval(t *testing.T, project string, args ...string) {
	t.Helper()
	for _, step := range [][]string{args, {"-c", "commit.gpgsign=false", "-c", "core.hooksPath=/dev/null", "commit", "-m", "remove path"}} {
		out, err := exec.Command("git", append([]string{"-C", project}, step...)...).CombinedOutput()
		require.NoError(t, err, string(out))
	}
}

// tc007ImplicitReview runs native review with no candidate paths file and
// returns the capture receipt, the result and the previewed fresh paths.
func tc007ImplicitReview(t *testing.T, f *bugPlanApprovalFixture) (*gaterun.CaptureReceipt, string, []string) {
	t.Helper()
	tools := t.TempDir()
	require.NoError(t, os.WriteFile(filepath.Join(tools, "codex"), []byte(tc004Provider), 0700))
	skill, err := filepath.Abs("../../skills/shark-rider/skills/deep-review")
	require.NoError(t, err)
	result, preview := filepath.Join(t.TempDir(), "result.json"), filepath.Join(t.TempDir(), "preview.json")
	tc004RunProvider(t, f, tools, skill, "", "", result, "pass", preview)
	dir, receipt := tc004FindCapture(t, f.project)
	t.Cleanup(func() { tc004RemoveSnapshot(f.project, receipt.CandidateRoot) })
	require.False(t, receipt.SelectionExplicit)
	coverage, exists, err := gaterun.ReadReviewCoverage(dir)
	require.NoError(t, err)
	require.True(t, exists)
	require.NotEmpty(t, coverage.CaptureDigest)
	var parsed struct {
		Units []struct {
			Path        string `json:"path"`
			Disposition string `json:"disposition"`
		} `json:"units"`
	}
	data, err := os.ReadFile(preview)
	require.NoError(t, err)
	require.NoError(t, json.Unmarshal(data, &parsed))
	var fresh []string
	for _, unit := range parsed.Units {
		require.Equal(t, "fresh", unit.Disposition)
		fresh = append(fresh, unit.Path)
	}
	return receipt, result, fresh
}

// tc007AssertFrozenRemoval checks that the frozen tree and patch keep the removal.
func tc007AssertFrozenRemoval(t *testing.T, receipt *gaterun.CaptureReceipt, removed string) {
	t.Helper()
	require.NoFileExists(t, filepath.Join(receipt.CandidateRoot, removed))
	patch := tc001GitBytes(t, receipt.CandidateRoot, "diff", "--no-renames", "--name-status", receipt.Baseline, receipt.CandidateCommit)
	require.Contains(t, string(patch), "D\t"+removed)
}

func tc007ApplyQA(t *testing.T, f *bugPlanApprovalFixture, resultPath string, receipt *gaterun.CaptureReceipt) {
	t.Helper()
	f.shark("claim", "B001", "--session", "qa-session", "--by", "test")
	cmd := exec.Command(f.binary, "run", "B001", "--apply-result", resultPath, "--run-id", "tc007-qa", "--session", "qa-session", "--workdir", receipt.CandidateRoot, "--db", f.dbPath, "--json")
	cmd.Dir = f.project
	out, err := cmd.CombinedOutput()
	require.NoError(t, err, string(out))
}
