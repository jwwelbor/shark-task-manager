package runner

import (
	"context"
	"crypto/sha256"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"testing"

	"github.com/jwwelbor/shark-task-manager/internal/gatepersist"
	"github.com/jwwelbor/shark-task-manager/internal/gateresult"
	"github.com/jwwelbor/shark-task-manager/internal/gaterun"
	"github.com/jwwelbor/shark-task-manager/internal/models"
	"github.com/stretchr/testify/require"
)

func TestBugEvidenceRootBindsWorkerAndRecoversFromIdentity(t *testing.T) {
	ctx := context.Background()
	parent := t.TempDir()
	git := func(dir string, args ...string) {
		t.Helper()
		cmd := exec.Command("git", append([]string{"-c", "commit.gpgsign=false", "-c", "core.hooksPath=/dev/null", "-C", dir}, args...)...)
		out, err := cmd.CombinedOutput()
		require.NoError(t, err, string(out))
	}
	git(parent, "init", "-b", "main")
	git(parent, "config", "user.name", "Test")
	git(parent, "config", "user.email", "test@example.invalid")
	require.NoError(t, os.WriteFile(filepath.Join(parent, "file"), []byte("base"), 0600))
	git(parent, "add", "file")
	git(parent, "commit", "-m", "base")
	worker := filepath.Join(t.TempDir(), "worker")
	git(parent, "worktree", "add", "--detach", worker, "HEAD")
	runDir, err := gaterun.RunDir(parent, "root-test")
	require.NoError(t, err)
	req := GateIngestRequest{ProjectRoot: parent, WorkingDir: worker, RunID: "root-test", EntityKey: "B001", EntityType: models.EntityTypeBug, SourceStatus: "plan_review", Gate: "plan_review", EnvelopeBytes: []byte(`{"kind":"final"}`)}
	checkFailedReviewRoot(t, ctx, req, parent, worker, runDir)
	bound, err := gateEvidenceRoot(ctx, req, runDir, gateresult.RoleSuccess)
	require.NoError(t, err)
	require.Equal(t, worker, bound)
	checkSelectedEvidenceRead(t, parent, worker, runDir)
	digest, err := gaterun.ComputeOperationDigest(req.EntityKey, string(req.EntityType), req.SourceStatus, req.Gate, req.EnvelopeBytes)
	require.NoError(t, err)
	identity := gaterun.RunIdentity{RunID: "root-test", EntityKey: "B001", EntityType: "bug", SourceStatus: "plan_review", Gate: "plan_review", OperationDigest: digest, EvidenceRoot: bound}
	_, err = gaterun.CreateIdentity(runDir, identity)
	require.NoError(t, err)
	req.WorkingDir = ""
	replayed, err := gateEvidenceRoot(ctx, req, runDir, gateresult.RoleSuccess)
	require.NoError(t, err)
	require.Equal(t, bound, replayed)
	changed := req
	changed.EnvelopeBytes = []byte(`{"kind":"final","changed":true}`)
	_, err = gateEvidenceRoot(ctx, changed, runDir, gateresult.RoleSuccess)
	require.ErrorContains(t, err, "operation_digest mismatch")
	foreign := t.TempDir()
	git(foreign, "init", "-b", "main")
	require.ErrorContains(t, ValidateBugWorkingDir(ctx, parent, foreign), "cannot be bound")
	req.WorkingDir = foreign
	_, err = gateEvidenceRoot(ctx, req, runDir, gateresult.RoleSuccess)
	require.Error(t, err)
	// Identity lookup for an applied transition does not require the old
	// worktree to remain present; pending admission separately rechecks it.
	require.NoError(t, os.Rename(worker, worker+"-missing"))
	req.WorkingDir = ""
	replayed, err = gateEvidenceRoot(ctx, req, runDir, gateresult.RoleSuccess)
	require.NoError(t, err)
	require.Equal(t, bound, replayed)
}

func checkFailedReviewRoot(t *testing.T, ctx context.Context, req GateIngestRequest, parent, worker, runDir string) {
	t.Helper()
	failure := req
	failure.SourceStatus, failure.Gate = "code_review", "code_review"
	failRoot, err := gateEvidenceRoot(ctx, failure, runDir, gateresult.RoleRouteRework)
	require.NoError(t, err)
	require.Equal(t, worker, failRoot, "failed review must read the parent-selected worktree")
	failureDir, err := gaterun.RunDir(parent, "failed-root-test")
	require.NoError(t, err)
	failure.RunID = "failed-root-test"
	failureDigest, err := gaterun.ComputeOperationDigest(failure.EntityKey, string(failure.EntityType), failure.SourceStatus, failure.Gate, failure.EnvelopeBytes)
	require.NoError(t, err)
	_, err = gaterun.CreateIdentity(failureDir, gaterun.RunIdentity{RunID: failure.RunID, EntityKey: failure.EntityKey, EntityType: "bug", SourceStatus: failure.SourceStatus, Gate: failure.Gate, OperationDigest: failureDigest, EvidenceRoot: failRoot})
	require.NoError(t, err)
	failure.WorkingDir = ""
	replayedFailure, err := gateEvidenceRoot(ctx, failure, failureDir, gateresult.RoleRouteRework)
	require.NoError(t, err)
	require.Equal(t, worker, replayedFailure)
	changedFailure := failure
	changedFailure.EnvelopeBytes = []byte(`{"kind":"final","changed":true}`)
	_, err = gateEvidenceRoot(ctx, changedFailure, failureDir, gateresult.RoleRouteRework)
	require.ErrorContains(t, err, "operation_digest mismatch")
	changedFailure = failure
	changedFailure.WorkingDir = parent
	_, err = gateEvidenceRoot(ctx, changedFailure, failureDir, gateresult.RoleRouteRework)
	require.ErrorContains(t, err, "conflicts with run identity")
}

func checkSelectedEvidenceRead(t *testing.T, parent, worker, runDir string) {
	t.Helper()
	require.NoError(t, ValidateBugWorkingDir(context.Background(), parent, parent))
	require.NoError(t, ValidateBugWorkingDir(context.Background(), parent, worker))
	subdir := filepath.Join(worker, "nested")
	require.NoError(t, os.Mkdir(subdir, 0700))
	require.ErrorContains(t, ValidateBugWorkingDir(context.Background(), parent, subdir), "corresponding Shark project root")
	parentPlan, workerPlan := []byte("parent plan"), []byte("worker plan")
	require.NoError(t, os.WriteFile(filepath.Join(parent, "plan.md"), parentPlan, 0600))
	require.NoError(t, os.WriteFile(filepath.Join(worker, "plan.md"), workerPlan, 0600))
	for _, expected := range [][]byte{parentPlan, workerPlan} {
		sum := sha256.Sum256(expected)
		request := gatepersist.Request{RunDir: runDir, EvidenceRoot: worker, EnvelopeJSON: []byte(fmt.Sprintf(`{"kind":"final","recommended_outcome":"pass","evidence":[{"kind":"bug_repair_plan","pointer":"plan.md","summary":"sha256:%x"}]}`, sum))}
		_, data, err := readBugEvidence(request, "bug_repair_plan")
		require.NoError(t, err)
		require.Equal(t, expected, data)
	}
}
