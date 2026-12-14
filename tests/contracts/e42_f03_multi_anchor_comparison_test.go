package contracts

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	"github.com/jwwelbor/shark-task-manager/internal/gaterun"
	"github.com/stretchr/testify/require"
)

func TestCoveredUnlinkedReviewAdvancesComparison(t *testing.T) {
	t.Parallel()
	for _, mode := range []string{"complete-linked-control", "complete-unlinked"} {
		t.Run(mode, func(t *testing.T) {
			t.Parallel()
			x := tc004NewLifecycle(t)
			first, _ := x.run(t, "anchor", "fail", nil)
			x.develop(t, "anchor-dev")

			const tempPath = "middle_only.go"
			tmp := filepath.Join(x.f.project, tempPath)
			require.NoError(t, os.WriteFile(tmp, []byte("package p\nfunc middleOnly() {}\n"), 0600))
			require.NoError(t, os.WriteFile(x.paths, []byte(`["candidate.go","other.go","impact.go","middle_only.go"]`), 0600))
			var middle *gaterun.CaptureReceipt
			var middleCov *gaterun.ReviewCoverage
			if mode == "complete-unlinked" {
				middle, middleCov = runUnlinkedSeedRound(t, x)
			} else {
				middle, middleCov = x.run(t, "middle", "fail", nil)
			}
			require.NotNil(t, middleCov)
			require.Equal(t, first.RunID, middle.ComparisonRun)
			x.develop(t, "middle-dev")

			require.NoError(t, os.Remove(tmp))
			require.NoError(t, os.WriteFile(x.paths, []byte(`["candidate.go","other.go","impact.go"]`), 0600))
			last, lastCov := x.run(t, "successor", "pass", nil)
			require.NotNil(t, lastCov)
			preview := readSuccessorOnlyPreview(t, x.rounds["successor"].preview)
			require.Zero(t, preview.CarriedCount)
			require.Equal(t, middle.RunID, last.ComparisonRun)
			names := tc009Git(t, x.f.project, nil, "diff", "--name-status", middle.CandidateCommit, last.CandidateCommit)
			require.Contains(t, names, "D\t"+tempPath)
			tc002ApplyQA(t, x, "successor", "pass", "comparison-successor-qa")
			assertPathsInspectedAllSixAngles(t, preview, last.CandidateRoot, []string{tempPath})
		})
	}
}

func TestScopedIntermediateDeletionRemainsReviewable(t *testing.T) {
	t.Parallel()
	x := setupUnlinkedSuccessorLifecycle(t)
	commitCC044Files(t, x.f.project, "candidate.go", "pre_temp.go", "restored.go")
	first, _ := x.run(t, "anchor", "fail", nil)
	x.develop(t, "anchor-dev")

	prepareRenameAndRestoreCandidate(t, x, "middle")
	const middleOnly = "middle_only.go"
	path := filepath.Join(x.f.project, middleOnly)
	require.NoError(t, os.WriteFile(path, []byte("package p\nfunc middleOnly() {}\n"), 0600))
	commitCC044Files(t, x.f.project, "candidate.go", "pre_temp.go", "restored.go", "moved_temp.go", middleOnly)
	middle := tc009Git(t, x.f.project, nil, "rev-parse", "HEAD")
	applyUncapturedReviewResult(t, x, "scoped-middle", "fail", true)
	x.develop(t, "middle-dev")

	require.NoError(t, os.Remove(path))
	commitCC044Files(t, x.f.project, middleOnly)
	last, coverage := x.run(t, "successor", "pass", nil)
	require.NotNil(t, coverage)
	preview := readSuccessorOnlyPreview(t, x.rounds["successor"].preview)
	require.Zero(t, preview.CarriedCount)
	require.Equal(t, first.RunID, last.ComparisonRun)
	require.Len(t, last.AdditionalComparisons, 1)
	require.Contains(t, tc009Git(t, x.f.project, nil, "diff", "--name-status", middle, last.CandidateCommit), "D\t"+middleOnly)
	tc002ApplyQA(t, x, "successor", "pass", "scoped-successor-qa")
	assertPathsInspectedAllSixAngles(t, preview, last.CandidateRoot, []string{"pre_temp.go", "restored.go", middleOnly})
}

func assertPathsInspectedAllSixAngles(t *testing.T, preview successorOnlyPreviewDoc, root string, required []string) {
	t.Helper()
	packet, err := os.ReadFile(filepath.Join(root, ".shark", "angles.json"))
	require.NoError(t, err)
	var angles map[string]struct {
		ReviewedFiles []string `json:"reviewed_files"`
	}
	require.NoError(t, json.Unmarshal(packet, &angles))
	require.Len(t, angles, 6)
	for _, want := range required {
		require.Contains(t, preview.SuccessorOnlyPaths, want)
		for _, angle := range angles {
			require.Contains(t, angle.ReviewedFiles, want)
		}
	}
}
