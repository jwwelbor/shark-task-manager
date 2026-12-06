package contracts

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/jwwelbor/shark-task-manager/internal/gatepersist"
	"github.com/jwwelbor/shark-task-manager/internal/models"
	"github.com/stretchr/testify/require"
)

type failAfterRealTransition struct {
	delegate gatepersist.Transitioner
	fail     bool
}

func initCC044Baseline(t *testing.T, project string) string {
	t.Helper()
	git := func(args ...string) string {
		t.Helper()
		cmd := exec.Command("git", append([]string{"-C", project, "-c", "commit.gpgsign=false", "-c", "core.hooksPath=/dev/null"}, args...)...)
		out, err := cmd.CombinedOutput()
		require.NoError(t, err, string(out))
		return strings.TrimSpace(string(out))
	}
	git("init", "-b", "main")
	git("config", "user.name", "Test")
	git("config", "user.email", "test@example.invalid")
	return commitFileCheckFixture(t, project, git)
}

func commitCC044Files(t *testing.T, project string, paths ...string) {
	t.Helper()
	for _, args := range [][]string{append([]string{"add", "--"}, paths...), {"-c", "commit.gpgsign=false", "-c", "core.hooksPath=/dev/null", "commit", "-m", "record project plan"}} {
		cmd := exec.Command("git", append([]string{"-C", project}, args...)...)
		out, err := cmd.CombinedOutput()
		require.NoError(t, err, string(out))
	}
}

func TestFeatureReworkPreservesExistingReasonPolicy(t *testing.T) {
	root, err := filepath.Abs(filepath.Join("..", ".."))
	require.NoError(t, err)
	binary := filepath.Join(t.TempDir(), "shark")
	build := exec.Command("go", "build", "-buildvcs=false", "-o", binary, "./cmd/shark")
	build.Dir = root
	out, err := build.CombinedOutput()
	require.NoError(t, err, string(out))
	project := t.TempDir()
	dbPath := filepath.Join(project, "fixture.db")
	shark := func(args ...string) {
		t.Helper()
		cmd := exec.Command(binary, append(args, "--db", dbPath, "--json")...)
		cmd.Dir = project
		data, e := cmd.CombinedOutput()
		require.NoError(t, e, string(data))
	}
	shark("admin", "init", "--non-interactive")
	shark("epic", "create", "Review regression")
	shark("feature", "create", "E01", "Planning regression")
	shark("status", "set", "E01-F01", "test_planning", "--force", "--reason", "fixture setup")
	shark("status", "set", "E01-F01", "specification")
	shark("status", "set", "E01-F01", "research")
}

// TestBugSuccessRoutesRequireAdmission exercises both public status commands;
// explicit force is used only to position each disposable fixture.
func TestBugSuccessRoutesRequireAdmission(t *testing.T) {
	root, err := filepath.Abs(filepath.Join("..", ".."))
	require.NoError(t, err)
	binary := filepath.Join(t.TempDir(), "shark")
	build := exec.Command("go", "build", "-buildvcs=false", "-o", binary, "./cmd/shark")
	build.Dir = root
	out, err := build.CombinedOutput()
	require.NoError(t, err, string(out))
	project := t.TempDir()
	dbPath := filepath.Join(project, "fixture.db")
	run := func(args ...string) ([]byte, error) {
		t.Helper()
		cmd := exec.Command(binary, append(args, "--db", dbPath, "--json")...)
		cmd.Dir = project
		return cmd.CombinedOutput()
	}
	for _, args := range [][]string{{"admin", "init", "--non-interactive"}, {"bug", "create", "Gate bypass fixture"}} {
		out, err = run(args...)
		require.NoError(t, err, string(out))
	}
	for _, route := range [][2]string{{"repair_plan", "plan_review"}, {"plan_review", "development"}, {"development", "code_review"}, {"code_review", "qa"}, {"qa", "completed"}} {
		t.Run(route[0], func(t *testing.T) {
			for _, advance := range [][]string{{"status", "set", "B001", route[1]}, {"status", "advance", "B001"}} {
				out, err = run("status", "set", "B001", route[0], "--force", "--reason", "fixture setup")
				require.NoError(t, err, string(out))
				beforeHistory, historyErr := run("history", "B001")
				require.NoError(t, historyErr, string(beforeHistory))
				out, err = run(advance...)
				require.Error(t, err, string(out))
				require.Contains(t, string(out), "validated gate result is required")
				status, statusErr := run("get", "B001")
				require.NoError(t, statusErr, string(status))
				var current struct {
					Status string `json:"status"`
				}
				require.NoError(t, json.Unmarshal(status, &current))
				require.Equal(t, route[0], current.Status)
				afterHistory, historyErr := run("history", "B001")
				require.NoError(t, historyErr, string(afterHistory))
				require.JSONEq(t, string(beforeHistory), string(afterHistory))
			}
		})
	}
	for _, route := range [][2]string{{"plan_review", "repair_plan"}, {"qa", "blocked"}} {
		out, err = run("status", "set", "B001", route[0], "--force", "--reason", "fixture setup")
		require.NoError(t, err, string(out))
		out, err = run("status", "set", "B001", route[1])
		require.NoError(t, err, string(out))
	}
}

