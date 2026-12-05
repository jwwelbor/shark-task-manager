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
	"github.com/stretchr/testify/require"
	"modernc.org/sqlite"
)

type b115LateGraphConnector struct {
	path string
	seen *int
}

func (c b115LateGraphConnector) Driver() driver.Driver { return &sqlite.Driver{} }
func (c b115LateGraphConnector) Connect(context.Context) (driver.Conn, error) {
	conn, err := c.Driver().Open(c.path)
	if err != nil {
		return nil, err
	}
	return b115LateGraphConn{Conn: conn, seen: c.seen}, nil
}

type b115LateGraphConn struct {
	driver.Conn
	seen *int
}

func (c b115LateGraphConn) BeginTx(ctx context.Context, opts driver.TxOptions) (driver.Tx, error) {
	return c.Conn.(driver.ConnBeginTx).BeginTx(ctx, opts)
}
func (c b115LateGraphConn) ExecContext(ctx context.Context, query string, args []driver.NamedValue) (driver.Result, error) {
	return c.Conn.(driver.ExecerContext).ExecContext(ctx, query, args)
}
func (c b115LateGraphConn) QueryContext(ctx context.Context, query string, args []driver.NamedValue) (driver.Rows, error) {
	rows, err := c.Conn.(driver.QueryerContext).QueryContext(ctx, query, args)
	if err != nil || !strings.Contains(query, "FROM tasks\n\t\tWHERE feature_id IN") {
		return rows, err
	}
	return &b115LateGraphRows{Rows: rows, seen: c.seen}, nil
}

type b115LateGraphRows struct {
	driver.Rows
	seen *int
}

func (r *b115LateGraphRows) Next(values []driver.Value) error {
	if *r.seen == 1 {
		return errors.New("injected late candidate read failure")
	}
	err := r.Rows.Next(values)
	if err == nil {
		*r.seen++
	}
	return err
}

func TestB115FeatureCompletionRollsBackLateGraphReadFailure(t *testing.T) {
	f := newProgressCoherencyFixture(t, "active", "active", 0)
	body := strings.Replace(progressCoherencyWorkflow, `"todo": {"phase": "planning", "progress_weight": 0.0},`, `"blocked": {"phase": "blocked", "progress_weight": 0.0}, "todo": {"phase": "planning", "progress_weight": 0.0},`, 1)
	require.NotEqual(t, progressCoherencyWorkflow, body)
	require.NoError(t, os.WriteFile(filepath.Join(f.projectRoot, ".sharkconfig.json"), []byte(body), 0o644))
	root := insertProgressTask(t, f.db, f.featureID, "ready_for_review")
	child, err := f.db.Exec(`INSERT INTO tasks (feature_id,key,title,status,priority,agent_type,depends_on,blocked_reason) VALUES (?,'T-E01-F01-002','Child','blocked',5,'general',?,?)`, f.featureID, `["T-E01-F01-001"]`, "Auto-blocked: waiting")
	require.NoError(t, err)
	childID, err := child.LastInsertId()
	require.NoError(t, err)
	seen := 0
	measured := sql.OpenDB(b115LateGraphConnector{path: filepath.Join(f.projectRoot, "progress-coherency.db"), seen: &seen})
	t.Cleanup(func() { _ = measured.Close() })
	config.ClearWorkflowCache()
	wired := WireServices(dbconn.NewDB(measured), f.projectRoot)
	attempts := 0
	wired.FeatureService.SetSearchIndexer(b117TaskIndexer(func(models.EntityType, int64) error { attempts++; return nil }))
	_, err = wired.FeatureService.CompleteFeature(context.Background(), "E01-F01", true)
	require.ErrorContains(t, err, "injected late candidate read failure")
	require.Equal(t, 1, seen)
	require.Equal(t, "ready_for_review", entityStatus(t, f.db, "tasks", root))
	require.Equal(t, "blocked", entityStatus(t, f.db, "tasks", childID))
	require.Equal(t, "active", entityStatus(t, f.db, "features", f.featureID))
	require.Equal(t, "active", entityStatus(t, f.db, "epics", f.epicID))
	require.Equal(t, 0.0, featureProgress(t, f.db, f.featureID))
	require.Zero(t, rowCount(t, f.db, "task_history", "1=1"))
	require.Zero(t, rowCount(t, f.db, "entity_history", "1=1"))
	require.Zero(t, attempts)
}
