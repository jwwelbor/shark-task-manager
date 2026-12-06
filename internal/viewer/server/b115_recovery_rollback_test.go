package server

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/jwwelbor/shark-task-manager/internal/config"
	"github.com/jwwelbor/shark-task-manager/internal/models"
	"github.com/jwwelbor/shark-task-manager/internal/repository"
	"github.com/stretchr/testify/require"
)

// Failure after the root's batch write must roll back the entire feature
// completion when a dependent cannot be released.
func TestB115FeatureCompletionRollsBackOnRecoveryWriteFailure(t *testing.T) {
	f := newProgressCoherencyFixture(t, "active", "active", 0)
	body := strings.Replace(progressCoherencyWorkflow, `"todo": {"phase": "planning", "progress_weight": 0.0},`, `"blocked": {"phase": "blocked", "progress_weight": 0.0}, "todo": {"phase": "planning", "progress_weight": 0.0},`, 1)
	require.NotEqual(t, progressCoherencyWorkflow, body)
	require.NoError(t, os.WriteFile(filepath.Join(f.projectRoot, ".sharkconfig.json"), []byte(body), 0o644))
	config.ClearWorkflowCache()
	f.services = WireServices(f.db, f.projectRoot)
	root := insertProgressTask(t, f.db, f.featureID, "ready_for_review")
	other, err := f.db.Exec(`INSERT INTO features (epic_id,key,title,status,progress_pct) VALUES (?,'E01-F02','Other','active',0)`, f.epicID)
	require.NoError(t, err)
	otherID, err := other.LastInsertId()
	require.NoError(t, err)
	child, err := f.db.Exec(`INSERT INTO tasks (feature_id,key,title,status,priority,agent_type,depends_on,blocked_reason) VALUES (?,'T-E01-F02-001','Child','blocked',5,'general',?,?)`, otherID, `["T-E01-F01-001"]`, "Auto-blocked: waiting")
	require.NoError(t, err)
	childID, err := child.LastInsertId()
	require.NoError(t, err)
	require.NoError(t, repository.NewSearchRepository(f.db).RebuildIndex(context.Background()))
	_, err = f.db.Exec(`CREATE TRIGGER b115_recovery_failure BEFORE UPDATE OF status ON tasks WHEN OLD.key='T-E01-F02-001' AND (SELECT status FROM tasks WHERE key='T-E01-F01-001')='completed' BEGIN SELECT RAISE(ABORT, 'injected recovery failure'); END`)
	require.NoError(t, err)
	attempts := 0
	f.services.FeatureService.SetSearchIndexer(b117TaskIndexer(func(models.EntityType, int64) error { attempts++; return nil }))
	_, err = f.services.FeatureService.CompleteFeature(context.Background(), "E01-F01", false)
	require.ErrorContains(t, err, "injected recovery failure")
	require.Equal(t, "ready_for_review", entityStatus(t, f.db, "tasks", root))
	require.Equal(t, "blocked", entityStatus(t, f.db, "tasks", childID))
	var reason string
	require.NoError(t, f.db.QueryRow(`SELECT blocked_reason FROM tasks WHERE id=?`, childID).Scan(&reason))
	require.Equal(t, "Auto-blocked: waiting", reason)
	require.Equal(t, "active", entityStatus(t, f.db, "features", f.featureID))
	require.Equal(t, "active", entityStatus(t, f.db, "features", otherID))
	require.Equal(t, "active", entityStatus(t, f.db, "epics", f.epicID))
	require.Equal(t, 0.0, featureProgress(t, f.db, f.featureID))
	require.Zero(t, rowCount(t, f.db, "task_history", "1=1"))
	require.Zero(t, rowCount(t, f.db, "entity_history", "1=1"))
	require.Zero(t, attempts)
	require.Equal(t, "blocked", b115IndexedTaskStatus(t, f, "T-E01-F02-001"))
}
