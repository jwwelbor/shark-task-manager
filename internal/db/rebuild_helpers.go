package db

import (
	"database/sql"
	"errors"
	"fmt"
	"strings"
)

type stashedSQLObject struct {
	name string
	sql  string
}

func sqliteObjectExists(exec sqlExecutor, objType, name string) (bool, error) {
	var count int
	err := exec.QueryRow(
		`SELECT COUNT(*) FROM sqlite_master WHERE type = ? AND LOWER(name) = LOWER(?)`,
		objType,
		name,
	).Scan(&count)
	if err != nil {
		return false, fmt.Errorf("check %s %s existence: %w", objType, name, err)
	}
	return count > 0, nil
}

func readAllViewsTx(tx *sql.Tx) ([]stashedSQLObject, error) {
	rows, err := tx.Query(`SELECT name, sql FROM sqlite_master WHERE type = 'view' AND COALESCE(sql, '') != '' ORDER BY rowid ASC`)
	if err != nil {
		return nil, fmt.Errorf("list views for stash: %w", err)
	}
	defer func() { _ = rows.Close() }()

	var views []stashedSQLObject
	for rows.Next() {
		var v stashedSQLObject
		if err := rows.Scan(&v.name, &v.sql); err != nil {
			return nil, fmt.Errorf("scan view for stash: %w", err)
		}
		views = append(views, v)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate views for stash: %w", err)
	}
	return views, nil
}

func readViewTriggersTx(tx *sql.Tx, viewSet map[string]bool) ([]stashedSQLObject, error) {
	rows, err := tx.Query(`SELECT name, tbl_name, sql FROM sqlite_master WHERE type = 'trigger' AND COALESCE(sql, '') != '' ORDER BY rowid ASC`)
	if err != nil {
		return nil, fmt.Errorf("list view triggers for stash: %w", err)
	}
	defer func() { _ = rows.Close() }()

	var triggers []stashedSQLObject
	for rows.Next() {
		var name, tblName, ddl string
		if err := rows.Scan(&name, &tblName, &ddl); err != nil {
			return nil, fmt.Errorf("scan view trigger for stash: %w", err)
		}
		if viewSet[strings.ToLower(tblName)] {
			triggers = append(triggers, stashedSQLObject{name: name, sql: ddl})
		}
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate view triggers for stash: %w", err)
	}
	return triggers, nil
}

func dropStashedObjectsTx(tx *sql.Tx, triggers, views []stashedSQLObject) error {
	for i := len(triggers) - 1; i >= 0; i-- {
		if _, err := tx.Exec("DROP TRIGGER IF EXISTS " + quoteSQLiteIdent(triggers[i].name)); err != nil {
			return fmt.Errorf("drop view trigger %s: %w", triggers[i].name, err)
		}
	}
	for i := len(views) - 1; i >= 0; i-- {
		if _, err := tx.Exec("DROP VIEW IF EXISTS " + quoteSQLiteIdent(views[i].name)); err != nil {
			return fmt.Errorf("drop view %s: %w", views[i].name, err)
		}
	}
	return nil
}

func restoreStashedViewsTx(tx *sql.Tx, views []stashedSQLObject) error {
	pending := views
	for len(pending) > 0 {
		var next []stashedSQLObject
		var firstName string
		var lastErr error
		for _, v := range pending {
			exists, err := sqliteObjectExists(tx, "view", v.name)
			if err != nil {
				return err
			}
			if exists {
				continue
			}
			if _, err := tx.Exec(v.sql); err != nil {
				if firstName == "" {
					firstName = v.name
				}
				lastErr = err
				next = append(next, v)
			}
		}
		if len(next) == len(pending) {
			return fmt.Errorf("recreate view %s: %w", firstName, lastErr)
		}
		pending = next
	}
	return nil
}

func restoreStashedTriggersTx(tx *sql.Tx, triggers []stashedSQLObject) error {
	for _, trig := range triggers {
		exists, err := sqliteObjectExists(tx, "trigger", trig.name)
		if err != nil {
			return err
		}
		if exists {
			continue
		}
		if _, err := tx.Exec(trig.sql); err != nil {
			return fmt.Errorf("recreate view trigger %s: %w", trig.name, err)
		}
	}
	return nil
}

// withStashedViewsTx drops every live view (and any INSTEAD OF triggers on
// those views) in reverse creation order before running fn, then restores any
// view/trigger not already recreated by fn using multi-pass dependency
// convergence so arbitrarily nested or out-of-rowid-order view chains survive
// table renames and drops.
func withStashedViewsTx(tx *sql.Tx, fn func() error) error {
	views, err := readAllViewsTx(tx)
	if err != nil {
		return err
	}
	if len(views) == 0 {
		return fn()
	}
	viewSet := make(map[string]bool, len(views))
	for _, v := range views {
		viewSet[strings.ToLower(v.name)] = true
	}
	triggers, err := readViewTriggersTx(tx, viewSet)
	if err != nil {
		return err
	}
	if err := dropStashedObjectsTx(tx, triggers, views); err != nil {
		return err
	}
	if err := fn(); err != nil {
		return err
	}
	if err := restoreStashedViewsTx(tx, views); err != nil {
		return err
	}
	return restoreStashedTriggersTx(tx, triggers)
}

func readSqliteSequenceTx(tx *sql.Tx, table string) (int64, bool, error) {
	exists, err := tableExists(tx, "sqlite_sequence")
	if err != nil || !exists {
		return 0, false, err
	}
	var seq int64
	err = tx.QueryRow(`SELECT seq FROM sqlite_sequence WHERE name = ?`, table).Scan(&seq)
	if errors.Is(err, sql.ErrNoRows) {
		return 0, false, nil
	}
	if err != nil {
		return 0, false, fmt.Errorf("read sqlite_sequence for %s: %w", table, err)
	}
	return seq, true, nil
}

func restoreSqliteSequenceTx(tx *sql.Tx, table string, prevSeq int64) error {
	curSeq, exists, err := readSqliteSequenceTx(tx, table)
	if err != nil {
		return err
	}
	if !exists {
		if _, err := tx.Exec(`INSERT INTO sqlite_sequence (name, seq) VALUES (?, ?)`, table, prevSeq); err != nil {
			return fmt.Errorf("insert sqlite_sequence for %s: %w", table, err)
		}
		return nil
	}
	if curSeq < prevSeq {
		if _, err := tx.Exec(`UPDATE sqlite_sequence SET seq = ? WHERE name = ?`, prevSeq, table); err != nil {
			return fmt.Errorf("update sqlite_sequence for %s: %w", table, err)
		}
	}
	return nil
}

func withPreservedSequenceTx(tx *sql.Tx, table string, fn func() error) error {
	prevSeq, hadSeq, err := readSqliteSequenceTx(tx, table)
	if err != nil {
		return err
	}
	if err := fn(); err != nil {
		return err
	}
	if hadSeq {
		return restoreSqliteSequenceTx(tx, table, prevSeq)
	}
	return nil
}
