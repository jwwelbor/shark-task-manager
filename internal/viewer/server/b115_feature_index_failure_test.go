package server

import (
	"bytes"
	"context"
	"database/sql"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/jwwelbor/shark-task-manager/internal/config"
	"github.com/jwwelbor/shark-task-manager/internal/models"
	"github.com/jwwelbor/shark-task-manager/internal/repository"
	"github.com/jwwelbor/shark-task-manager/internal/services"
	"github.com/stretchr/testify/require"
)

func TestB115FeatureCompletionIndexFailureKeepsResultAndOtherRefreshes(t *testing.T) {
	healthy := b115CompleteWithIndexFailure(t, false)
	failure := b115CompleteWithIndexFailure(t, true)
	require.Equal(t, healthy, failure)
}

func b115CompleteWithIndexFailure(t *testing.T, fail bool) *services.FeatureCompleteResult {
	t.Helper()
	fixture := newProgressCoherencyFixture(t, "active", "active", 0)
	observer, err := sql.Open("sqlite", filepath.Join(fixture.projectRoot, "progress-coherency.db"))
	require.NoError(t, err)
	t.Cleanup(func() { _ = observer.Close() })
	body := strings.Replace(progressCoherencyWorkflow, `"todo": {"phase": "planning", "progress_weight": 0.0},`, `"blocked": {"phase": "blocked", "progress_weight": 0.0}, "todo": {"phase": "planning", "progress_weight": 0.0},`, 1)
	require.NoError(t, os.WriteFile(filepath.Join(fixture.projectRoot, ".sharkconfig.json"), []byte(body), 0o644))
	config.ClearWorkflowCache()
	fixture.services = WireServices(fixture.db, fixture.projectRoot)
	root := insertProgressTask(t, fixture.db, fixture.featureID, "ready_for_review")
	var childIDs []int64
	for i := 2; i <= 3; i++ {
		result, err := fixture.db.Exec(`INSERT INTO tasks (feature_id,key,title,status,priority,agent_type,depends_on,blocked_reason) VALUES (?,?,'child','blocked',5,'general',?,?)`, fixture.featureID, fmt.Sprintf("T-E01-F01-%03d", i), `["T-E01-F01-001"]`, "Auto-blocked: waiting")
		require.NoError(t, err)
		id, err := result.LastInsertId()
		require.NoError(t, err)
		childIDs = append(childIDs, id)
	}
	ctx := context.Background()
	index := repository.NewSearchRepository(fixture.db)
	require.NoError(t, index.RebuildIndex(ctx))
	var logs bytes.Buffer
	previous := slog.Default()
	slog.SetDefault(slog.New(slog.NewJSONHandler(&logs, nil)))
	t.Cleanup(func() { slog.SetDefault(previous) })
	fixture.services.FeatureService.SetSearchIndexer(b117TaskIndexer(func(kind models.EntityType, id int64) error {
		for _, child := range childIDs {
			var status string
			require.NoError(t, observer.QueryRow("SELECT status FROM tasks WHERE id=?", child).Scan(&status))
			require.Equal(t, "completed", status)
		}
		b115AssertCompletionCommitted(t, observer, fixture, append([]int64{root}, childIDs...))
		if fail && kind == models.EntityTypeTask && id == childIDs[0] {
			return errors.New("injected feature index failure")
		}
		return index.IndexEntity(ctx, kind, id)
	}))
	result, err := fixture.services.FeatureService.CompleteFeature(ctx, "E01-F01", true)
	require.NoError(t, err)
	require.Equal(t, "completed", entityStatus(t, fixture.db, "tasks", childIDs[0]))
	require.Equal(t, "completed", entityStatus(t, fixture.db, "tasks", childIDs[1]))
	require.Equal(t, "completed", b115IndexedTaskStatus(t, fixture, "T-E01-F01-003"))
	if fail {
		require.Contains(t, logs.String(), "injected feature index failure")
		require.Equal(t, "blocked", b115IndexedTaskStatus(t, fixture, "T-E01-F01-002"))
		require.NoError(t, index.RebuildIndex(ctx))
		require.Equal(t, "completed", b115IndexedTaskStatus(t, fixture, "T-E01-F01-002"))
	}
	return result
}

func b115AssertCompletionCommitted(t *testing.T, observer *sql.DB, fixture *progressCoherencyFixture, taskIDs []int64) {
	t.Helper()
	for _, taskID := range taskIDs {
		var status string
		var count int
		require.NoError(t, observer.QueryRow("SELECT status FROM tasks WHERE id=?", taskID).Scan(&status))
		require.Equal(t, "completed", status)
		require.NoError(t, observer.QueryRow("SELECT COUNT(*) FROM entity_history WHERE entity_type='task' AND entity_id=?", taskID).Scan(&count))
		require.Equal(t, 1, count)
		require.NoError(t, observer.QueryRow("SELECT COUNT(*) FROM task_history WHERE task_id=?", taskID).Scan(&count))
		require.Zero(t, count)
	}
	var featureStatus, epicStatus string
	var progress float64
	require.NoError(t, observer.QueryRow("SELECT status,progress_pct FROM features WHERE id=?", fixture.featureID).Scan(&featureStatus, &progress))
	require.NoError(t, observer.QueryRow("SELECT status FROM epics WHERE id=?", fixture.epicID).Scan(&epicStatus))
	require.Equal(t, "completed", featureStatus)
	require.Equal(t, 100.0, progress)
	require.Equal(t, "completed", epicStatus)
	for _, entity := range []struct {
		kind string
		id   int64
	}{{"feature", fixture.featureID}, {"epic", fixture.epicID}} {
		var count int
		require.NoError(t, observer.QueryRow("SELECT COUNT(*) FROM entity_history WHERE entity_type=? AND entity_id=?", entity.kind, entity.id).Scan(&count))
		require.Equal(t, 1, count)
	}
}
