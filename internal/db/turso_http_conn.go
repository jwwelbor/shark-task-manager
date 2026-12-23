package db

import (
	"context"
	"database/sql"
	"database/sql/driver"
	"errors"
	"net/url"
	"strings"

	"github.com/tursodatabase/libsql-client-go/libsql"
)

var (
	_ driver.Conn               = (*tursoHTTPConn)(nil)
	_ driver.ConnBeginTx        = (*tursoHTTPConn)(nil)
	_ driver.ConnPrepareContext = (*tursoHTTPConn)(nil)
	_ driver.ExecerContext      = (*tursoHTTPConn)(nil)
	_ driver.QueryerContext     = (*tursoHTTPConn)(nil)
	_ driver.Pinger             = (*tursoHTTPConn)(nil)
	_ driver.SessionResetter    = (*tursoHTTPConn)(nil)
	_ driver.Validator          = (*tursoHTTPConn)(nil)
	_ driver.NamedValueChecker  = (*tursoHTTPConn)(nil)
)

// openTursoSQLDB wraps HTTP-based libSQL URLs (libsql://, https://, http://)
// with tursoHTTPConnector so connections survive Turso Cloud's stateless
// autocommit Hrana v2 responses (empty baton) and apply PRAGMA foreign_keys = OFF
// atomically with BEGIN or the next statement on a fresh stream.
func openTursoSQLDB(dsn string) (*sql.DB, error) {
	u, err := url.Parse(dsn)
	if err == nil && isTursoHTTPScheme(u.Scheme) {
		return sql.OpenDB(&tursoHTTPConnector{dsn: dsn}), nil
	}
	return sql.Open("libsql", dsn)
}

func isTursoHTTPScheme(scheme string) bool {
	return strings.EqualFold(scheme, "libsql") ||
		strings.EqualFold(scheme, "https") ||
		strings.EqualFold(scheme, "http")
}

type tursoHTTPConnector struct {
	dsn string
}

func (c *tursoHTTPConnector) Connect(_ context.Context) (driver.Conn, error) {
	inner, err := (libsql.Driver{}).Open(c.dsn)
	if err != nil {
		return nil, RedactAuthTokenInError(err)
	}
	return &tursoHTTPConn{dsn: c.dsn, inner: inner}, nil
}

func (c *tursoHTTPConnector) Driver() driver.Driver {
	return libsql.Driver{}
}

type tursoHTTPConn struct {
	dsn              string
	inner            driver.Conn
	inTx             bool
	fkDisabled       bool
	fkAppliedOnInner bool
	closed           bool
	invalid          bool
}

func (c *tursoHTTPConn) reopenInner() error {
	if c.closed {
		return sql.ErrConnDone
	}
	fresh, err := (libsql.Driver{}).Open(c.dsn)
	if err != nil {
		return RedactAuthTokenInError(err)
	}
	if c.inner != nil {
		_ = c.inner.Close()
	}
	c.inner = fresh
	c.fkAppliedOnInner = false
	return nil
}

func isRetryableClosedStream(err error) bool {
	return err != nil && errors.Is(err, driver.ErrBadConn) && strings.Contains(err.Error(), "stream is closed")
}

func (c *tursoHTTPConn) checkReady() error {
	if c.closed || c.inner == nil {
		return sql.ErrConnDone
	}
	if c.invalid {
		return driver.ErrBadConn
	}
	return nil
}

func (c *tursoHTTPConn) IsValid() bool {
	return !c.closed && !c.inTx && !c.invalid
}

func (c *tursoHTTPConn) ResetSession(_ context.Context) error {
	if !c.IsValid() {
		return driver.ErrBadConn
	}
	c.fkDisabled = false
	c.fkAppliedOnInner = false
	return c.reopenInner()
}

func (c *tursoHTTPConn) Close() error {
	c.closed = true
	c.inTx = false
	c.fkDisabled = false
	c.fkAppliedOnInner = false
	if c.inner == nil {
		return nil
	}
	err := c.inner.Close()
	c.inner = nil
	return err
}

func (c *tursoHTTPConn) CheckNamedValue(nv *driver.NamedValue) error {
	if checker, ok := c.inner.(driver.NamedValueChecker); ok {
		return checker.CheckNamedValue(nv)
	}
	return driver.ErrSkip
}

func (c *tursoHTTPConn) Ping(ctx context.Context) error {
	_, err := c.execOnInner(ctx, "SELECT 1", nil)
	return RedactAuthTokenInError(err)
}

func (c *tursoHTTPConn) execDirectNoRetry(ctx context.Context, query string, args []driver.NamedValue) (driver.Result, error) {
	if err := c.checkReady(); err != nil {
		return nil, err
	}
	execer, ok := c.inner.(driver.ExecerContext)
	if !ok {
		return nil, driver.ErrSkip
	}
	return execer.ExecContext(ctx, query, args)
}

