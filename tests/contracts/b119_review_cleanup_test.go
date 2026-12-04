package contracts

import (
	"database/sql"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/jwwelbor/shark-task-manager/internal/gaterun"
	"github.com/jwwelbor/shark-task-manager/internal/runner"
	"github.com/jwwelbor/shark-task-manager/internal/test/researchrig"
)

func TestB119R08ChildReleaseFailureKeepsRecoverableHandoff(t *testing.T) {
	c := newB119CLI(t, b119RecordingCLI(t), b119StructuredFeatureWorkflow())
	c.success(t, "status", "set", "E01", "active", "--force", "--reason=fixture enabled")
	database, err := sql.Open("sqlite", c.dbPath)
	require.NoError(t, err)
	_, err = database.Exec(`CREATE TRIGGER fail_child_release BEFORE DELETE ON entity_claims
		WHEN OLD.entity_type = 'feature' BEGIN SELECT RAISE(ABORT, 'fixture child release failed'); END`)
	require.NoError(t, err)
	require.NoError(t, database.Close())
	c.recordWorkers(t, b119Result, researchrig.InvalidReport, "0")
	before := c.history(t)

	out, stderr, err := c.command(t, "run", "E01", "--worktree")
	require.NoError(t, err, "%s\n%s", out, stderr)
	var result runner.RunResult
	require.NoError(t, json.Unmarshal(out, &result))
	require.Equal(t, "failed", result.Outcome)
	require.Contains(t, result.Error, "fixture child release failed")
	require.NotNil(t, result.Outstanding)
	require.Equal(t, researchrig.Key, result.Outstanding.EntityKey)
	h := result.Outstanding
	require.Contains(t, stderr, "shark run "+h.EntityKey+" --resume-run="+h.RunID)
	require.Equal(t, c.launchCWD(t), h.CheckoutPath)
	require.FileExists(t, filepath.Join(h.CheckoutPath, c.report))
	runDir, err := gaterun.RunDir(c.dir, h.RunID)
	require.NoError(t, err)
	require.Equal(t, b119Result, readB119Artifact(t, runDir, "result.json"))
	require.Equal(t, before, c.history(t))
}

func TestB119R09RetainsCheckoutUntilBothAcceptedResultsApply(t *testing.T) {
	c := newB119CLI(t, b119RecordingCLI(t), b119StructuredFeatureWorkflow())
	const secondKey = "E01-F02"
	const secondRun = "second-pending-stage"
	secondReport := filepath.Join("docs", "other", "research-report.md")
	c.success(t, "feature", "create", "E01", "Dependent feature", "--status=research", "--file=docs/other/feature.md")
	c.recordWorkers(t, b119Result, researchrig.InvalidReport, "0")
	h := c.failedWorktreeRun(t, researchrig.Key)
	firstHistory, secondHistory := c.history(t), c.historyFor(t, secondKey)

	b119Write(t, c.dir, "apply.json", b119Result)
	b119Write(t, h.path, secondReport, researchrig.InvalidReport)
	session := c.claim(t, secondKey)
	out, stderr, err := c.command(t, "run", secondKey, "--apply-result=apply.json", "--run-id="+secondRun, "--session="+session, "--workdir="+h.path)
	require.Error(t, err, "%s", out)
	require.Contains(t, string(out)+stderr, "cannot advance feature "+secondKey+" from research")
	dir, err := gaterun.RunDir(c.dir, secondRun)
	require.NoError(t, err)
	require.Equal(t, b119Result, readB119Artifact(t, dir, "result.json"))

	b119Write(t, h.path, c.report, researchrig.ValidReport)
	out, stderr, err = c.resume(t, researchrig.Key, h.runID, c.claim(t, researchrig.Key))
	require.NoError(t, err, "%s\n%s", out, stderr)
	requireTransition(t, out, true)
	c.requireFeatureStatus(t, "specification")
	requireB119SingleResearchWrite(t, c.history(t), firstHistory)
	require.Equal(t, secondHistory, c.historyFor(t, secondKey))
	require.FileExists(t, filepath.Join(h.path, secondReport), "the second accepted result still needs its report")

	b119Write(t, h.path, secondReport, researchrig.ValidReport)
	out, stderr, err = c.resume(t, secondKey, secondRun, session)
	require.NoError(t, err, "%s\n%s", out, stderr)
	requireTransition(t, out, true)
	requireB119SingleResearchWrite(t, c.historyFor(t, secondKey), secondHistory)
	require.NoDirExists(t, h.path)
	require.Equal(t, []string{"codex"}, c.launches(t))
}