func TestBugTriageCannotBypassConfiguredSuccessGate(t *testing.T) {
	run, workflowPath := setupConfiguredBugTriageFixture(t)
	assertTriageBlockedByPlanReview(t, run)
	configureBugTriagePassRoute(t, workflowPath)
	assertTriageAdvancesAfterConfiguredPass(t, run)
}

func (f *failAfterRealTransition) Transition(ctx context.Context, typ models.EntityType, key, target, reason, agent string, guard gatepersist.TransitionGuard) (string, bool, error) {
	from, changed, err := f.delegate.Transition(ctx, typ, key, target, reason, agent, guard)
	if err == nil && changed && f.fail {
		f.fail = false
		return "", false, errors.New("simulated crash after transition")
	}
	return from, changed, err
}

// TestBugReviewGateProductionPath uses the real CLI, SQLite database, claim,
// bundled workflow, report writer, and persisted bug history. The review
// artifacts are deliberately synthetic and do not constitute a real review.
func TestBugReviewGateProductionPath(t *testing.T) {
	root, err := filepath.Abs(filepath.Join("..", ".."))
	require.NoError(t, err)
	scripts := filepath.Join(root, "skills", "shark-rider", "skills", "deep-review", "scripts")
	binary := filepath.Join(t.TempDir(), "shark")
	build := exec.Command("go", "build", "-buildvcs=false", "-o", binary, "./cmd/shark")
	build.Dir = root
	out, err := build.CombinedOutput()
	require.NoError(t, err, string(out))
	for _, useWorktree := range []bool{false, true} {
		t.Run(fmt.Sprintf("worktree-%t", useWorktree), func(t *testing.T) {
			runBugReviewGateCase(t, root, scripts, binary, useWorktree)
		})
	}
}

// TestBugAdmissionReplayBindsActualHistory reproduces the competing-run
// interleaving using real SQLite notes, claims, status and entity history.
func TestBugAdmissionReplayBindsActualHistory(t *testing.T) {
	fixture := prepareBugAdmissionReplayFixture(t)
	assertCompetingReplayDoesNotBorrowApproval(t, fixture)
	assertAppliedReplaySurvivesArtifactRemoval(t, fixture)
	assertUninitializedReplayRecovers(t, fixture)
}

func TestBugPlanApprovalRespectsConfiguredSuccessOutcome(t *testing.T) {
	fixture := prepareBugPlanApprovalFixture(t)
	assertConfiguredPlanReviewRoute(t, fixture)
	attachPlanApprovalEvidence(t, fixture)
	assertApprovedPlanDrivesDownstreamDevelopment(t, fixture)
}
