package contracts

import (
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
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
			if mode == "complete-linked-control" {
				installLinkedComparisonProvider(t, x)
			}
			first, firstCov := x.run(t, "anchor", "fail", nil)
			require.NotNil(t, firstCov)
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
			last, lastCov := x.run(t, "successor", "pass", x.unitManifest(t, middle, middleCov, "other.go"))
			require.NotNil(t, lastCov)
			preview := readSuccessorOnlyPreview(t, x.rounds["successor"].preview)
			if mode == "complete-linked-control" {
				require.Equal(t, 1, preview.CarriedCount)
			} else {
				require.Zero(t, preview.CarriedCount)
			}
			require.Equal(t, middle.RunID, last.ComparisonRun)
			require.Contains(t, tc009Git(t, x.f.project, nil, "diff", "--name-status", middle.CandidateCommit, last.CandidateCommit), "D\t"+tempPath)
			tc002ApplyQA(t, x, "successor", "pass", "comparison-successor-qa")
			assertPathsInspectedAllSixAngles(t, preview, last.CandidateRoot, []string{tempPath})
		})
	}
}

func installLinkedComparisonProvider(t *testing.T, x *tc004Lifecycle) {
	t.Helper()
	linkedProvider := strings.Replace(tc004Provider, "if os.environ.get('TC004_FINDING') == 'yes':", "if os.environ.get('TC004_OUTCOME') == 'fail':", 1)
	linkedProvider = strings.Replace(linkedProvider, "if os.environ.get('TC004_GATE_FINDING') == 'yes':", "if os.environ.get('TC004_OUTCOME') == 'fail':", 1)
	linkedProvider = strings.Replace(linkedProvider, "'severity':'minor','class_key':'own','class_statement':'own issue','fingerprint':'own','disposition':'fixed'", "'severity':'blocker','class_key':'wrong-result','class_statement':'candidate returns a wrong result','fingerprint':'wrong-result-a','disposition':'open','review_finding_ids':['F-1']", 1)
	require.Contains(t, linkedProvider, "'review_finding_ids':['F-1']")
	require.NoError(t, os.WriteFile(filepath.Join(x.tools, "codex"), []byte(linkedProvider), 0700))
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
	assertAdditionalDeltaPatchesContain(t, x.rounds["successor"].preview, "func middleOnly()")
	tc002ApplyQA(t, x, "successor", "pass", "scoped-successor-qa")
	assertPathsInspectedAllSixAngles(t, preview, last.CandidateRoot, []string{"pre_temp.go", "restored.go", middleOnly})
}

func TestScopedIntermediateDeletionRejectsOmittedPath(t *testing.T) {
	t.Parallel()
	x := setupUnlinkedSuccessorLifecycle(t)
	commitCC044Files(t, x.f.project, "candidate.go", "pre_temp.go", "restored.go")
	_, _ = x.run(t, "anchor", "fail", nil)
	x.develop(t, "anchor-dev")

	prepareRenameAndRestoreCandidate(t, x, "middle")
	const middleOnly = "middle_only.go"
	path := filepath.Join(x.f.project, middleOnly)
	require.NoError(t, os.WriteFile(path, []byte("package p\nfunc middleOnly() {}\n"), 0600))
	commitCC044Files(t, x.f.project, "candidate.go", "pre_temp.go", "restored.go", "moved_temp.go", middleOnly)
	applyUncapturedReviewResult(t, x, "scoped-middle", "fail", true)
	x.develop(t, "middle-dev")

	require.NoError(t, os.Remove(path))
	commitCC044Files(t, x.f.project, middleOnly)
	installTC005NativeWriterProvider(t, x, "none", middleOnly)
	succDir, succ, obs := tc005RunOmissionAttempt(t, x, []byte(`{}`), "pass")
	assertTC005WriterObservation(t, obs, middleOnly, "none")
	x.f.shark("claim", "B001", "--session", succ.SessionID, "--by", "test")
	forged := tc005ForgeMissingSuccessorOnlyEnvelope(t, x.f, succ, "none", middleOnly, "pass")
	apply := exec.Command(x.f.binary, "run", "B001", "--apply-result", forged, "--run-id", succ.RunID, "--session", succ.SessionID, "--workdir", succ.CandidateRoot, "--db", x.f.dbPath, "--json")
	apply.Dir = x.f.project
	applyOut, applyErr := apply.CombinedOutput()
	require.Error(t, applyErr)
	require.Contains(t, string(applyOut), `missing \"middle_only.go\"`)
	require.Contains(t, string(x.f.shark("get", "B001")), `"code_review"`)
	_, hasReceipt, err := gaterun.ReadReviewCoverage(succDir)
	require.NoError(t, err)
	require.False(t, hasReceipt)
}

func assertAdditionalDeltaPatchesContain(t *testing.T, previewPath, want string) {
	t.Helper()
	raw, err := os.ReadFile(previewPath)
	require.NoError(t, err)
	var doc struct {
		Assignments struct {
			Angles map[string]struct {
				AdditionalDeltaDiffs []struct {
					DeltaDiffPath string `json:"delta_diff_path"`
				} `json:"additional_delta_diffs"`
			} `json:"angles"`
		} `json:"review_assignments"`
	}
	require.NoError(t, json.Unmarshal(raw, &doc))
	require.Len(t, doc.Assignments.Angles, 6)
	for label, item := range doc.Assignments.Angles {
		require.NotEmpty(t, item.AdditionalDeltaDiffs, "angle %s missing additional_delta_diffs", label)
		data, readErr := os.ReadFile(item.AdditionalDeltaDiffs[0].DeltaDiffPath)
		require.NoError(t, readErr)
		require.Contains(t, string(data), want, "angle %s additional delta diff missing %q", label, want)
	}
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
