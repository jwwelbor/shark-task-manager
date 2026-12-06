package entitydoc

import (
	"context"
	"database/sql"
	"database/sql/driver"
	"sync"
	"testing"
	"time"

	"github.com/jwwelbor/shark-task-manager/internal/repository/dbconn"
	"github.com/stretchr/testify/require"
	"modernc.org/sqlite"
)

type unlinkContextKey struct{}

type unlinkStep struct {
	name     string
	marker   any
	deadline time.Time
	err      error
}

// unlinkDriverTrace records real SQLite transaction operations. database/sql can
// invoke Rollback on its own goroutine when the transaction context is canceled.
type unlinkDriverTrace struct {
	beginErr       error
	deleteErr      error
	afterDelete    func(context.Context) error
	verify         func(context.Context) error
	beforeRollback func()
	rollbackErr    error
	rolledBack     chan struct{}

	mu    sync.Mutex
	steps []unlinkStep
}

func (trace *unlinkDriverTrace) record(name string, ctx context.Context) {
	step := unlinkStep{name: name}
	if ctx != nil {
		step.marker = ctx.Value(unlinkContextKey{})
		step.deadline, _ = ctx.Deadline()
		step.err = ctx.Err()
	}
	trace.mu.Lock()
	defer trace.mu.Unlock()
	trace.steps = append(trace.steps, step)
}

func (trace *unlinkDriverTrace) operationNames() []string {
	trace.mu.Lock()
	defer trace.mu.Unlock()
	names := make([]string, 0, len(trace.steps))
	for _, step := range trace.steps {
		names = append(names, step.name)
	}
	return names
}

type unlinkConnector struct {
	path  string
	trace *unlinkDriverTrace
}

func (c unlinkConnector) Driver() driver.Driver { return &sqlite.Driver{} }

func (c unlinkConnector) Connect(context.Context) (driver.Conn, error) {
	conn, err := c.Driver().Open(unlinkTestFileURI(c.path) + "?_pragma=foreign_keys(1)")
	if err != nil {
		return nil, err
	}
	return &unlinkConn{Conn: conn, trace: c.trace}, nil
}

type unlinkConn struct {
	driver.Conn
	trace *unlinkDriverTrace
}

func (c *unlinkConn) BeginTx(ctx context.Context, opts driver.TxOptions) (driver.Tx, error) {
	c.trace.record("begin", ctx)
	if c.trace.beginErr != nil {
		return nil, c.trace.beginErr
	}
	tx, err := c.Conn.(driver.ConnBeginTx).BeginTx(ctx, opts)
	if err != nil {
		return nil, err
	}
	return &unlinkTx{Tx: tx, trace: c.trace}, nil
}

func (c *unlinkConn) ExecContext(ctx context.Context, query string, args []driver.NamedValue) (driver.Result, error) {
	c.trace.record("delete", ctx)
	if c.trace.deleteErr != nil {
		return nil, c.trace.deleteErr
	}
	result, err := c.Conn.(driver.ExecerContext).ExecContext(ctx, query, args)
	if err != nil {
		return nil, err
	}
	c.trace.record("delete succeeded", nil)
	if c.trace.afterDelete != nil {
		return result, c.trace.afterDelete(ctx)
	}
	return result, nil
}

func (c *unlinkConn) QueryContext(ctx context.Context, query string, args []driver.NamedValue) (driver.Rows, error) {
	c.trace.record("verify", ctx)
	if c.trace.verify != nil {
		if err := c.trace.verify(ctx); err != nil {
			return nil, err
		}
	}
	return c.Conn.(driver.QueryerContext).QueryContext(ctx, query, args)
}

type unlinkTx struct {
	driver.Tx
	trace *unlinkDriverTrace
}

func (tx *unlinkTx) Commit() error {
	tx.trace.record("commit", nil)
	return tx.Tx.Commit()
}

func (tx *unlinkTx) Rollback() error {
	tx.trace.record("rollback", nil)
	if tx.trace.beforeRollback != nil {
		tx.trace.beforeRollback()
	}
	if err := tx.Tx.Rollback(); err != nil {
		return err
	}
	tx.trace.record("rollback completed", nil)
	if tx.trace.rolledBack != nil {
		tx.trace.rolledBack <- struct{}{}
	}
	return tx.trace.rollbackErr
}

func openTracedUnlinkRepo(t *testing.T, path string, trace *unlinkDriverTrace) *EntityDocumentRepository {
	t.Helper()
	writer := sql.OpenDB(unlinkConnector{path: path, trace: trace})
	t.Cleanup(func() { require.NoError(t, writer.Close()) })
	return NewEntityDocumentRepository(dbconn.NewDB(writer))
}
