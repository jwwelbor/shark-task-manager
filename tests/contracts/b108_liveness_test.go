package contracts

import (
	"database/sql"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestB108TC016bControllerErrorLeavesOneUnknownLivenessEnd(t *testing.T) {
	c := newB119CLIWithStatus(t, b119RecordingCLI(t), b108CascadeWorkflow, "active")
	b108ConfigureNativeTask(t, c)
	database, err := sql.Open("sqlite", c.dbPath)
	require.NoError(t, err)
	registerB108SQLClose(t, database.Close, t.Errorf)
	// Preflight sees the real task. The claim removes its original key so
	// the production controller fails its initial status read, before Observe.
	_, err = database.Exec(`CREATE TABLE b108_claim_at_entry (session_id TEXT NOT NULL);
		CREATE TRIGGER b108_task_hidden_after_claim AFTER INSERT ON entity_claims
		WHEN NEW.entity_type = 'task'
		BEGIN
			INSERT INTO b108_claim_at_entry VALUES (NEW.session_id);
			UPDATE tasks SET key = 'T-E01-F01-099' WHERE key = 'T-E01-F01-001';
		END`)
	require.NoError(t, err)
	b108RecordNativeWorker(t, c, b108FailedDispatch)

	out, stderr, err := c.command(t, "run", b108TaskKey)
	require.Error(t, err)
	require.Contains(t, string(out)+stderr, "failed to get status for "+b108TaskKey)
	require.Empty(t, c.launches(t))
	assertB108UnknownLivenessEnd(t, c.dir, b108TaskKey, string(out), stderr)
	assertB108TC016bClaimReleased(t, c)
}

func assertB108TC016bClaimReleased(t *testing.T, c b119CLI) {
	t.Helper()
	db, err := sql.Open("sqlite", c.dbPath)
	require.NoError(t, err)
	registerB108SQLClose(t, db.Close, t.Errorf)
	var session string
	require.NoError(t, db.QueryRow("SELECT session_id FROM b108_claim_at_entry").Scan(&session))
	require.NotEmpty(t, session)
	var active int
	require.NoError(t, db.QueryRow("SELECT count(*) FROM entity_claims WHERE session_id = ?", session).Scan(&active))
	require.Zero(t, active, "controller failure must release the invocation's acquired claim")
}

func registerB108SQLClose(t *testing.T, closeDB func() error, report func(string, ...any)) {
	t.Helper()
	t.Cleanup(func() {
		reportB108SQLClose(closeDB, report)
	})
}

func reportB108SQLClose(closeDB func() error, report func(string, ...any)) {
	if err := closeDB(); err != nil {
		report("close liveness contract database: %v", err)
	}
}

func TestB108TC016bReportsDatabaseCloseError(t *testing.T) {
	want := "close refused"
	var reported string
	reportB108SQLClose(func() error { return errors.New(want) }, func(format string, args ...any) {
		reported = fmt.Sprintf(format, args...)
	})
	require.Equal(t, "close liveness contract database: close refused", reported)
}

func TestB108TC016bRegistersDatabaseCleanupBeforeSetupFailure(t *testing.T) {
	closed := false
	t.Cleanup(func() { require.True(t, closed, "database cleanup must run after failed setup") })
	database, err := sql.Open("sqlite", filepath.Join(t.TempDir(), "setup-failure.db"))
	require.NoError(t, err)
	registerB108SQLClose(t, func() error {
		closed = true
		return database.Close()
	}, t.Errorf)
	_, err = database.Exec("CREATE TABLE")
	require.Error(t, err)
}

func TestB108TC025RecorderStartsBeforeAnEarlyPreflightError(t *testing.T) {
	c := newB119CLIWithStatus(t, b119RecordingCLI(t), b108CascadeWorkflow, "active")
	b108ConfigureNativeTask(t, c)
	const missing = "T-E01-F01-999"
	out, stderr, err := c.command(t, "run", missing)
	require.Error(t, err)
	require.Contains(t, string(out)+stderr, "preflight cascade Question block")
	require.Contains(t, stderr, "run.log: ", "the actual recorder Start must announce its log before preflight returns")
	assertB108UnknownLivenessEnd(t, c.dir, missing, string(out), stderr)
}

func assertB108UnknownLivenessEnd(t *testing.T, root, key, stdout, stderr string) {
	t.Helper()
	start := b108FindEvent(t, stderr, "run.start", key)
	end := b108FindEvent(t, stderr, "run.end", key)
	runID, ok := start["run_id"].(string)
	require.True(t, ok)
	require.NotEmpty(t, runID)
	require.Equal(t, runID, end["run_id"])
	require.Equal(t, "failed", end["outcome"])
	require.Equal(t, "run did not complete", end["error"])
	data, err := os.ReadFile(filepath.Join(root, ".shark", "runs", runID, "run.log"))
	require.NoError(t, err)
	log := string(data)
	require.Equal(t, 1, strings.Count(log, "  run_end  "))
	require.Contains(t, log, "  run_end  "+key+"  outcome=unknown final_status=unknown stages=0")
	require.NotContains(t, log, "stage_start")
	require.NotContains(t, log, "stage_end")
	require.NotContains(t, stderr, "  run_end  ")
	require.NotContains(t, stdout, "  run_end  ")
}
