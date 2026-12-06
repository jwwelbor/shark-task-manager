package contracts

import (
	"database/sql"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	"github.com/jwwelbor/shark-task-manager/internal/integration"
	"github.com/stretchr/testify/require"
)

func TestB100ParkingEpicNextKeepsFirstIntegrationBase(t *testing.T) {
	c := newB119CLIWithStatus(t, b119RecordingCLI(t), b108CascadeWorkflow, "active")
	b119Write(t, c.dir, "shark-data/workflow/epic.yaml", b100ParkingEpicWorkflow)
	c.success(t, "feature", "create", "E01", "Second feature", "--status=active")
	c.success(t, "task", "create", "E01", "F01", "First task")
	c.success(t, "task", "create", "E01", "F02", "Second task")
	c.success(t, "status", "set", "T-E01-F01-001", "development", "--force", "--reason=fixture")
	c.success(t, "status", "set", "T-E01-F02-001", "development", "--force", "--reason=fixture")
	c.success(t, "status", "set", "E01", "on_hold", "--force", "--reason=fixture")
	db, err := sql.Open("sqlite", c.dbPath)
	require.NoError(t, err)
	t.Cleanup(func() { _ = db.Close() })
	out, stderr, err := c.command(t, "next", "E01", "--sequential")
	require.NoError(t, err, "%s %s", out, stderr)
	require.Contains(t, string(out), "E01-F01")
	require.NotContains(t, string(out), "E01-F02")
	runPath := filepath.Join(c.dir, ".shark", "integration", "E01", "run.json")
	initial, err := os.ReadFile(runPath)
	require.NoError(t, err)
	var run integration.IntegrationRun
	require.NoError(t, json.Unmarshal(initial, &run))
	require.NotEmpty(t, run.EpicRunID)
	require.NotEmpty(t, run.BaseCommit)
	_, err = db.Exec("UPDATE features SET status='completed' WHERE key='E01-F01'")
	require.NoError(t, err)
	b119Write(t, c.dir, "capture-fixture.txt", "new head\n")
	commitCC044Files(t, c.dir, "capture-fixture.txt")
	require.NotEqual(t, run.BaseCommit, b108DispatchGit(t, c.dir, "rev-parse", "HEAD"))
	out, stderr, err = c.command(t, "next", "E01", "--sequential")
	require.NoError(t, err, "%s %s", out, stderr)
	require.Contains(t, string(out), "E01-F02")
	require.NotContains(t, string(out), "E01-F01")
	after, err := os.ReadFile(runPath)
	require.NoError(t, err)
	require.Equal(t, initial, after)
}

func TestB100ParkingEpicRunKeepsFirstIntegrationBase(t *testing.T) {
	c := newB119CLIWithStatus(t, b119RecordingCLI(t), b108CascadeWorkflow, "active")
	b119Write(t, c.dir, "shark-data/workflow/epic.yaml", b100ParkingEpicWorkflow)
	c.success(t, "task", "create", "E01", "F01", "First task")
	c.success(t, "status", "set", "T-E01-F01-001", "development", "--force", "--reason=fixture")
	c.success(t, "status", "set", "E01", "on_hold", "--force", "--reason=fixture")
	c.recordWorkers(t, "RECOMMENDED OUTCOME: blocked", "", "0")
	out, stderr, err := c.command(t, "run", "E01")
	require.NoError(t, err, "%s %s", out, stderr)
	require.Len(t, c.launches(t), 1, "%s", out)
	db, err := sql.Open("sqlite", c.dbPath)
	require.NoError(t, err)
	t.Cleanup(func() { _ = db.Close() })
	var taskStatus string
	require.NoError(t, db.QueryRow("SELECT status FROM tasks WHERE key='T-E01-F01-001'").Scan(&taskStatus))
	require.Equal(t, "blocked", taskStatus)
	runPath := filepath.Join(c.dir, ".shark", "integration", "E01", "run.json")
	initial, err := os.ReadFile(runPath)
	require.NoError(t, err)
	var run integration.IntegrationRun
	require.NoError(t, json.Unmarshal(initial, &run))
	require.NotEmpty(t, run.EpicRunID)
	require.NotEmpty(t, run.BaseCommit)
	c.success(t, "feature", "create", "E01", "Second feature", "--status=active")
	c.success(t, "task", "create", "E01", "F02", "Second task")
	c.success(t, "status", "set", "T-E01-F02-001", "development", "--force", "--reason=fixture")
	_, err = db.Exec("UPDATE features SET status='completed' WHERE key='E01-F01'")
	require.NoError(t, err)
	b119Write(t, c.dir, "run-capture-fixture.txt", "new head\n")
	commitCC044Files(t, c.dir, "run-capture-fixture.txt")
	require.NotEqual(t, run.BaseCommit, b108DispatchGit(t, c.dir, "rev-parse", "HEAD"))
	out, stderr, err = c.command(t, "run", "E01")
	require.NoError(t, err, "%s %s", out, stderr)
	require.Len(t, c.launches(t), 2, "%s", out)
	require.NoError(t, db.QueryRow("SELECT status FROM tasks WHERE key='T-E01-F02-001'").Scan(&taskStatus))
	require.Equal(t, "blocked", taskStatus)
	after, err := os.ReadFile(runPath)
	require.NoError(t, err)
	require.Equal(t, initial, after)
}