func (c *tursoHTTPConn) execOnInner(ctx context.Context, query string, args []driver.NamedValue) (driver.Result, error) {
	res, err := c.execDirectNoRetry(ctx, query, args)
	if !c.inTx && isRetryableClosedStream(err) {
		if rerr := c.reopenInner(); rerr != nil {
			return nil, rerr
		}
		return c.execDirectNoRetry(ctx, query, args)
	}
	return res, err
}

func (c *tursoHTTPConn) execWithFKDisabled(ctx context.Context, query string, args []driver.NamedValue) (driver.Result, error) {
	if c.fkAppliedOnInner {
		res, err := c.execDirectNoRetry(ctx, query, args)
		if err == nil || !isRetryableClosedStream(err) {
			return res, err
		}
	}
	if err := c.reopenInner(); err != nil {
		return nil, err
	}
	res, err := c.execDirectNoRetry(ctx, "PRAGMA foreign_keys = OFF; "+query, args)
	if err == nil {
		c.fkAppliedOnInner = true
	}
	return res, err
}

func (c *tursoHTTPConn) ExecContext(ctx context.Context, query string, args []driver.NamedValue) (driver.Result, error) {
	if !c.inTx && len(args) == 0 {
		if isToggle, enable := parseSinglePragmaForeignKeysToggle(query); isToggle {
			res, err := c.execOnInner(ctx, query, nil)
			if err == nil {
				c.fkDisabled = !enable
				c.fkAppliedOnInner = !enable
			}
			return res, err
		}
	}
	if !c.inTx && c.fkDisabled {
		return c.execWithFKDisabled(ctx, query, args)
	}
	return c.execOnInner(ctx, query, args)
}

func (c *tursoHTTPConn) queryDirectNoRetry(ctx context.Context, query string, args []driver.NamedValue) (driver.Rows, error) {
	if err := c.checkReady(); err != nil {
		return nil, err
	}
	queryer, ok := c.inner.(driver.QueryerContext)
	if !ok {
		return nil, driver.ErrSkip
	}
	return queryer.QueryContext(ctx, query, args)
}

func (c *tursoHTTPConn) queryOnInner(ctx context.Context, query string, args []driver.NamedValue) (driver.Rows, error) {
	rows, err := c.queryDirectNoRetry(ctx, query, args)
	if !c.inTx && isRetryableClosedStream(err) {
		if rerr := c.reopenInner(); rerr != nil {
			return nil, rerr
		}
		return c.queryDirectNoRetry(ctx, query, args)
	}
	return rows, err
}

func (c *tursoHTTPConn) queryPragmaFKWhileDisabled(ctx context.Context, query string) (driver.Rows, error) {
	if c.fkAppliedOnInner {
		rows, err := c.queryDirectNoRetry(ctx, query, nil)
		if err == nil || !isRetryableClosedStream(err) {
			return rows, err
		}
		if rerr := c.reopenInner(); rerr != nil {
			return nil, rerr
		}
	}
	return c.queryOnInner(ctx, "SELECT 0 AS foreign_keys", nil)
}

func (c *tursoHTTPConn) QueryContext(ctx context.Context, query string, args []driver.NamedValue) (driver.Rows, error) {
	if !c.inTx && c.fkDisabled && len(args) == 0 && isSinglePragmaForeignKeysRead(query) {
		return c.queryPragmaFKWhileDisabled(ctx, query)
	}
	return c.queryOnInner(ctx, query, args)
}

func (c *tursoHTTPConn) prepareOnInner(ctx context.Context, query string) (driver.Stmt, error) {
	if err := c.checkReady(); err != nil {
		return nil, err
	}
	prep, ok := c.inner.(driver.ConnPrepareContext)
	if !ok {
		return c.inner.Prepare(query)
	}
	stmt, err := prep.PrepareContext(ctx, query)
	if !c.inTx && isRetryableClosedStream(err) {
		if rerr := c.reopenInner(); rerr != nil {
			return nil, rerr
		}
		return c.inner.(driver.ConnPrepareContext).PrepareContext(ctx, query)
	}
	return stmt, err
}

func (c *tursoHTTPConn) Prepare(query string) (driver.Stmt, error) {
	return c.PrepareContext(context.Background(), query)
}

func (c *tursoHTTPConn) PrepareContext(ctx context.Context, query string) (driver.Stmt, error) {
	stmt, err := c.prepareOnInner(ctx, query)
	if err != nil {
		return nil, err
	}
	numInput := stmt.NumInput()
	_ = stmt.Close()
	return &tursoHTTPStmt{conn: c, numInput: numInput, query: query}, nil
}

func (c *tursoHTTPConn) beginOnInner(ctx context.Context, opts driver.TxOptions) (driver.Tx, error) {
	if err := c.checkReady(); err != nil {
		return nil, err
	}
	beginner, ok := c.inner.(driver.ConnBeginTx)
	if !ok {
		return nil, driver.ErrSkip
	}
	tx, err := beginner.BeginTx(ctx, opts)
	if isRetryableClosedStream(err) {
		if rerr := c.reopenInner(); rerr != nil {
			return nil, rerr
		}
		return c.inner.(driver.ConnBeginTx).BeginTx(ctx, opts)
	}
	return tx, err
}

