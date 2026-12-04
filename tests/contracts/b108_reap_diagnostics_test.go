package contracts

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/jwwelbor/shark-task-manager/internal/gaterun"
	"github.com/jwwelbor/shark-task-manager/internal/test/researchrig"
	"github.com/stretchr/testify/require"
)

func TestB108PostTransitionReapDiagnostics(t *testing.T) {
	binary := b119RecordingCLI(t)
	for _, caller := range []string{"apply", "resume"} {
		t.Run(caller, func(t *testing.T) { verifyB108ReapDiagnostics(t, binary, caller) })
	}
}

func verifyB108ReapDiagnostics(t *testing.T, binary, caller string) {
	t.Helper()
	c := newB119CLI(t, binary, b119StructuredFeatureWorkflow())
	c.recordWorkers(t, b119Result, researchrig.InvalidReport, "0")
	h := c.failedWorktreeRun(t, researchrig.Key)
	b119Write(t, h.path, c.report, researchrig.ValidReport)
	b119Write(t, c.dir, "apply.json", b119Result)
	git, err := exec.LookPath("git")
	require.NoError(t, err)
	t.Setenv("B119_REAL_GIT", git)
	shim := filepath.Join(c.recorder, "git")
	require.NoError(t, os.WriteFile(shim, []byte(b108RejectRemovalGit), 0o700))
	args := []string{"run", researchrig.Key, "--resume-run=" + h.runID}
	if caller == "apply" {
		args = []string{"run", researchrig.Key, "--apply-result=apply.json", "--run-id=" + h.runID}
	}
	argsWithClaim := b108ReapClaimArgs(t, c, args, caller)
	want := "warning: keeping checkout " + h.path + ": git worktree remove: exit status 37: fixture removal refused\n"
	first, stderr, err := c.command(t, argsWithClaim()...)
	require.NoError(t, err, "%s\n%s", first, stderr)
	assertB108ReapResult(t, first, h.runID, true)
	require.Equal(t, 1, strings.Count(stderr, want), "%s", stderr)
	require.DirExists(t, h.path)
	before := c.history(t)

	freezeB108ReapElapsedTime(t, c.dir, h.runID)
	ordinary, stderr, err := c.command(t, argsWithClaim()...)
	require.NoError(t, err, "%s\n%s", ordinary, stderr)
	assertB108ReapResult(t, ordinary, h.runID, false)
	require.Equal(t, 1, strings.Count(stderr, want), "%s", stderr)
	b108CheckRejectingReapSink(t, c, ordinary, argsWithClaim)
	removals := strings.Fields(readB119Artifact(t, c.recorder, "removals"))
	require.Len(t, removals, 3, "each invocation attempted one removal")
	for _, removal := range removals {
		require.Contains(t, removal, ".shark-reap-")
	}

	require.NoError(t, os.Remove(shim))
	assertB108SilentReap(t, c, h, argsWithClaim)
	require.Equal(t, before, c.history(t))
	require.Equal(t, []string{"codex"}, c.launches(t))
}

func b108ReapClaimArgs(t *testing.T, c b119CLI, args []string, caller string) func() []string {
	t.Helper()
	if caller == "apply" {
		// Applying a result leaves the externally acquired claim in place.
		withSession := append(args, "--session="+c.claim(t, researchrig.Key))
		return func() []string { return withSession }
	}
	return func() []string { return append(args, "--session="+c.claim(t, researchrig.Key)) }
}

func freezeB108ReapElapsedTime(t *testing.T, project, runID string) {
	t.Helper()
	dir, err := gaterun.RunDir(project, runID)
	require.NoError(t, err)
	state, exists, err := gaterun.LoadOperationState(dir)
	require.NoError(t, err)
	require.True(t, exists)
	// The status projection uses time.Sub. A sufficiently old fixture start
	// saturates that duration, so the two output bytes can be compared exactly.
	state.StartedAt = time.Date(1600, time.January, 1, 0, 0, 0, 0, time.UTC)
	require.NoError(t, state.Save(dir))
}

func assertB108SilentReap(t *testing.T, c b119CLI, h b119Handoff, argsWithClaim func() []string) {
	t.Helper()
	require.DirExists(t, h.path)
	for _, name := range []string{"removed", "already absent"} {
		out, stderr, err := c.command(t, argsWithClaim()...)
		require.NoError(t, err, "%s: %s\n%s", name, out, stderr)
		assertB108ReapResult(t, out, h.runID, false)
		require.NotContains(t, stderr, "warning:", "%s", stderr)
		require.NoDirExists(t, h.path)
	}
}

func b108CheckRejectingReapSink(t *testing.T, c b119CLI, ordinary []byte, argsWithClaim func() []string) {
	t.Helper()
	out := b108CommandWithRejectingStderr(t, c, argsWithClaim()...)
	require.Equal(t, string(ordinary), string(out), "stderr rejection must leave the replay JSON byte-identical")
}

func b108CommandWithRejectingStderr(t *testing.T, c b119CLI, cliArgs ...string) []byte {
	t.Helper()
	broken, err := os.OpenFile(os.DevNull, os.O_RDONLY, 0)
	require.NoError(t, err)
	defer broken.Close()
	_, err = broken.Write([]byte("verify sink rejection"))
	require.Error(t, err)
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	args := append([]string{"--db", c.dbPath, "--json"}, cliArgs...)
	cmd := exec.CommandContext(ctx, c.binary, args...)
	cmd.Dir, cmd.Stderr = c.dir, broken
	out, err := cmd.Output()
	require.NoError(t, ctx.Err())
	require.NoError(t, err, "%s", out)
	return out
}

func assertB108ReapResult(t *testing.T, stdout []byte, runID string, wantTransition bool) {
	t.Helper()
	var result struct {
		RunID        string `json:"run_id"`
		EntityKey    string `json:"entity_key"`
		ToStatus     string `json:"to_status"`
		Transitioned bool   `json:"transitioned"`
	}
	decoder := json.NewDecoder(bytes.NewReader(stdout))
	require.NoError(t, decoder.Decode(&result), "%s", stdout)
	require.ErrorIs(t, decoder.Decode(new(struct{})), io.EOF)
	require.Equal(t, runID, result.RunID)
	require.Equal(t, researchrig.Key, result.EntityKey)
	require.Equal(t, "specification", result.ToStatus)
	require.Equal(t, wantTransition, result.Transitioned)
}
