package db

import (
	"database/sql"
	"fmt"
	"strings"
)

type singleCascadeFKSpec struct {
	table       string
	fromCol     string
	parentTable string
	baselineSQL string
}

// v37SingleCascadeFKSpecs orders parent/session tables topologically so a
// rebuild of features or tasks runs before repairing its child tables
// (ensureTaskHistoryV37 and work_sessions).
var v37SingleCascadeFKSpecs = []singleCascadeFKSpec{
	{table: "features", fromCol: "epic_id", parentTable: "epics", baselineSQL: baselineFeaturesTableSQL},
	{table: "tasks", fromCol: "feature_id", parentTable: "features", baselineSQL: baselineTasksTableSQL},
	{table: "work_sessions", fromCol: "task_id", parentTable: "tasks", baselineSQL: baselineWorkSessionsTableSQL},
}

func ensureParentAndSessionFKsV37Tx(tx *sql.Tx) error {
	for _, spec := range v37SingleCascadeFKSpecs {
		needsRebuild, err := singleCascadeFKNeedsRebuild(tx, spec)
		if err != nil {
			return err
		}
		if !needsRebuild {
			continue
		}
		if err := rebuildBaselineTableSwapV37Tx(tx, spec.table, spec.baselineSQL); err != nil {
			return fmt.Errorf("rebuild %s for v37 fk repair: %w", spec.table, err)
		}
	}
	return nil
}

func isValidSingleCascadeFK(from, tbl, onDelete string, to sql.NullString, wantCol, wantParent string) bool {
	return strings.EqualFold(from, wantCol) &&
		strings.EqualFold(tbl, wantParent) &&
		(!to.Valid || strings.EqualFold(to.String, "id")) &&
		strings.EqualFold(onDelete, "CASCADE")
}

func singleCascadeFKNeedsRebuild(exec sqlExecutor, spec singleCascadeFKSpec) (bool, error) {
	createSQL, err := readTableCreateSQL(exec, spec.table)
	if err != nil {
		return false, fmt.Errorf("read %s schema: %w", spec.table, err)
	}
	if createSQL == "" {
		return false, nil
	}
	if strings.Contains(strings.ToLower(createSQL), "_old") {
		return true, nil
	}
	lit := `'` + strings.ReplaceAll(spec.table, `'`, `''`) + `'`
	rows, err := exec.Query(`PRAGMA foreign_key_list(` + lit + `)`)
	if err != nil {
		return false, fmt.Errorf("inspect %s foreign keys: %w", spec.table, err)
	}
	defer func() { _ = rows.Close() }()

	validFK, hasAnyFK, hasStaleOld, err := scanSingleCascadeFKRows(rows, spec)
	if err != nil {
		return false, fmt.Errorf("scan %s foreign keys: %w", spec.table, err)
	}
	// Preserve FK-less legacy tables that may contain orphan rows (e.g. partial v5 fixtures);
	// rebuild whenever a stale *_old target exists or an existing FK lacks CASCADE/target match.
	return hasStaleOld || (hasAnyFK && !validFK), nil
}

func scanSingleCascadeFKRows(rows *sql.Rows, spec singleCascadeFKSpec) (bool, bool, bool, error) {
	validFK := false
	hasAnyFK := false
	hasStaleOld := false
	for rows.Next() {
		hasAnyFK = true
		var id, seq int
		var tbl, from, onUpdate, onDelete, match string
		var to sql.NullString
		if err := rows.Scan(&id, &seq, &tbl, &from, &to, &onUpdate, &onDelete, &match); err != nil {
			return false, false, false, err
		}
		if strings.HasSuffix(strings.ToLower(tbl), "_old") {
			hasStaleOld = true
		}
		if isValidSingleCascadeFK(from, tbl, onDelete, to, spec.fromCol, spec.parentTable) {
			validFK = true
		}
	}
	return validFK, hasAnyFK, hasStaleOld, rows.Err()
}

func withStashedReferencingTriggersTx(tx *sql.Tx, table string, fn func() error) error {
	rows, err := tx.Query(
		`SELECT name, sql FROM sqlite_master
		 WHERE type = 'trigger' AND COALESCE(sql, '') != ''
		   AND (LOWER(tbl_name) = LOWER(?) OR LOWER(sql) LIKE '%' || LOWER(?) || '%')
		 ORDER BY rowid ASC`,
		table, table,
	)
	if err != nil {
		return fmt.Errorf("list triggers referencing %s: %w", table, err)
	}
	defer func() { _ = rows.Close() }()

	var triggers []stashedSQLObject
	for rows.Next() {
		var trig stashedSQLObject
		if err := rows.Scan(&trig.name, &trig.sql); err != nil {
			return fmt.Errorf("scan trigger referencing %s: %w", table, err)
		}
		triggers = append(triggers, trig)
	}
	if err := rows.Err(); err != nil {
		return fmt.Errorf("iterate triggers referencing %s: %w", table, err)
	}
	for i := len(triggers) - 1; i >= 0; i-- {
		if _, err := tx.Exec("DROP TRIGGER IF EXISTS " + quoteSQLiteIdent(triggers[i].name)); err != nil {
			return fmt.Errorf("drop trigger %s: %w", triggers[i].name, err)
		}
	}
	if err := fn(); err != nil {
		return err
	}
	return restoreStashedTriggersTx(tx, triggers)
}

func rebuildBaselineTableSwapV37Tx(tx *sql.Tx, table, baselineSQL string) error {
	newTable := table + "_new"
	newCreateSQL := strings.Replace(baselineSQL, "CREATE TABLE IF NOT EXISTS "+table, "CREATE TABLE "+newTable, 1)
	if newCreateSQL == baselineSQL {
		return fmt.Errorf("rewrite baseline DDL for %s", table)
	}
	return withStashedViewsTx(tx, func() error {
		return withStashedReferencingTriggersTx(tx, table, func() error {
			return withPreservedSequenceTx(tx, table, func() error {
				// Drop table before rename so SQLite never rewrites child FK targets to *_old.
				if err := execStatements(tx, []namedSQL{
					{"drop stale " + newTable, "DROP TABLE IF EXISTS " + newTable},
					{"create " + newTable, newCreateSQL},
				}); err != nil {
					return err
				}
				copySQL, err := buildIntersectingCopySQL(tx, table, newTable)
				if err != nil {
					return err
				}
				return execStatements(tx, []namedSQL{
					{"copy " + table + " rows", copySQL},
					{"drop old " + table, "DROP TABLE " + table},
					{"rename " + newTable, "ALTER TABLE " + newTable + " RENAME TO " + table},
				})
			})
		})
	})
}
