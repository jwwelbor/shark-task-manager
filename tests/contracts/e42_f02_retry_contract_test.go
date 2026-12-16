package contracts

import (
	"database/sql"
	"os"
	"path/filepath"
	"testing"

	"github.com/jwwelbor/shark-task-manager/internal/runner"
	"github.com/stretchr/testify/require"
)

func TestTC007InfrastructureRetryDoesNotAdvanceReworkWindow(t *testing.T) {
	binary := buildReworkStopBinary(t)
	f := newReworkStopEntityFixture(t, binary, reworkStopBug, "review", "", "")
	session := f.claim(t)
	const runID = "tc007-retry"
	reply := gateReply("fail", "blocker-a", "blocker-b")
	prior := f.applyResult(t, session, "tc007-prior", gateReply("fail", "blocker-a", "blocker-b", "blocker-c"))
	require.False(t, prior.ReworkStop.ShouldPause)
	f.shark(t, "release", f.key, "--session", session)
	require.Equal(t, "spawn_agent", f.next(t).Action)
	session = f.claim(t)
	toReview := f.applyResult(t, session, "tc007-return-to-review", gateReply("pass"))
	require.Equal(t, "review", toReview.ToStatus)
	before := f.readReworkWindow(t)
	require.Len(t, before, 1)
	require.Equal(t, map[string]struct{}{"blocker-a": {}, "blocker-b": {}, "blocker-c": {}}, before[0].Blockers)
	createGateSummaryFailureTrigger(t, f.db)
	path := filepath.Join(t.TempDir(), runID+".json")
	require.NoError(t, os.WriteFile(path, []byte(reply), 0o600))
	failed := f.sharkFails(t, "run", f.key, "--apply-result", path, "--run-id", runID, "--session", session)
	require.Contains(t, failed, "injected infrastructure failure")
	require.Equal(t, before, f.readReworkWindow(t), "a failed persistence attempt must preserve earlier semantic blockers")
	dirs, err := filepath.Glob(filepath.Join(f.project, ".shark", "runs", "*"+runID+"*"))
	require.NoError(t, err)
	require.Len(t, dirs, 1, "the failed persistence attempt retains its bound result")
	persisted, err := os.ReadFile(filepath.Join(dirs[0], "result.json"))
	require.NoError(t, err)
	require.Equal(t, []byte(reply), persisted, "the retry must use the immutable accepted result bytes")
	dropGateSummaryFailureTrigger(t, f.db)

	// Apply the same immutable result and operation identity after the transient
	// store failure. The result file must be byte-identical to the sidecar.
	applied := f.applyResult(t, session, runID, reply)
	require.NotNil(t, applied.ReworkStop)
	require.False(t, applied.ReworkStop.ShouldPause, "the retried semantic result strictly shrinks the earlier blocker set")
	require.Equal(t, []string{"blocker-a", "blocker-b", "blocker-c"}, applied.ReworkStop.PriorBlockers)
	require.Equal(t, []string{"blocker-a", "blocker-b"}, applied.ReworkStop.CurrentBlockers)
	window := f.readReworkWindow(t)
	require.Len(t, window, 2, "infrastructure retry preserves the earlier entry and adds one semantic result")
	require.Equal(t, before[0].Blockers, window[0].Blockers)
	require.Equal(t, map[string]struct{}{"blocker-a": {}, "blocker-b": {}}, window[1].Blockers)
	require.True(t, runner.ReworkHistoryMadeProgress(tc009BlockerSets(window)))
	f.shark(t, "release", f.key, "--session", session)
}

func createGateSummaryFailureTrigger(t *testing.T, databasePath string) {
	t.Helper()
	db, err := sql.Open("sqlite", databasePath)
	require.NoError(t, err)
	defer func() { require.NoError(t, db.Close()) }()
	_, err = db.Exec(`CREATE TRIGGER fail_e42_gate_summary BEFORE INSERT ON entity_notes
		WHEN NEW.metadata LIKE '%"record_kind":"gate_summary"%'
		BEGIN SELECT RAISE(ABORT, 'injected infrastructure failure'); END;`)
	require.NoError(t, err)
}

func dropGateSummaryFailureTrigger(t *testing.T, databasePath string) {
	t.Helper()
	db, err := sql.Open("sqlite", databasePath)
	require.NoError(t, err)
	defer func() { require.NoError(t, db.Close()) }()
	_, err = db.Exec(`DROP TRIGGER fail_e42_gate_summary`)
	require.NoError(t, err)
}

func tc009BlockerSets(window []runner.GateReworkEntry) []map[string]struct{} {
	sets := make([]map[string]struct{}, 0, len(window))
	for _, entry := range window {
		sets = append(sets, entry.Blockers)
	}
	return sets
}
