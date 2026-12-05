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
	path        string
	seen        *int
	queryMarker string
}

func (c b115LateGraphConnector) Driver() driver.Driver { return &sqlite.Driver{} }
func (c b115LateGraphConnector) Connect(context.Context) (driver.Conn, error) {
	conn, err := c.Driver().Open(c.path)
	if err != nil {
		return nil, err
	}
	return b115LateGraphConn{Conn: conn, seen: c.seen, queryMarker: c.queryMarker}, nil
}

type b115LateGraphConn struct {
	driver.Conn
	seen        *int
	queryMarker string
}

func (c b115LateGraphConn) BeginTx(ctx context.Context, opts driver.TxOptions) (driver.Tx, error) {
	return c.Conn.(driver.ConnBeginTx).BeginTx(ctx, opts)
}
func (c b115LateGraphConn) ExecContext(ctx context.Context, query string, args []driver.NamedValue) (driver.Result, error) {
	return c.Conn.(driver.ExecerContext).ExecContext(ctx, query, args)
}
func (c b115LateGraphConn) QueryContext(ctx context.Context, query string, args []driver.NamedValue) (driver.Rows, error) {
	rows, err := c.Conn.(driver.QueryerContext).QueryContext(ctx, query, args)
	if err != nil || !strings.Contains(query, c.queryMarker) {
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
		return errors.New("injected late graph read failure")
	}
	err := r.Rows.Next(values)
	if err == nil {
		*r.seen++
	}
	return err
}

func TestB115FeatureCompletionRollsBackLateGraphReadFailure(t *testing.T) {
	for name, marker := range map[string]string{
		"candidates":    "FROM tasks\n\t\tWHERE feature_id IN",
		"edges":         "SELECT er.from_entity_id, er.to_entity_id FROM entity_relationships er",
		"prerequisites": "SELECT t.status FROM entity_relationships er",
	} {
		t.Run(name, func(t *testing.T) { checkB115LateGraphReadFailure(t, marker) })
	}
}

func checkB115LateGraphReadFailure(t *testing.T, marker string) {
	t.Helper()
	f := newProgressCoherencyFixture(t, "active", "active", 0)
	body := strings.Replace(progressCoherencyWorkflow, `"todo": {"phase": "planning", "progress_weight": 0.0},`, `"blocked": {"phase": "blocked", "progress_weight": 0.0}, "todo": {"phase": "planning", "progress_weight": 0.0},`, 1)
	require.NotEqual(t, progressCoherencyWorkflow, body)
	require.NoError(t, os.WriteFile(filepath.Join(f.projectRoot, ".sharkconfig.json"), []byte(body), 0o644))
	root := insertProgressTask(t, f.db, f.featureID, "ready_for_review")
	otherFeature, err := f.db.Exec(`INSERT INTO features (epic_id,key,title,status,progress_pct) VALUES (?,'E01-F02','Other','active',0)`, f.epicID)
	require.NoError(t, err)
	otherFeatureID, err := otherFeature.LastInsertId()
	require.NoError(t, err)
	other, err := f.db.Exec(`INSERT INTO tasks (feature_id,key,title,status,priority,agent_type) VALUES (?,'T-E01-F02-001','Other','completed',5,'general')`, otherFeatureID)
	require.NoError(t, err)
	otherID, err := other.LastInsertId()
	require.NoError(t, err)
	child, err := f.db.Exec(`INSERT INTO tasks (feature_id,key,title,status,priority,agent_type,blocked_reason) VALUES (?,'T-E01-F02-002','Child','blocked',5,'general',?)`, otherFeatureID, "Auto-blocked: waiting")
	require.NoError(t, err)
	childID, err := child.LastInsertId()
	require.NoError(t, err)
	for _, prerequisite := range []int64{root, otherID} {
		_, err = f.db.Exec(`INSERT INTO entity_relationships (from_entity_type,from_entity_id,to_entity_type,to_entity_id,relationship_type) VALUES ('task',?,'task',?,'depends_on')`, childID, prerequisite)
		require.NoError(t, err)
	}
	seen := 0
	measured := sql.OpenDB(b115LateGraphConnector{path: filepath.Join(f.projectRoot, "progress-coherency.db"), seen: &seen, queryMarker: marker})
	t.Cleanup(func() { _ = measured.Close() })
	config.ClearWorkflowCache()
	wired := WireServices(dbconn.NewDB(measured), f.projectRoot)
	attempts := 0
	wired.FeatureService.SetSearchIndexer(b117TaskIndexer(func(models.EntityType, int64) error { attempts++; return nil }))
	_, err = wired.FeatureService.CompleteFeature(context.Background(), "E01-F01", true)
	require.ErrorContains(t, err, "injected late graph read failure")
	require.Equal(t, 1, seen)
	require.Equal(t, "ready_for_review", entityStatus(t, f.db, "tasks", root))
	require.Equal(t, "blocked", entityStatus(t, f.db, "tasks", childID))
	require.Equal(t, "completed", entityStatus(t, f.db, "tasks", otherID))
	var reason string
	require.NoError(t, f.db.QueryRow("SELECT blocked_reason FROM tasks WHERE id=?", childID).Scan(&reason))
	require.Equal(t, "Auto-blocked: waiting", reason)
	require.Equal(t, "active", entityStatus(t, f.db, "features", f.featureID))
	require.Equal(t, "active", entityStatus(t, f.db, "features", otherFeatureID))
	require.Equal(t, "active", entityStatus(t, f.db, "epics", f.epicID))
	require.Equal(t, 0.0, featureProgress(t, f.db, f.featureID))
	require.Equal(t, 0.0, featureProgress(t, f.db, otherFeatureID))
	require.Zero(t, rowCount(t, f.db, "task_history", "1=1"))
	require.Zero(t, rowCount(t, f.db, "entity_history", "1=1"))
	require.Zero(t, attempts)
}
