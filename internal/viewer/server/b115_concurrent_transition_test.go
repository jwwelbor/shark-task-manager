package server

import (
	"context"
	"database/sql"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/jwwelbor/shark-task-manager/internal/config"
	"github.com/jwwelbor/shark-task-manager/internal/repository/dbconn"
	"github.com/jwwelbor/shark-task-manager/internal/services"
	"github.com/stretchr/testify/require"
)

// Both requests validate from the same completed snapshot. The first commits a
// regression; the stale second request must not cascade again, but a fresh
// retry may transition from the new nonterminal source.
func TestB115ConcurrentOrdinaryRegressionRejectsStaleAndRetries(t *testing.T) {
	f := b115MetadataRaceFixture(t, false)
	configPath := filepath.Join(f.projectRoot, ".sharkconfig.json")
	body, err := os.ReadFile(configPath)
	require.NoError(t, err)
	updated := strings.Replace(string(body), `"todo": {"phase": "planning", "progress_weight": 0.0},`, `"development": {"phase": "development", "progress_weight": 0.2}, "todo": {"phase": "planning", "progress_weight": 0.0},`, 1)
	require.NotEqual(t, string(body), updated)
	require.NoError(t, os.WriteFile(configPath, []byte(updated), 0600))
	config.ClearWorkflowCache()
	f.services = WireServices(f.db, f.projectRoot)
	var seq int
	var name, path string
	require.NoError(t, f.db.QueryRow(`PRAGMA database_list`).Scan(&seq, &name, &path))
	invoked := false
	measured := sql.OpenDB(completionRaceConnector{path: path, match: "WHERE key = ?", afterRead: func() {
		require.False(t, invoked)
		invoked = true
		first, transitionErr := f.services.TaskService.TransitionStatus(context.Background(), "T-E01-F01-002", "todo", services.TransitionOptions{Force: true, Reason: "first regression"})
		require.NoError(t, transitionErr)
		require.True(t, first.Transitioned)
	}})
	t.Cleanup(func() { _ = measured.Close() })
	wired := WireServices(dbconn.NewDB(measured), f.projectRoot)
	_, err = wired.TaskService.TransitionStatus(context.Background(), "T-E01-F01-002", "development", services.TransitionOptions{Force: true, Reason: "stale regression"})
	require.True(t, invoked)
	require.ErrorIs(t, err, services.ErrAdvanceGuardStaleFromStatus)
	b115AssertConcurrentRegression(t, f, "todo", 1)
	retry, err := f.services.TaskService.TransitionStatus(context.Background(), "T-E01-F01-002", "development", services.TransitionOptions{Force: true, Reason: "fresh retry"})
	require.NoError(t, err)
	require.True(t, retry.Transitioned)
	b115AssertConcurrentRegression(t, f, "development", 2)
}
func b115AssertConcurrentRegression(t *testing.T, f *progressCoherencyFixture, rootStatus string, rootHistory int) {
	t.Helper()
	var root, dependent, reason string
	require.NoError(t, f.db.QueryRow(`SELECT status FROM tasks WHERE key='T-E01-F01-002'`).Scan(&root))
	require.NoError(t, f.db.QueryRow(`SELECT status,blocked_reason FROM tasks WHERE key='T-E01-F01-001'`).Scan(&dependent, &reason))
	require.Equal(t, rootStatus, root)
	require.Equal(t, "blocked", dependent)
	require.Contains(t, reason, "T-E01-F01-002")
	require.Equal(t, rootHistory, rowCount(t, f.db, "entity_history", `entity_type='task' AND entity_id=(SELECT id FROM tasks WHERE key='T-E01-F01-002')`))
	require.Equal(t, 1, rowCount(t, f.db, "entity_history", `entity_type='task' AND entity_id=(SELECT id FROM tasks WHERE key='T-E01-F01-001')`))
	require.Equal(t, 1, rowCount(t, f.db, "entity_history", `entity_type='task' AND entity_id=(SELECT id FROM tasks WHERE key='T-E01-F01-002') AND from_status='completed' AND to_status='todo'`))
	if rootHistory == 2 {
		require.Equal(t, 1, rowCount(t, f.db, "entity_history", `entity_type='task' AND entity_id=(SELECT id FROM tasks WHERE key='T-E01-F01-002') AND from_status='todo' AND to_status='development'`))
	}
	require.Zero(t, rowCount(t, f.db, "advance_guard_consumptions", "1=1"))
}
