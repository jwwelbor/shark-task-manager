package db

import (
	"context"
	"database/sql"
	"database/sql/driver"
	"fmt"
	"strings"
)

// tableRebuildSpec describes a SQLite table recreation migration.
// All identifiers must be compile-time literals.
type tableRebuildSpec struct {
	table              string
	oldTable           string
	createSQL          string
	copySQL            string
	dynamicCopy        bool
	allowedDroppedCols []string
	indexes            []string
	dropTriggerSQL     string
	createTriggerSQL   string
}

// MigrateAddExecutionOrder adds execution_order column to features and tasks tables.
func MigrateAddExecutionOrder(db *sql.DB) error {
	tx, err := db.Begin()
	if err != nil {
		return fmt.Errorf("failed to begin transaction: %w", err)
	}
	defer func() {
		_ = tx.Rollback() // No-op after commit; ensures cleanup on error.
	}()

	if _, err := tx.Exec(`ALTER TABLE features ADD COLUMN execution_order INTEGER NULL;`); err != nil {
		return fmt.Errorf("failed to add execution_order to features: %w", err)
	}
	if _, err := tx.Exec(`ALTER TABLE tasks ADD COLUMN execution_order INTEGER NULL;`); err != nil {
		return fmt.Errorf("failed to add execution_order to tasks: %w", err)
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("failed to commit transaction: %w", err)
	}
	return nil
}

// MigrateRemoveAgentTypeConstraint removes the CHECK constraint on agent_type.
// This allows any string value for agent_type instead of limiting to predefined types.
func MigrateRemoveAgentTypeConstraint(db *sql.DB) error {
	return withDisabledFKTx(db, false, func(tx *sql.Tx) error {
		spec, err := statusConstraintTasksRebuildSpecForTx(tx)
		if err != nil {
			return err
		}
		return rebuildTableInTx(tx, spec)
	})
}

const tasksUpdatedAtTriggerSQL = `
CREATE TRIGGER IF NOT EXISTS tasks_updated_at
AFTER UPDATE ON tasks
FOR EACH ROW
BEGIN
    UPDATE tasks SET updated_at = CURRENT_TIMESTAMP WHERE id = NEW.id;
END;`

func withDisabledFKTx(db *sql.DB, strictRestore bool, fn func(tx *sql.Tx) error) error {
	ctx := context.Background()
	conn, err := db.Conn(ctx)
	if err != nil {
		return fmt.Errorf("failed to acquire connection for FK-disabled migration: %w", err)
	}
	defer func() {
		_ = conn.Close() // best-effort return of pinned connection to pool
	}()

	if _, err := conn.ExecContext(ctx, "PRAGMA foreign_keys = OFF;"); err != nil {
		return fmt.Errorf("failed to disable foreign keys: %w", err)
	}
	fkRestored := false
	defer func() {
		if !fkRestored {
			restoreForeignKeysOrEvict(ctx, conn)
		}
	}()

	tx, err := conn.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("failed to begin transaction: %w", err)
	}
	defer func() {
		_ = tx.Rollback() // No-op after commit; ensures cleanup on error.
	}()

	if err := fn(tx); err != nil {
		return err
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("failed to commit transaction: %w", err)
	}
	if strictRestore {
		fkRestored = true
		if _, err := conn.ExecContext(ctx, "PRAGMA foreign_keys = ON"); err != nil {
			// Evict directly so the pool never reuses FK=OFF without retrying the failing PRAGMA.
			_ = conn.Raw(func(_ any) error { return driver.ErrBadConn })
			return fmt.Errorf("failed to re-enable foreign keys: %w", err)
		}
	}
	return nil
}

func rebuildTableInTx(tx *sql.Tx, spec tableRebuildSpec) error {
	return withStashedViewsTx(tx, func() error {
		if err := rebuildTableWithoutDrop(tx, spec); err != nil {
			return err
		}
		if _, err := tx.Exec(fmt.Sprintf(`DROP TABLE %s;`, spec.oldTable)); err != nil {
			return fmt.Errorf("failed to drop old %s table: %w", spec.table, err)
		}
		return nil
	})
}

func rebuildTableWithoutDrop(tx *sql.Tx, spec tableRebuildSpec) error {
	prevSeq, hadSeq, err := readSqliteSequenceTx(tx, spec.table)
	if err != nil {
		return err
	}
	if _, err := tx.Exec(fmt.Sprintf(`ALTER TABLE %s RENAME TO %s;`, spec.table, spec.oldTable)); err != nil {
		return fmt.Errorf("failed to rename %s table: %w", spec.table, err)
	}
	if _, err := tx.Exec(spec.createSQL); err != nil {
		return fmt.Errorf("failed to create new %s table: %w", spec.table, err)
	}
	copySQL, err := resolveTableCopySQL(tx, spec)
	if err != nil {
		return err
	}
	if _, err := tx.Exec(copySQL); err != nil {
		return fmt.Errorf("failed to copy %s data: %w", spec.table, err)
	}
	if hadSeq {
		if err := restoreSqliteSequenceTx(tx, spec.table, prevSeq); err != nil {
			return err
		}
	}
	for _, idx := range spec.indexes {
		if _, err := tx.Exec(idx); err != nil {
			return fmt.Errorf("failed to create index: %w", err)
		}
	}
	return recreateTrigger(tx, spec.dropTriggerSQL, spec.createTriggerSQL)
}

