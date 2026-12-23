package server

import (
	"bytes"
	"context"
	"database/sql"
	"errors"
	"log/slog"
	"path/filepath"
	"testing"

	"github.com/jwwelbor/shark-task-manager/internal/models"
	"github.com/jwwelbor/shark-task-manager/internal/services"
	"github.com/stretchr/testify/require"
)

func TestB115GuardedReworkPreservesResultWhenDependentIndexFails(t *testing.T) {
	healthy := b115ReworkWithIndexFailure(t, false)
	failed := b115ReworkWithIndexFailure(t, true)
	require.Equal(t, healthy, failed)
}

func b115ReworkWithIndexFailure(t *testing.T, fail bool) *services.TransitionResult {
	t.Helper()
	fixture := newProgressCoherencyFixture(t, "active", "active", 0)
	observer, err := sql.Open("sqlite", filepath.Join(fixture.projectRoot, "progress-coherency.db"))
	require.NoError(t, err)
	t.Cleanup(func() { _ = observer.Close() })
	b117WireTaskRoutes(t, fixture, b117TaskRoutes)
	root := insertProgressTask(t, fixture.db, fixture.featureID, "completed")
	childResult, err := fixture.db.Exec(`INSERT INTO tasks (feature_id,key,title,status,priority,agent_type,depends_on) VALUES (?,'T-E01-F01-002','dependent','development',5,'general',?)`, fixture.featureID, `["T-E01-F01-001"]`)
	require.NoError(t, err)
	child, err := childResult.LastInsertId()
	require.NoError(t, err)
	authority := &b117RouteAuthority{t: t, taskID: root}
	svc := fixture.services.TaskService
	svc.SetReviewReworkQuestionBlocker(authority)
	var warnings bytes.Buffer
	previous := slog.Default()
	slog.SetDefault(slog.New(slog.NewJSONHandler(&warnings, nil)))
	t.Cleanup(func() { slog.SetDefault(previous) })
	calls := map[int64]int{}
	svc.SetSearchIndexer(b117TaskIndexer(func(kind models.EntityType, id int64) error {
		if kind == models.EntityTypeTask {
			calls[id]++
			var rootStatus, childStatus string
			require.NoError(t, observer.QueryRow("SELECT status FROM tasks WHERE id=?", root).Scan(&rootStatus))
			require.NoError(t, observer.QueryRow("SELECT status FROM tasks WHERE id=?", child).Scan(&childStatus))
			require.Equal(t, "development", rootStatus)
			require.Equal(t, "blocked", childStatus)
			b115AssertReworkCommitted(t, observer, fixture, root, child)
			if fail && id == child {
				return errors.New("injected dependent index failure")
			}
		}
		return nil
	}))
	parent := services.ParentLeaseAuthority{EntityType: models.EntityTypeFeature, EntityKey: "E01-F01", SessionID: "B117-parent-session"}
	result, err := svc.TransitionReviewRework(context.Background(), b117ChildKey, "fail", "development", "rework", "reviewer", parent, authority)
	require.NoError(t, err)
	require.True(t, result.Transitioned)
	require.Equal(t, "completed", result.FromStatus)
	require.Equal(t, "development", result.ToStatus)
	if fail {
		require.Contains(t, warnings.String(), "injected dependent index failure")
	} else {
		require.Empty(t, warnings.String())
	}
	require.Equal(t, map[int64]int{root: 1, child: 1}, calls)
	require.Equal(t, 1, rowCount(t, fixture.db, "entity_history", "entity_type='task' AND entity_id=? AND to_status='blocked'", child))
	require.Equal(t, 1, rowCount(t, fixture.db, "advance_guard_consumptions", "entity_type='task' AND entity_id=?", root))
	return result
}

func b115AssertReworkCommitted(t *testing.T, observer *sql.DB, fixture *progressCoherencyFixture, root, child int64) {
	t.Helper()
	for _, taskID := range []int64{root, child} {
		var count int
		require.NoError(t, observer.QueryRow("SELECT COUNT(*) FROM entity_history WHERE entity_type='task' AND entity_id=?", taskID).Scan(&count))
		require.Equal(t, 1, count)
	}
	var count int
	require.NoError(t, observer.QueryRow("SELECT COUNT(*) FROM entity_history WHERE entity_type='task' AND entity_id=?", root).Scan(&count))
	require.Equal(t, 1, count)
	require.NoError(t, observer.QueryRow("SELECT COUNT(*) FROM advance_guard_consumptions WHERE entity_type='task' AND entity_id=?", root).Scan(&count))
	require.Equal(t, 1, count)
	require.NoError(t, observer.QueryRow("SELECT COUNT(*) FROM entity_notes WHERE entity_type='task' AND entity_id=? AND note_type='rejection'", root).Scan(&count))
	require.Equal(t, 1, count)
	var note string
	require.NoError(t, observer.QueryRow("SELECT content FROM entity_notes WHERE entity_type='task' AND entity_id=? AND note_type='rejection'", root).Scan(&note))
	require.Contains(t, note, "rework")
	var featureStatus, epicStatus string
	var progress float64
	require.NoError(t, observer.QueryRow("SELECT status, progress_pct FROM features WHERE id=?", fixture.featureID).Scan(&featureStatus, &progress))
	require.NoError(t, observer.QueryRow("SELECT status FROM epics WHERE id=?", fixture.epicID).Scan(&epicStatus))
	require.Equal(t, "active", featureStatus)
	require.Equal(t, 0.0, progress)
	require.Equal(t, "active", epicStatus)
}