func (c *tursoHTTPConn) Begin() (driver.Tx, error) {
	return c.BeginTx(context.Background(), driver.TxOptions{})
}

func (c *tursoHTTPConn) BeginTx(ctx context.Context, opts driver.TxOptions) (driver.Tx, error) {
	if err := c.checkReady(); err != nil {
		return nil, err
	}
	if c.inTx {
		return nil, errors.New("turso: transaction already active on connection")
	}
	if opts.ReadOnly {
		return nil, errors.New("read only transactions are not supported")
	}
	if opts.Isolation != driver.IsolationLevel(sql.LevelDefault) {
		return nil, errors.New("unsupported transaction isolation level")
	}
	if c.fkDisabled {
		if _, err := c.execOnInner(ctx, "PRAGMA foreign_keys = OFF; BEGIN", nil); err != nil {
			return nil, err
		}
		c.fkAppliedOnInner = true
		c.inTx = true
		return &tursoHTTPTx{conn: c}, nil
	}
	tx, err := c.beginOnInner(ctx, opts)
	if err != nil {
		return nil, err
	}
	c.inTx = true
	return &tursoHTTPTx{conn: c, innerTx: tx}, nil
}

type tursoHTTPStmt struct {
	conn     *tursoHTTPConn
	numInput int
	query    string
}

func (s *tursoHTTPStmt) Close() error  { return nil }
func (s *tursoHTTPStmt) NumInput() int { return s.numInput }

func (s *tursoHTTPStmt) Exec(args []driver.Value) (driver.Result, error) {
	return s.ExecContext(context.Background(), valuesToNamed(args))
}

func (s *tursoHTTPStmt) Query(args []driver.Value) (driver.Rows, error) {
	return s.QueryContext(context.Background(), valuesToNamed(args))
}

func (s *tursoHTTPStmt) ExecContext(ctx context.Context, args []driver.NamedValue) (driver.Result, error) {
	return s.conn.ExecContext(ctx, s.query, args)
}

func (s *tursoHTTPStmt) QueryContext(ctx context.Context, args []driver.NamedValue) (driver.Rows, error) {
	return s.conn.QueryContext(ctx, s.query, args)
}

func valuesToNamed(args []driver.Value) []driver.NamedValue {
	if len(args) == 0 {
		return nil
	}
	out := make([]driver.NamedValue, len(args))
	for i, v := range args {
		out[i] = driver.NamedValue{Ordinal: i + 1, Value: v}
	}
	return out
}

type tursoHTTPTx struct {
	conn    *tursoHTTPConn
	innerTx driver.Tx
	done    bool
}

func (t *tursoHTTPTx) Commit() error {
	return t.finish(true)
}

func (t *tursoHTTPTx) Rollback() error {
	return t.finish(false)
}

func (t *tursoHTTPTx) finish(commit bool) error {
	if t.done {
		return sql.ErrTxDone
	}
	t.done = true
	t.conn.inTx = false

	var err error
	if t.innerTx != nil {
		if commit {
			err = t.innerTx.Commit()
		} else {
			err = t.innerTx.Rollback()
		}
	} else {
		stmt := "ROLLBACK"
		if commit {
			stmt = "COMMIT"
		}
		_, err = t.conn.execDirectNoRetry(context.Background(), stmt, nil)
	}
	if err != nil {
		t.conn.invalid = true
	}
	return err
}

func stripSingleTrailingSemicolon(query string) (string, bool) {
	s := strings.TrimSpace(query)
	s = strings.TrimSuffix(s, ";")
	s = strings.TrimSpace(s)
	if strings.Contains(s, ";") {
		return "", false
	}
	return s, true
}

func normalizeSQLWords(s string) string {
	return strings.Join(strings.Fields(strings.ToLower(s)), " ")
}

func parseSinglePragmaForeignKeysToggle(query string) (isToggle bool, enable bool) {
	s, ok := stripSingleTrailingSemicolon(query)
	if !ok {
		return false, false
	}
	lhs, rhs, hasEq := strings.Cut(s, "=")
	if !hasEq || normalizeSQLWords(lhs) != "pragma foreign_keys" {
		return false, false
	}
	switch strings.ToLower(strings.TrimSpace(rhs)) {
	case "0", "off", "false", "no":
		return true, false
	case "1", "on", "true", "yes":
		return true, true
	default:
		return false, false
	}
}

func isSinglePragmaForeignKeysRead(query string) bool {
	s, ok := stripSingleTrailingSemicolon(query)
	if !ok || strings.Contains(s, "=") {
		return false
	}
	return normalizeSQLWords(s) == "pragma foreign_keys"
}
