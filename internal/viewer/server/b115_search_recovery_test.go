package server

import (
	"bytes"
	"context"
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

func TestB115SearchFailureDoesNotStopOtherDependentRefreshes(t *testing.T) {
	fixture := newProgressCoherencyFixture(t, "active", "active", 0)
	body := strings.Replace(progressCoherencyWorkflow, `"todo": {"phase": "planning", "progress_weight": 0.0},`, `"blocked": {"phase": "blocked", "progress_weight": 0.0}, "todo": {"phase": "planning", "progress_weight": 0.0},`, 1)
	require.NotEqual(t, progressCoherencyWorkflow, body)
	require.NoError(t, os.WriteFile(filepath.Join(fixture.projectRoot, ".sharkconfig.json"), []byte(body), 0o644))
	config.ClearWorkflowCache()
	fixture.services = WireServices(fixture.db, fixture.projectRoot)
	root := insertProgressTask(t, fixture.db, fixture.featureID, "todo")
	var children []int64
	for i := 2; i <= 3; i++ {
		result, err := fixture.db.Exec(`INSERT INTO tasks (feature_id,key,title,status,priority,agent_type,depends_on,blocked_reason) VALUES (?,?,'dependent','blocked',5,'general',?,?)`, fixture.featureID, fmt.Sprintf("T-E01-F01-%03d", i), `["T-E01-F01-001"]`, "Auto-blocked: waiting")
		require.NoError(t, err)
		id, err := result.LastInsertId()
		require.NoError(t, err)
		children = append(children, id)
	}
	ctx := context.Background()
	index := repository.NewSearchRepository(fixture.db)
	require.NoError(t, index.RebuildIndex(ctx))
	var warnings bytes.Buffer
	previous := slog.Default()
	slog.SetDefault(slog.New(slog.NewJSONHandler(&warnings, nil)))
	t.Cleanup(func() { slog.SetDefault(previous) })
	attempts := map[int64]int{}
	fixture.services.TaskService.SetSearchIndexer(b117TaskIndexer(func(kind models.EntityType, id int64) error {
		if kind == models.EntityTypeTask {
			attempts[id]++
			if id == children[0] {
				return errors.New("injected search failure")
			}
		}
		return index.IndexEntity(ctx, kind, id)
	}))
	result, err := fixture.services.TaskService.TransitionStatus(ctx, "T-E01-F01-001", "completed", services.TransitionOptions{Force: true, Reason: "recovered"})
	require.NoError(t, err)
	require.True(t, result.Transitioned)
	require.Contains(t, warnings.String(), "search index update failed")
	require.Contains(t, warnings.String(), "injected search failure")
	require.Equal(t, map[int64]int{root: 1, children[0]: 1, children[1]: 1}, attempts)
	require.Equal(t, "todo", entityStatus(t, fixture.db, "tasks", children[0]))
	require.Equal(t, "todo", entityStatus(t, fixture.db, "tasks", children[1]))
	require.Equal(t, "blocked", b115IndexedTaskStatus(t, fixture, "T-E01-F01-002"))
	require.Equal(t, "todo", b115IndexedTaskStatus(t, fixture, "T-E01-F01-003"))
	require.NoError(t, index.RebuildIndex(ctx))
	require.Equal(t, "todo", b115IndexedTaskStatus(t, fixture, "T-E01-F01-002"))
}

func b115IndexedTaskStatus(t *testing.T, fixture *progressCoherencyFixture, key string) string {
	t.Helper()
	kind := "task"
	results, err := repository.NewSearchRepository(fixture.db).SearchAll(context.Background(), key, &kind)
	require.NoError(t, err)
	for _, result := range results {
		if result.Key == key && result.EntityType == kind {
			return result.Status
		}
	}
	t.Fatalf("task %s absent from search results", key)
	return ""
}
