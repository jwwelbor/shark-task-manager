package server

import (
	"context"
	"database/sql"
	"database/sql/driver"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/jwwelbor/shark-task-manager/internal/config"
	"github.com/jwwelbor/shark-task-manager/internal/models"
	"github.com/jwwelbor/shark-task-manager/internal/repository/dbconn"
	"github.com/jwwelbor/shark-task-manager/internal/services"
	"github.com/stretchr/testify/require"
	"modernc.org/sqlite"
)

var errB115CommitFailure = errors.New("injected pre-commit failure")

type b115CommitFailureConnector struct{ path string }

func (c b115CommitFailureConnector) Driver() driver.Driver { return &sqlite.Driver{} }
func (c b115CommitFailureConnector) Connect(context.Context) (driver.Conn, error) {
	conn, err := c.Driver().Open(c.path)
	if err != nil {
		return nil, err
	}
	return &b115CommitFailureConn{completionRaceConn: &completionRaceConn{Conn: conn}}, nil
}

type b115CommitFailureConn struct{ *completionRaceConn }

func (c *b115CommitFailureConn) BeginTx(ctx context.Context, opts driver.TxOptions) (driver.Tx, error) {
	tx, err := c.completionRaceConn.BeginTx(ctx, opts)
	if err != nil {
		return nil, err
	}
	return b115FailingCommitTx{Tx: tx}, nil
}

type b115FailingCommitTx struct{ driver.Tx }

func (t b115FailingCommitTx) Commit() error {
	if err := t.Tx.Rollback(); err != nil {
		return err
	}
	return errB115CommitFailure
}

// Simulate a commit rejected before it takes effect after the root, dependent
// and aggregate writes have been staged. This does not model an ambiguous
// commit whose durable outcome is unknown.
func TestB115TaskRegressionCommitFailureRollsBackAndSkipsIndex(t *testing.T) {
	f := b115MetadataRaceFixture(t, false)
	var seq int
	var name, path string
	require.NoError(t, f.db.QueryRow(`PRAGMA database_list`).Scan(&seq, &name, &path))
	measured := sql.OpenDB(b115CommitFailureConnector{path: path})
	t.Cleanup(func() { _ = measured.Close() })
	wired := WireServices(dbconn.NewDB(measured), f.projectRoot)
	indexCalls := 0
	wired.TaskService.SetSearchIndexer(b117TaskIndexer(func(models.EntityType, int64) error { indexCalls++; return nil }))
	_, err := wired.TaskService.TransitionStatus(context.Background(), "T-E01-F01-002", "todo", services.TransitionOptions{Force: true, Reason: "regression"})
	require.ErrorIs(t, err, errB115CommitFailure)
	var rootStatus, dependentStatus string
	var reason, blockedAt any
	require.NoError(t, f.db.QueryRow(`SELECT status FROM tasks WHERE key='T-E01-F01-002'`).Scan(&rootStatus))
	require.NoError(t, f.db.QueryRow(`SELECT status,blocked_reason,blocked_at FROM tasks WHERE key='T-E01-F01-001'`).Scan(&dependentStatus, &reason, &blockedAt))
	require.Equal(t, "completed", rootStatus)
	require.Equal(t, "todo", dependentStatus)
	require.Nil(t, reason)
	require.Nil(t, blockedAt)
	require.Zero(t, rowCount(t, f.db, "task_history", "1=1"))
	require.Zero(t, rowCount(t, f.db, "entity_history", "1=1"))
	require.Zero(t, rowCount(t, f.db, "advance_guard_consumptions", "1=1"))
	require.Zero(t, indexCalls)
	require.Equal(t, 0.0, featureProgress(t, f.db, f.featureID))
	require.Equal(t, "active", entityStatus(t, f.db, "features", f.featureID))
	require.Equal(t, "active", entityStatus(t, f.db, "epics", f.epicID))
}

func TestB115FeatureCompletionCommitFailureRollsBackAndSkipsIndex(t *testing.T) {
	f := newProgressCoherencyFixture(t, "active", "active", 0)
	body := strings.Replace(progressCoherencyWorkflow, `"todo": {"phase": "planning", "progress_weight": 0.0},`, `"blocked": {"phase": "blocked", "progress_weight": 0.0}, "todo": {"phase": "planning", "progress_weight": 0.0},`, 1)
	require.NotEqual(t, progressCoherencyWorkflow, body)
	require.NoError(t, os.WriteFile(filepath.Join(f.projectRoot, ".sharkconfig.json"), []byte(body), 0600))
	config.ClearWorkflowCache()
	root := insertProgressTask(t, f.db, f.featureID, "ready_for_review")
	other, err := f.db.Exec(`INSERT INTO features (epic_id,key,title,status,progress_pct) VALUES (?,'E01-F02','Other','active',0)`, f.epicID)
	require.NoError(t, err)
	otherID, err := other.LastInsertId()
	require.NoError(t, err)
	child, err := f.db.Exec(`INSERT INTO tasks (feature_id,key,title,status,priority,agent_type,depends_on,blocked_reason) VALUES (?,'T-E01-F02-001','Child','blocked',5,'general',?,?)`, otherID, `["T-E01-F01-001"]`, "Auto-blocked: waiting")
	require.NoError(t, err)
	childID, err := child.LastInsertId()
	require.NoError(t, err)
	var seq int
	var name, path string
	require.NoError(t, f.db.QueryRow(`PRAGMA database_list`).Scan(&seq, &name, &path))
	measured := sql.OpenDB(b115CommitFailureConnector{path: path})
	t.Cleanup(func() { _ = measured.Close() })
	wired := WireServices(dbconn.NewDB(measured), f.projectRoot)
	calls := 0
	wired.FeatureService.SetSearchIndexer(b117TaskIndexer(func(models.EntityType, int64) error { calls++; return nil }))
	_, err = wired.FeatureService.CompleteFeature(context.Background(), "E01-F01", false)
	require.ErrorIs(t, err, errB115CommitFailure)
	require.Equal(t, "ready_for_review", entityStatus(t, f.db, "tasks", root))
	require.Equal(t, "blocked", entityStatus(t, f.db, "tasks", childID))
	var reason string
	require.NoError(t, f.db.QueryRow(`SELECT blocked_reason FROM tasks WHERE id=?`, childID).Scan(&reason))
	require.Equal(t, "Auto-blocked: waiting", reason)
	require.Equal(t, "active", entityStatus(t, f.db, "features", f.featureID))
	require.Equal(t, "active", entityStatus(t, f.db, "features", otherID))
	require.Equal(t, "active", entityStatus(t, f.db, "epics", f.epicID))
	require.Equal(t, 0.0, featureProgress(t, f.db, f.featureID))
	require.Equal(t, 0.0, featureProgress(t, f.db, otherID))
	require.Zero(t, rowCount(t, f.db, "task_history", "1=1"))
	require.Zero(t, rowCount(t, f.db, "entity_history", "1=1"))
	require.Zero(t, calls)
}
