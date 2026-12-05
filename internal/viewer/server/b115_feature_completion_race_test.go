package server

import (
	"context"
	"database/sql"
	"database/sql/driver"
	"strings"
	"testing"

	"github.com/jwwelbor/shark-task-manager/internal/models"
	"github.com/jwwelbor/shark-task-manager/internal/repository/dbconn"
	"github.com/stretchr/testify/require"
	"modernc.org/sqlite"
)

type completionRaceConnector struct {
	path      string
	match     string
	afterRead func()
}

func (c completionRaceConnector) Driver() driver.Driver { return &sqlite.Driver{} }
func (c completionRaceConnector) Connect(context.Context) (driver.Conn, error) {
	conn, err := c.Driver().Open(c.path)
	if err != nil {
		return nil, err
	}
	return &completionRaceConn{Conn: conn, match: c.match, afterRead: c.afterRead}, nil
}

type completionRaceConn struct {
	driver.Conn
	match     string
	afterRead func()
}

func (c *completionRaceConn) BeginTx(ctx context.Context, opts driver.TxOptions) (driver.Tx, error) {
	return c.Conn.(driver.ConnBeginTx).BeginTx(ctx, opts)
}
func (c *completionRaceConn) ExecContext(ctx context.Context, query string, args []driver.NamedValue) (driver.Result, error) {
	return c.Conn.(driver.ExecerContext).ExecContext(ctx, query, args)
}
func (c *completionRaceConn) QueryContext(ctx context.Context, query string, args []driver.NamedValue) (driver.Rows, error) {
	rows, err := c.Conn.(driver.QueryerContext).QueryContext(ctx, query, args)
	if err != nil {
		return nil, err
	}
	match := c.match
	if match == "" {
		match = "SELECT id, key, status FROM tasks WHERE feature_id"
	}
	if c.afterRead != nil && strings.Contains(query, match) {
		callback := c.afterRead
		c.afterRead = nil
		return &completionRaceRows{Rows: rows, afterRead: callback}, nil
	}
	return rows, nil
}

type completionRaceRows struct {
	driver.Rows
	afterRead func()
}

func (r *completionRaceRows) Close() error {
	err := r.Rows.Close()
	if r.afterRead != nil {
		r.afterRead()
		r.afterRead = nil
	}
	return err
}

func TestB115FeatureCompletionRejectsStaleAdmissionSnapshot(t *testing.T) {
	fixture := newProgressCoherencyFixture(t, "active", "active", 0)
	_, err := fixture.db.Exec(`PRAGMA journal_mode=WAL`)
	require.NoError(t, err)
	taskID := insertProgressTask(t, fixture.db, fixture.featureID, "ready_for_review")
	var seq int
	var name, path string
	require.NoError(t, fixture.db.QueryRow(`PRAGMA database_list`).Scan(&seq, &name, &path))
	changed := false
	measured := sql.OpenDB(completionRaceConnector{path: path, afterRead: func() {
		_, writeErr := fixture.db.Exec(`UPDATE tasks SET status='todo' WHERE id=?`, taskID)
		require.NoError(t, writeErr)
		changed = true
	}})
	t.Cleanup(func() { _ = measured.Close() })
	wired := WireServices(dbconn.NewDB(measured), fixture.projectRoot)
	indexCalls := 0
	wired.FeatureService.SetSearchIndexer(b117TaskIndexer(func(models.EntityType, int64) error { indexCalls++; return nil }))
	_, err = wired.FeatureService.CompleteFeature(context.Background(), "E01-F01", false)
	require.True(t, changed)
	require.Error(t, err)
	require.Equal(t, "todo", entityStatus(t, fixture.db, "tasks", taskID))
	require.Zero(t, rowCount(t, fixture.db, "task_history", "task_id = ?", taskID))
	require.Zero(t, rowCount(t, fixture.db, "entity_history", "1 = 1"))
	require.Equal(t, "active", entityStatus(t, fixture.db, "features", fixture.featureID))
	require.Equal(t, "active", entityStatus(t, fixture.db, "epics", fixture.epicID))
	require.Zero(t, indexCalls)
	retry, err := wired.FeatureService.CompleteFeature(context.Background(), "E01-F01", false)
	require.NoError(t, err)
	require.True(t, retry.RequiresForce)
	require.Equal(t, []string{"T-E01-F01-001"}, retry.AffectedTasks)
	require.Zero(t, indexCalls)
	require.Zero(t, rowCount(t, fixture.db, "task_history", "task_id = ?", taskID))
}
