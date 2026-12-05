package server

import (
	"context"
	"database/sql"
	"fmt"
	"testing"

	"github.com/jwwelbor/shark-task-manager/internal/models"
	"github.com/jwwelbor/shark-task-manager/internal/repository/dbconn"
	"github.com/jwwelbor/shark-task-manager/internal/services"
	"github.com/stretchr/testify/require"
)

func TestB115MetadataEditReturnsLiveHoldAfterConcurrentChange(t *testing.T) {
	for _, variant := range []struct {
		name            string
		parallel, clear bool
	}{{name: "normal"}, {name: "parallel", parallel: true}, {name: "clear", clear: true}} {
		for _, release := range []bool{false, true} {
			t.Run(fmt.Sprintf("%s/release=%v", variant.name, release), func(t *testing.T) { checkB115MetadataRace(t, variant.parallel, variant.clear, release) })
		}
	}
}

func checkB115MetadataRace(t *testing.T, parallel, clear, release bool) {
	t.Helper()
	fixture := newProgressCoherencyFixture(t, "active", "active", 0)
	_, err := fixture.db.Exec(`PRAGMA journal_mode=WAL`)
	require.NoError(t, err)
	initial := "todo"
	if release {
		initial = "blocked"
	}
	taskID := insertProgressTask(t, fixture.db, fixture.featureID, initial)
	if release {
		_, err = fixture.db.Exec(`UPDATE tasks SET blocked_reason='Auto-blocked: test', blocked_at='2026-01-02 03:04:05' WHERE id=?`, taskID)
		require.NoError(t, err)
	}
	var seq int
	var name, path string
	require.NoError(t, fixture.db.QueryRow(`PRAGMA database_list`).Scan(&seq, &name, &path))
	changed := false
	measured := sql.OpenDB(completionRaceConnector{path: path, match: "WHERE key = ?", afterRead: func() {
		var writeErr error
		if release {
			_, writeErr = fixture.db.Exec(`UPDATE tasks SET status='todo', blocked_reason=NULL, blocked_at=NULL WHERE id=?`, taskID)
		} else {
			_, writeErr = fixture.db.Exec(`UPDATE tasks SET status='blocked', blocked_reason='Auto-blocked: test', blocked_at='2026-01-02 03:04:05' WHERE id=?`, taskID)
		}
		require.NoError(t, writeErr)
		changed = true
	}})
	t.Cleanup(func() { _ = measured.Close() })
	wired := WireServices(dbconn.NewDB(measured), fixture.projectRoot)
	title := "updated title"
	result, err := wired.TaskService.UpdateTask(context.Background(), "T-E01-F01-001", services.TaskUpdates{Title: &title, SkipResequence: parallel, ClearDependsOn: clear})
	require.NoError(t, err)
	require.True(t, changed)
	require.Equal(t, title, result.Title)
	expected := models.TaskStatus("blocked")
	if release {
		expected = "todo"
	}
	require.Equal(t, expected, result.Status)
	require.Equal(t, !release, result.BlockedAt.Valid)
	if release {
		require.Nil(t, result.BlockedReason)
	} else {
		require.NotNil(t, result.BlockedReason)
		require.Equal(t, "Auto-blocked: test", *result.BlockedReason)
	}
	require.Equal(t, string(expected), entityStatus(t, fixture.db, "tasks", taskID))
	require.Equal(t, 0.0, featureProgress(t, fixture.db, fixture.featureID))
	require.Zero(t, rowCount(t, fixture.db, "entity_history", "1 = 1"))
	require.Zero(t, rowCount(t, fixture.db, "task_history", "task_id = ?", taskID))
}