func resolveTableCopySQL(tx *sql.Tx, spec tableRebuildSpec) (string, error) {
	if !spec.dynamicCopy && spec.copySQL != "" {
		return spec.copySQL, nil
	}
	if err := verifyNoUnexpectedColumnLoss(tx, spec.oldTable, spec.table, spec.allowedDroppedCols); err != nil {
		return "", err
	}
	return buildIntersectingCopySQL(tx, spec.oldTable, spec.table)
}

func verifyNoUnexpectedColumnLoss(exec sqlExecutor, srcTable, dstTable string, allowedDropped []string) error {
	srcCols, err := readTableAllColumnNames(exec, srcTable)
	if err != nil {
		return err
	}
	dstCols, err := readTableAllColumnNames(exec, dstTable)
	if err != nil {
		return err
	}
	present := make(map[string]bool, len(dstCols)+len(allowedDropped))
	for _, c := range dstCols {
		present[strings.ToLower(c)] = true
	}
	for _, c := range allowedDropped {
		present[strings.ToLower(c)] = true
	}
	var lost []string
	for _, c := range srcCols {
		if !present[strings.ToLower(c)] {
			lost = append(lost, c)
		}
	}
	if len(lost) > 0 {
		return fmt.Errorf("rebuild %s would drop column(s): %s", dstTable, strings.Join(lost, ", "))
	}
	return nil
}

// readTableAllColumnNames returns regular, virtual generated, and stored
// generated column names (pragma_table_xinfo with hidden != 1) so column-loss
// checks never silently drop custom GENERATED ALWAYS columns.
func readTableAllColumnNames(exec sqlExecutor, table string) ([]string, error) {
	// Use a single-quoted SQL string literal for libSQL/sqld (DQS_DML off).
	lit := `'` + strings.ReplaceAll(table, `'`, `''`) + `'`
	rows, err := exec.Query(`SELECT name FROM pragma_table_xinfo(` + lit + `) WHERE hidden != 1 ORDER BY cid ASC`)
	if err != nil {
		return nil, fmt.Errorf("read all columns for %s: %w", table, err)
	}
	defer func() { _ = rows.Close() }()

	var cols []string
	for rows.Next() {
		var name string
		if err := rows.Scan(&name); err != nil {
			return nil, fmt.Errorf("scan column for %s: %w", table, err)
		}
		cols = append(cols, name)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate columns for %s: %w", table, err)
	}
	return cols, nil
}

func readTableColumnNames(exec sqlExecutor, table string) ([]string, error) {
	// Use a single-quoted SQL string literal for libSQL/sqld (DQS_DML off).
	lit := `'` + strings.ReplaceAll(table, `'`, `''`) + `'`
	rows, err := exec.Query(`SELECT name FROM pragma_table_info(` + lit + `) ORDER BY cid ASC`)
	if err != nil {
		return nil, fmt.Errorf("read columns for %s: %w", table, err)
	}
	defer func() { _ = rows.Close() }()

	var cols []string
	for rows.Next() {
		var name string
		if err := rows.Scan(&name); err != nil {
			return nil, fmt.Errorf("scan column for %s: %w", table, err)
		}
		cols = append(cols, name)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate columns for %s: %w", table, err)
	}
	return cols, nil
}

func buildIntersectingCopySQL(exec sqlExecutor, srcTable, dstTable string) (string, error) {
	srcCols, err := readTableColumnNames(exec, srcTable)
	if err != nil {
		return "", err
	}
	dstCols, err := readTableColumnNames(exec, dstTable)
	if err != nil {
		return "", err
	}
	present := make(map[string]bool, len(srcCols))
	for _, c := range srcCols {
		present[strings.ToLower(c)] = true
	}
	var common []string
	for _, c := range dstCols {
		if present[strings.ToLower(c)] {
			common = append(common, quoteSQLiteIdent(c))
		}
	}
	if len(common) == 0 {
		return "", fmt.Errorf("no common columns found between %s and %s", srcTable, dstTable)
	}
	colList := strings.Join(common, ", ")
	return fmt.Sprintf("INSERT INTO %s (%s) SELECT %s FROM %s", quoteSQLiteIdent(dstTable), colList, colList, quoteSQLiteIdent(srcTable)), nil
}

func recreateTrigger(tx *sql.Tx, dropSQL, createSQL string) error {
	if dropSQL != "" {
		_, _ = tx.Exec(dropSQL) // Trigger may not exist on older schemas.
	}
	if createSQL == "" {
		return nil
	}
	if _, err := tx.Exec(createSQL); err != nil {
		return fmt.Errorf("failed to create trigger: %w", err)
	}
	return nil
}

func tableHasSQLSubstring(exec sqlExecutor, table, needle string) (bool, error) {
	createSQL, err := readTableCreateSQL(exec, table)
	if err != nil {
		return false, err
	}
	return strings.Contains(createSQL, needle), nil
}

func rebuildTableWithGuardTx(
	tx *sql.Tx,
	needle string,
	requireTable bool,
	spec tableRebuildSpec,
) error {
	createSQL, err := readTableCreateSQL(tx, spec.table)
	if err != nil {
		return fmt.Errorf("failed to get %s schema: %w", spec.table, err)
	}
	if createSQL == "" {
		if requireTable {
			return fmt.Errorf("failed to get %s schema: %w", spec.table, sql.ErrNoRows)
		}
		return nil
	}
	if !strings.Contains(createSQL, needle) {
		return nil
	}
	return rebuildTableInTx(tx, spec)
}
