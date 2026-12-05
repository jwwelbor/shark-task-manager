package contracts

import (
	"context"
	"database/sql"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	"github.com/jwwelbor/shark-task-manager/internal/integration"
	"github.com/stretchr/testify/require"
)

func TestB100AutomaticFeatureCompletionRecordsIntegration(t *testing.T) {
	c := newB119CLIWithStatus(t, b119RecordingCLI(t), b108CascadeWorkflow, "active")
	b119Write(t, c.dir, "shark-data/workflow/epic.yaml", b108CascadeWorkflow)
	c.success(t, "task", "create", "E01", "F01", "Finished task")
	c.success(t, "status", "set", "E01", "active", "--force", "--reason=fixture")
	db, err := sql.Open("sqlite", c.dbPath)
	require.NoError(t, err)
	t.Cleanup(func() { _ = db.Close() })
	_, err = db.Exec("UPDATE tasks SET status='completed' WHERE key='T-E01-F01-001'")
	require.NoError(t, err)
	t.Chdir(c.dir)
	run, err := integration.CaptureBase(context.Background(), "E01")
	require.NoError(t, err)
	out, stderr, err := c.command(t, "next", "E01-F01")
	require.NoError(t, err, "%s %s", out, stderr)
	var featureStatus, epicStatus string
	require.NoError(t, db.QueryRow("SELECT status FROM features WHERE key='E01-F01'").Scan(&featureStatus))
	require.NoError(t, db.QueryRow("SELECT status FROM epics WHERE key='E01'").Scan(&epicStatus))
	require.Equal(t, "completed", featureStatus)
	require.Equal(t, "completed", epicStatus)
	b100AssertIntegrationFold(t, c, run)
	out, stderr, err = c.command(t, "next", "E01-F01")
	require.NoError(t, err, "%s %s", out, stderr)
	b100AssertIntegrationFold(t, c, run)
}

func b100AssertIntegrationFold(t *testing.T, c b119CLI, run *integration.IntegrationRun) {
	t.Helper()
	dir := filepath.Join(c.dir, ".shark", "runs", run.EpicRunID, "integration-events")
	entries, err := os.ReadDir(dir)
	require.NoError(t, err)
	require.Len(t, entries, 1)
	bytes, err := os.ReadFile(filepath.Join(dir, entries[0].Name()))
	require.NoError(t, err)
	var event integration.IntegrationEvent
	require.NoError(t, json.Unmarshal(bytes, &event))
	require.Equal(t, run.EpicRunID, event.EpicRunID)
	require.Equal(t, "E01-F01", event.FeatureKey)
	require.Equal(t, run.BaseCommit, event.FeatureCommit)
	candidateBytes, err := os.ReadFile(filepath.Join(c.dir, ".shark", "runs", run.EpicRunID, "integration-candidate.json"))
	require.NoError(t, err)
	var candidate integration.IntegrationCandidate
	require.NoError(t, json.Unmarshal(candidateBytes, &candidate))
	require.Equal(t, run.EpicRunID, candidate.EpicRunID)
	require.Equal(t, run.BaseCommit, candidate.BaseCommit)
	require.Equal(t, event.FeatureCommit, candidate.HeadCommit)
	require.Equal(t, []string{event.EventID}, candidate.EventIDs)
}

func TestB100AutomaticFeatureAggregateFailureDoesNotPublish(t *testing.T) {
	c := newB119CLIWithStatus(t, b119RecordingCLI(t), b108CascadeWorkflow, "active")
	b119Write(t, c.dir, "shark-data/workflow/epic.yaml", b108CascadeWorkflow)
	c.success(t, "task", "create", "E01", "F01", "Finished task")
	c.success(t, "status", "set", "E01", "active", "--force", "--reason=fixture")
	db, err := sql.Open("sqlite", c.dbPath)
	require.NoError(t, err)
	t.Cleanup(func() { _ = db.Close() })
	_, err = db.Exec("UPDATE tasks SET status='completed' WHERE key='T-E01-F01-001'")
	require.NoError(t, err)
	_, err = db.Exec(`CREATE TRIGGER b100_fail_epic BEFORE UPDATE OF status ON epics BEGIN SELECT RAISE(ABORT, 'injected aggregate failure'); END`)
	require.NoError(t, err)
	before := c.historyFor(t, "E01-F01")
	var ledgerBefore int
	require.NoError(t, db.QueryRow("SELECT COUNT(*) FROM advance_guard_consumptions").Scan(&ledgerBefore))
	t.Chdir(c.dir)
	run, err := integration.CaptureBase(context.Background(), "E01")
	require.NoError(t, err)
	out, stderr, err := c.command(t, "next", "E01-F01")
	require.Error(t, err, "%s %s", out, stderr)
	require.Contains(t, string(out)+stderr, "injected aggregate failure")
	require.Equal(t, before, c.historyFor(t, "E01-F01"))
	var featureStatus, epicStatus string
	require.NoError(t, db.QueryRow("SELECT status FROM features WHERE key='E01-F01'").Scan(&featureStatus))
	require.NoError(t, db.QueryRow("SELECT status FROM epics WHERE key='E01'").Scan(&epicStatus))
	require.Equal(t, "active", featureStatus)
	require.Equal(t, "active", epicStatus)
	var ledgerAfter int
	require.NoError(t, db.QueryRow("SELECT COUNT(*) FROM advance_guard_consumptions").Scan(&ledgerAfter))
	require.Equal(t, ledgerBefore, ledgerAfter)
	_, err = os.Stat(filepath.Join(c.dir, ".shark", "runs", run.EpicRunID, "integration-events"))
	require.ErrorIs(t, err, os.ErrNotExist)
	_, err = os.Stat(filepath.Join(c.dir, ".shark", "runs", run.EpicRunID, "integration-candidate.json"))
	require.ErrorIs(t, err, os.ErrNotExist)
}

