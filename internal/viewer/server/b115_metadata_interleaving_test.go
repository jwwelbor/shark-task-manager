package server

import (
	"context"
	"database/sql"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/jwwelbor/shark-task-manager/internal/config"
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

// The competing writer uses the production transition path, including its
// dependency cascade and aggregate update, while the metadata reader is paused.
func TestB115MetadataEditInterleavesWithDependencyTransition(t *testing.T) {
	for _, variant := range []struct {
		name            string
		parallel, clear bool
	}{{name: "normal"}, {name: "parallel", parallel: true}, {name: "clear", clear: true}} {
		for _, release := range []bool{false, true} {
			t.Run(fmt.Sprintf("%s/release=%v", variant.name, release), func(t *testing.T) {
				f := b115MetadataRaceFixture(t, release)
				var seq int
				var name, path string
				require.NoError(t, f.db.QueryRow(`PRAGMA database_list`).Scan(&seq, &name, &path))
				var live *models.Task
				var history int
				var progress float64
				measured := sql.OpenDB(completionRaceConnector{path: path, match: "WHERE key = ?", afterRead: func() {
					target := "todo"
					if release {
						target = "completed"
					}
					_, transitionErr := f.services.TaskService.TransitionStatus(context.Background(), "T-E01-F01-002", target, services.TransitionOptions{Force: true, Reason: "interleaved transition"})
					require.NoError(t, transitionErr)
					live, transitionErr = f.services.TaskService.GetTask(context.Background(), "T-E01-F01-001")
					require.NoError(t, transitionErr)
					history = rowCount(t, f.db, "entity_history", "entity_type = 'task'")
					progress = featureProgress(t, f.db, f.featureID)
				}})
				t.Cleanup(func() { _ = measured.Close() })
				wired := WireServices(dbconn.NewDB(measured), f.projectRoot)
				title := "updated after dependency transition"
				result, err := wired.TaskService.UpdateTask(context.Background(), "T-E01-F01-001", services.TaskUpdates{Title: &title, SkipResequence: variant.parallel, ClearDependsOn: variant.clear})
				require.NoError(t, err)
				b115AssertMetadataRace(t, f, live, result, title, release, history, progress)
			})
		}
	}
}

func b115MetadataRaceFixture(t *testing.T, release bool) *progressCoherencyFixture {
	t.Helper()
	f := newProgressCoherencyFixture(t, "active", "active", 0)
	body := strings.Replace(progressCoherencyWorkflow, `"todo": {"phase": "planning", "progress_weight": 0.0},`, `"blocked": {"phase": "blocked", "progress_weight": 0.0}, "todo": {"phase": "planning", "progress_weight": 0.0},`, 1)
	require.NotEqual(t, progressCoherencyWorkflow, body)
	require.NoError(t, os.WriteFile(filepath.Join(f.projectRoot, ".sharkconfig.json"), []byte(body), 0o644))
	config.ClearWorkflowCache()
	f.services = WireServices(f.db, f.projectRoot)
	_, err := f.db.Exec(`PRAGMA journal_mode=WAL`)
	require.NoError(t, err)
	dependent := insertProgressTask(t, f.db, f.featureID, "todo")
	_, err = f.db.Exec(`INSERT INTO tasks (feature_id,key,title,status,priority,agent_type) VALUES (?,'T-E01-F01-002','prerequisite','completed',5,'general')`, f.featureID)
	require.NoError(t, err)
	_, err = f.db.Exec(`UPDATE tasks SET depends_on='["T-E01-F01-002"]' WHERE id=?`, dependent)
	require.NoError(t, err)
	if release {
		_, err = f.services.TaskService.TransitionStatus(context.Background(), "T-E01-F01-002", "todo", services.TransitionOptions{Force: true, Reason: "regression"})
		require.NoError(t, err)
	}
	return f
}

func b115AssertMetadataRace(t *testing.T, f *progressCoherencyFixture, live, result *models.Task, title string, release bool, history int, progress float64) {
	t.Helper()
	require.NotNil(t, live)
	require.Equal(t, title, result.Title)
	require.Equal(t, live.Status, result.Status)
	require.Equal(t, live.BlockedReason, result.BlockedReason)
	require.Equal(t, live.BlockedAt, result.BlockedAt)
	if release {
		require.Equal(t, models.TaskStatus("todo"), live.Status)
		require.Nil(t, live.BlockedReason)
	} else {
		require.Equal(t, models.TaskStatus("blocked"), live.Status)
		require.NotNil(t, live.BlockedReason)
		require.True(t, live.BlockedAt.Valid)
	}
	persisted, err := f.services.TaskService.GetTask(context.Background(), "T-E01-F01-001")
	require.NoError(t, err)
	require.Equal(t, title, persisted.Title)
	require.Equal(t, result.Status, persisted.Status)
	require.Equal(t, result.BlockedReason, persisted.BlockedReason)
	require.Equal(t, result.BlockedAt, persisted.BlockedAt)
	require.Positive(t, history)
	require.Equal(t, history, rowCount(t, f.db, "entity_history", "entity_type = 'task'"))
	require.Equal(t, progress, featureProgress(t, f.db, f.featureID))
}
