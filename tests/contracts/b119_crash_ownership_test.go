package contracts

import (
	"bytes"
	"context"
	"database/sql"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/jwwelbor/shark-task-manager/internal/checkout"
	"github.com/jwwelbor/shark-task-manager/internal/gaterun"
	"github.com/jwwelbor/shark-task-manager/internal/test/researchrig"
)

func TestB119CrashAfterAcceptanceKeepsReapOwnership(t *testing.T) {
	c := newB119CLI(t, b119RecordingCLI(t), b119StructuredFeatureWorkflow())
	c.recordWorkers(t, b119Result, researchrig.ValidReport, "0")
	before := c.history(t)
	dir := c.crashAfterAcceptance(t)
	runID := filepath.Base(dir)
	path := c.launchCWD(t)
	session := c.dispatchedSession(t)
	c.requireFeatureStatus(t, "research")
	require.Equal(t, before, c.history(t))
	require.Equal(t, b119Result, readB119Artifact(t, dir, "result.json"))
	require.NoFileExists(t, filepath.Join(dir, "created-checkout.json"), "foreground teardown never ran")
	require.FileExists(t, filepath.Join(path, c.report))

	// The existing recovery contract requires clearing the stale per-run lock
	// and claim after confirming that the original process exited.
	require.NoError(t, os.Remove(filepath.Join(dir, ".run.lock")))
	c.success(t, "release", researchrig.Key, "--session="+session)
	out, stderr, err := c.resume(t, researchrig.Key, runID, c.claim(t, researchrig.Key))
	require.NoError(t, err, "%s\n%s", out, stderr)
	requireTransition(t, out, true)
	requireB119SingleResearchWrite(t, c.history(t), before)
	require.NoDirExists(t, path, "resuming after a crash must reap the original checkout")
	require.Equal(t, []string{"codex"}, c.launches(t))
}

func (c b119CLI) crashAfterAcceptance(t *testing.T) string {
	t.Helper()
	wrapB119Worker(t, c.recorder)
	// The readiness and durable-result barriers are sequential (10s + 15s),
	// so leave setup and process teardown budget outside those phase limits.
	ctx, cancel := context.WithTimeout(context.Background(), 45*time.Second)
	defer cancel()
	var events bytes.Buffer
	cmd := exec.CommandContext(ctx, c.binary, "--db", c.dbPath, "--json", "run", researchrig.Key, "--worktree")
	cmd.Dir, cmd.Stdout, cmd.Stderr = c.dir, &events, &events
	require.NoError(t, cmd.Start())
	defer func() {
		_ = os.WriteFile(filepath.Join(c.recorder, "return-result"), nil, 0o600)
		_ = cmd.Process.Kill()
		_ = cmd.Wait()
	}()
	require.Eventually(t, func() bool {
		_, err := os.Stat(filepath.Join(c.recorder, "worker-ready"))
		return err == nil
	}, 10*time.Second, 5*time.Millisecond)
	release := holdB119StoreWrites(t, ctx, c.dbPath)
	defer release()
	b119Write(t, c.recorder, "return-result", "yes")
	var resultFiles []string
	require.Eventually(t, func() bool {
		resultFiles, _ = filepath.Glob(filepath.Join(c.dir, ".shark", "runs", "*-E01-F01-g1", "result.json"))
		return len(resultFiles) == 1
	}, 15*time.Second, 10*time.Millisecond)
	require.NoError(t, cmd.Process.Kill())
	require.Error(t, cmd.Wait())
	dir := filepath.Dir(resultFiles[0])
	identity, found, err := gaterun.ReadIdentity(dir)
	require.NoError(t, err)
	require.True(t, found)
	binding, err := checkout.Decode(identity.EvidenceRoot)
	require.NoError(t, err)
	require.NotNil(t, binding)
	require.Equal(t, c.launchCWD(t), binding.Root)
	return dir
}

func wrapB119Worker(t *testing.T, recorder string) {
	t.Helper()
	path := filepath.Join(recorder, "codex")
	script, err := os.ReadFile(path)
	require.NoError(t, err)
	const exitLine = `exit "$B119_WORKER_EXIT"`
	require.Contains(t, string(script), exitLine)
	const hold = `: > "$B119_LAUNCH_DIR/worker-ready"
while [ ! -f "$B119_LAUNCH_DIR/return-result" ]; do sleep 0.01; done
` + exitLine
	require.NoError(t, os.WriteFile(path, []byte(strings.Replace(string(script), exitLine, hold, 1)), 0o700))
}

func holdB119StoreWrites(t *testing.T, ctx context.Context, path string) func() {
	t.Helper()
	db, err := sql.Open("sqlite", path)
	require.NoError(t, err)
	t.Cleanup(func() { _ = db.Close() })
	conn, err := db.Conn(ctx)
	require.NoError(t, err)
	_, err = conn.ExecContext(ctx, "BEGIN IMMEDIATE")
	require.NoError(t, err)
	return func() {
		_, err := conn.ExecContext(ctx, "ROLLBACK")
		require.NoError(t, err)
		require.NoError(t, conn.Close())
	}
}