func TestB100RunnerFeatureCompletionRecordsIntegration(t *testing.T) {
	c := newB119CLIWithStatus(t, b119RecordingCLI(t), b108CascadeWorkflow, "active")
	b119Write(t, c.dir, "shark-data/workflow/epic.yaml", b108CascadeWorkflow)
	c.success(t, "task", "create", "E01", "F01", "Finished task")
	c.success(t, "status", "set", "E01", "active", "--force", "--reason=fixture")
	db, err := sql.Open("sqlite", c.dbPath)
	require.NoError(t, err)
	t.Cleanup(func() { _ = db.Close() })
	_, err = db.Exec("UPDATE tasks SET status='completed' WHERE key='T-E01-F01-001'")
	require.NoError(t, err)
	t.Chdir(c.dir)
	run, err := integration.CaptureBase(context.Background(), "E01")
	require.NoError(t, err)
	out, stderr, err := c.command(t, "run", "E01-F01")
	require.NoError(t, err, "%s %s", out, stderr)
	var featureStatus, epicStatus string
	require.NoError(t, db.QueryRow("SELECT status FROM features WHERE key='E01-F01'").Scan(&featureStatus))
	require.NoError(t, db.QueryRow("SELECT status FROM epics WHERE key='E01'").Scan(&epicStatus))
	require.Equal(t, "completed", featureStatus)
	require.Equal(t, "completed", epicStatus)
	b100AssertIntegrationFold(t, c, run)
	out, stderr, err = c.command(t, "run", "E01-F01")
	require.NoError(t, err, "%s %s", out, stderr)
	b100AssertIntegrationFold(t, c, run)
}

func TestB100RunnerFeatureAggregateFailureDoesNotPublish(t *testing.T) {
	c := newB119CLIWithStatus(t, b119RecordingCLI(t), b108CascadeWorkflow, "active")
	b119Write(t, c.dir, "shark-data/workflow/epic.yaml", b108CascadeWorkflow)
	c.success(t, "task", "create", "E01", "F01", "Finished task")
	c.success(t, "status", "set", "E01", "active", "--force", "--reason=fixture")
	db, err := sql.Open("sqlite", c.dbPath)
	require.NoError(t, err)
	t.Cleanup(func() { _ = db.Close() })
	_, err = db.Exec("UPDATE tasks SET status='completed' WHERE key='T-E01-F01-001'")
	require.NoError(t, err)
	_, err = db.Exec(`CREATE TRIGGER b100_fail_epic BEFORE UPDATE OF status ON epics BEGIN SELECT RAISE(ABORT, 'injected aggregate failure'); END`)
	require.NoError(t, err)
	before := c.historyFor(t, "E01-F01")
	var ledgerBefore int
	require.NoError(t, db.QueryRow("SELECT COUNT(*) FROM advance_guard_consumptions").Scan(&ledgerBefore))
	t.Chdir(c.dir)
	run, err := integration.CaptureBase(context.Background(), "E01")
	require.NoError(t, err)
	out, stderr, err := c.command(t, "run", "E01-F01")
	require.NoError(t, err, "%s %s", out, stderr)
	var runResult struct {
		Outcome         string `json:"outcome"`
		Error           string `json:"error"`
		StagesCompleted int    `json:"stages_completed"`
	}
	require.NoError(t, json.Unmarshal(out, &runResult))
	require.Equal(t, "failed", runResult.Outcome)
	require.Contains(t, runResult.Error, "injected aggregate failure")
	require.Zero(t, runResult.StagesCompleted)
	require.Equal(t, before, c.historyFor(t, "E01-F01"))
	var featureStatus, epicStatus string
	require.NoError(t, db.QueryRow("SELECT status FROM features WHERE key='E01-F01'").Scan(&featureStatus))
	require.NoError(t, db.QueryRow("SELECT status FROM epics WHERE key='E01'").Scan(&epicStatus))
	require.Equal(t, "active", featureStatus)
	require.Equal(t, "active", epicStatus)
	var ledgerAfter int
	require.NoError(t, db.QueryRow("SELECT COUNT(*) FROM advance_guard_consumptions").Scan(&ledgerAfter))
	require.Equal(t, ledgerBefore, ledgerAfter)
	_, err = os.Stat(filepath.Join(c.dir, ".shark", "runs", run.EpicRunID, "integration-events"))
	require.ErrorIs(t, err, os.ErrNotExist)
	_, err = os.Stat(filepath.Join(c.dir, ".shark", "runs", run.EpicRunID, "integration-candidate.json"))
	require.ErrorIs(t, err, os.ErrNotExist)
}