func requireB119SingleResearchWrite(t *testing.T, got, previous []b119HistoryRow) {
	t.Helper()
	require.Len(t, got, len(previous)+1)
	require.Equal(t, "research", got[0].OldStatus)
	require.Equal(t, "specification", got[0].NewStatus)
	require.Equal(t, previous, got[1:])
}

func TestB119R10CompletedReplayRetriesOutstandingRemoval(t *testing.T) {
	c := newB119CLI(t, b119RecordingCLI(t), b119StructuredFeatureWorkflow())
	c.recordWorkers(t, b119Result, researchrig.InvalidReport, "0")
	h := c.failedWorktreeRun(t, researchrig.Key)
	dir, err := gaterun.RunDir(c.dir, h.runID)
	require.NoError(t, err)
	state, exists, err := gaterun.LoadOperationState(dir)
	require.NoError(t, err)
	require.True(t, exists)
	c.success(t, "status", "set", researchrig.Key, "specification", "--force", "--reason=fixture already applied")
	require.NoError(t, state.MarkTransitionApplied())
	require.NoError(t, state.Save(dir))
	before := c.history(t)

	out, stderr, err := c.resume(t, researchrig.Key, h.runID, c.claim(t, researchrig.Key))
	require.NoError(t, err, "%s\n%s", out, stderr)
	requireTransition(t, out, false)
	require.NoDirExists(t, h.path)
	require.Equal(t, before, c.history(t))
	require.Equal(t, []string{"codex"}, c.launches(t))
}

func TestB119R11CleanupPreservesReplacementAtRemovalBoundary(t *testing.T) {
	config := strings.Replace(b119FeatureWorkflow, "%s", "provider: codex\n", 1)
	c := newB119CLI(t, b119RecordingCLI(t), config)
	c.recordWorkers(t, "RECOMMENDED OUTCOME: pass", researchrig.ValidReport, "0")
	git, err := exec.LookPath("git")
	require.NoError(t, err)
	t.Setenv("B119_REAL_GIT", git)
	require.NoError(t, os.WriteFile(filepath.Join(c.recorder, "git"), []byte(r11Git), 0o700))

	out, stderr, err := c.command(t, "run", researchrig.Key, "--worktree")
	require.NoError(t, err, "%s\n%s", out, stderr)
	c.requireFeatureStatus(t, "specification")
	worker := c.launchCWD(t)
	require.FileExists(t, filepath.Join(c.recorder, "r11-boundary"))
	require.Equal(t, "replacement evidence", readB119Artifact(t, worker, "replacement-marker"))
	require.DirExists(t, worker+"-original")
	require.Contains(t, stderr, "keeping checkout")
}

const r11Git = `#!/bin/sh
set -eu
if [ "${1:-}" = worktree ] && [ -s "$B119_LAUNCH_DIR/cwd" ]; then
    target=$(cat "$B119_LAUNCH_DIR/cwd")
    if { [ "${2:-}" = remove ] && [ "${4:-}" = "$target" ]; } ||
       { [ "${2:-}" = move ] && [ "${3:-}" = "$target" ]; }; then
        if [ ! -e "$B119_LAUNCH_DIR/r11-boundary" ]; then
            : > "$B119_LAUNCH_DIR/r11-boundary"
            "$B119_REAL_GIT" -C "$B119_PARENT" worktree move "$target" "$target-original"
            "$B119_REAL_GIT" -C "$B119_PARENT" worktree add --detach "$target" HEAD
            printf '%s' 'replacement evidence' > "$target/replacement-marker"
        fi
    fi
fi
exec "$B119_REAL_GIT" "$@"
`
