package runner

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"testing"

	"github.com/jwwelbor/shark-task-manager/internal/gatepersist"
	"github.com/stretchr/testify/require"
)

// The operator must see why carry reopened, not a generic missing predecessor,
// and internal evidence errors must not reach the preview.
func TestTC002PreviewKeepsBoundedReopenReason(t *testing.T) {
	seed := &reviewPredecessorSeed{Baseline: "base", PlanDigest: "plan"}
	secret := errors.New("open /private/evidence: denied")
	barrier := func(causes ...error) *activeReviewFindings {
		state := newActiveReviewFindings()
		for _, cause := range causes {
			state.updateUnknownBoundary(activeReviewEvent{unknown: true, unknownCause: cause})
		}
		return state
	}
	cases := []struct {
		name   string
		state  *activeReviewFindings
		reason string
	}{
		{"unscoped finding", barrier(errReviewUnknownScope), "unknown finding scope in review history"},
		{"unverified evidence", barrier(reviewBarrierCause(secret)), "invalid predecessor: review evidence could not be verified"},
		{"first cause stands", barrier(errReviewUnknownScope, reviewBarrierCause(secret), nil), "unknown finding scope in review history"},
		{"baseline", &activeReviewFindings{latest: &reviewPredecessorSeed{Baseline: "other"}}, "predecessor scope differs"},
		{"no predecessor", newActiveReviewFindings(), "validated predecessor unavailable"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			credit := &bugCredit{activeHistoryLoaded: true, activeHistory: tc.state}
			got, err := credit.latestReviewSeed(context.Background(), gatepersist.Request{}, seed.Baseline, seed.PlanDigest)
			require.Nil(t, got)
			require.Equal(t, tc.reason, previewUnavailableReason(err))
		})
	}
}

// A predecessor the capture was not prepared against cannot supply a delta.
func TestTC002PreviewNamesCapturedPredecessorMismatch(t *testing.T) {
	scenario, req := tc001ParentCoverageFixture(t, "pass")
	_, data, err := readBugEvidence(req, "bug_review_scope")
	require.NoError(t, err)
	var scope bugCandidateScope
	require.NoError(t, json.Unmarshal(data, &scope))
	dir := t.TempDir()
	paths, units := filepath.Join(dir, "paths.json"), filepath.Join(dir, "units.json")
	require.NoError(t, os.WriteFile(filepath.Join(scenario.root, "a.go"), []byte("package changed\n"), 0600))
	require.NoError(t, os.WriteFile(paths, []byte(`["a.go"]`), 0600))
	require.NoError(t, os.WriteFile(units, []byte(`{"a":[{"version":2,"path":"a.go","obligation":"file_local","inputs":[],"dynamic_lookup":false}]}`), 0600))
	skill, err := filepath.Abs("../../skills/shark-rider/skills/deep-review")
	require.NoError(t, err)
	t.Setenv("TMPDIR", t.TempDir())
	captured, err := prepareParentReviewCapture(context.Background(), parentCaptureRequest{ProjectRoot: scenario.root, WorkingDir: scenario.root, SkillDir: skill, PathsFile: paths, UnitsFile: units, RunID: "seed-mismatch", EntityKey: "B001", SessionID: "session", Baseline: scope.BaseCommit, PlanDigest: scope.RepairPlanSHA256})
	require.NoError(t, err)
	t.Cleanup(func() {
		_ = exec.Command("git", "-C", scenario.root, "worktree", "remove", "--force", captured.WorkingDir).Run()
	})
	history := newActiveReviewFindings()
	history.latest = &reviewPredecessorSeed{RunID: "other", Baseline: scope.BaseCommit, PlanDigest: scope.RepairPlanSHA256}
	preview, err := previewBugReviewWithCredit(context.Background(), scenario.root, "seed-mismatch", "B001", &bugCredit{activeHistoryLoaded: true, activeHistory: history})
	require.NoError(t, err)
	require.Equal(t, "captured predecessor differs", preview.Units[0].Reason)
}

func TestTC002PreviewNamesMissingSuccessorComparison(t *testing.T) {
	reason := previewUnitReason("a", bugCarriedUnit{}, true, &reviewPredecessorSeed{}, nil, nil, nil, nil, "validated predecessor unavailable")
	require.Equal(t, "successor comparison unavailable", reason)
}
