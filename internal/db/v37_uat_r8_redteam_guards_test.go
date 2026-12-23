package db

import (
	"database/sql"
	"fmt"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func runR8GeneratedColWithViewCheck(t *testing.T, open func(*testing.T) *sql.DB, fast bool) {
	t.Helper()
	d := open(t)
	seedPopulatedV36Fixture(t, d)
	_, err := d.Exec(`ALTER TABLE change_cards ADD COLUMN local_title TEXT GENERATED ALWAYS AS (title || ' local') VIRTUAL`)
	require.NoError(t, err)
	_, err = d.Exec(`CREATE VIEW local_change_titles AS SELECT id, local_title FROM change_cards`)
	require.NoError(t, err)
	var before int
	require.NoError(t, d.QueryRow(`SELECT COUNT(*) FROM local_change_titles WHERE local_title IS NOT NULL`).Scan(&before))
	require.Positive(t, before)

	if fast {
		_, err = ApplySchemaIfNeeded(d)
	} else {
		err = ApplySchemaAndMigrations(d)
	}
	require.Error(t, err, "upgrade must fail closed on unknown custom generated columns")
	assert.Contains(t, err.Error(), "local_title")

	var ver, colCount, after int
	require.NoError(t, d.QueryRow(`SELECT MAX(version) FROM schema_version`).Scan(&ver))
	require.NoError(t, d.QueryRow(`SELECT COUNT(*) FROM pragma_table_xinfo('change_cards') WHERE name='local_title'`).Scan(&colCount))
	require.NoError(t, d.QueryRow(`SELECT COUNT(local_title) FROM local_change_titles`).Scan(&after))
	assert.Equal(t, 36, ver)
	assert.Equal(t, 1, colCount)
	assert.Equal(t, before, after)
}

func runR8GeneratedColSweepCheck(t *testing.T, open func(*testing.T) *sql.DB, phase string) {
	t.Helper()
	d := open(t)
	require.NoError(t, ApplySchemaAndMigrations(d))
	if strings.HasPrefix(phase, "upgrade") {
		_, err := d.Exec(`UPDATE schema_version SET version = 36`)
		require.NoError(t, err)
	} else {
		_, err := d.Exec(`DROP VIEW viewer_task_relationships`)
		require.NoError(t, err)
	}
	var tables []string
	for _, s := range baselineTableStatements() {
		tbl := strings.TrimPrefix(s.name, "table ")
		if tbl == "entity_search_fts" {
			continue
		}
		tables = append(tables, tbl)
		_, err := d.Exec(`ALTER TABLE ` + quoteSQLiteIdent(tbl) + ` ADD COLUMN local_probe INTEGER GENERATED ALWAYS AS (1) VIRTUAL`)
		require.NoError(t, err, tbl)
	}
	var err error
	if strings.HasSuffix(phase, "checked") {
		_, err = ApplySchemaIfNeeded(d)
	} else {
		err = ApplySchemaAndMigrations(d)
	}
	require.Error(t, err, "must fail closed on unsupported custom generated columns")
	for _, tbl := range tables {
		var found int
		require.NoError(t, d.QueryRow(`SELECT COUNT(*) FROM pragma_table_xinfo('`+tbl+`') WHERE name='local_probe'`).Scan(&found), tbl)
		assert.Equal(t, 1, found, "generated column lost on %s", tbl)
	}
}

func runR8GeneratedColumnsMatrix(t *testing.T, open func(*testing.T) *sql.DB) {
	t.Helper()
	for _, fast := range []bool{false, true} {
		t.Run(fmt.Sprintf("unknown_generated_col_with_view/checked_%t", fast), func(t *testing.T) {
			runR8GeneratedColWithViewCheck(t, open, fast)
		})
	}
	for _, phase := range []string{"upgrade_full", "upgrade_checked", "warm_repair_full", "warm_repair_checked"} {
		t.Run("generated_col_sweep/"+phase, func(t *testing.T) {
			runR8GeneratedColSweepCheck(t, open, phase)
		})
	}
}

func TestUATGuard_R8_GeneratedColumnsFailClosed(t *testing.T) {
	runR8GeneratedColumnsMatrix(t, openRawTempSQLite)
}

func runR8RenamedTableSweep(t *testing.T, open func(*testing.T) *sql.DB) {
	t.Helper()
	for _, s := range baselineTableStatements() {
		tbl := strings.TrimPrefix(s.name, "table ")
		if tbl == "entity_search_fts" || tbl == "schema_version" {
			continue
		}
		t.Run(tbl, func(t *testing.T) {
			d := open(t)
			seedPopulatedV36Fixture(t, d)
			require.NoError(t, ApplySchemaAndMigrations(d))
			q := quoteSQLiteIdent(tbl)
			hidden := quoteSQLiteIdent("local_saved_" + tbl)
			var before int
			require.NoError(t, d.QueryRow(`SELECT COUNT(*) FROM `+q).Scan(&before))
			_, err := d.Exec(`ALTER TABLE ` + q + ` RENAME TO ` + hidden)
			require.NoError(t, err)

			applied, repairErr := ApplySchemaIfNeeded(d)
			exists, exErr := tableExists(d, tbl)
			require.NoError(t, exErr)
			if repairErr == nil {
				assert.False(t, applied, "must not apply repair when %s was renamed", tbl)
				assert.False(t, exists, "must not fabricate empty %s hiding %d prior rows", tbl, before)
			}
			var saved int
			require.NoError(t, d.QueryRow(`SELECT COUNT(*) FROM `+hidden).Scan(&saved))
			assert.Equal(t, before, saved)
		})
	}
}

func runR8CorruptedColumnAndRepairMatrix(t *testing.T, open func(*testing.T) *sql.DB) {
	t.Helper()
	t.Run("corrupted_column_rename_skips_warm_rebuild", func(t *testing.T) {
		d := open(t)
		require.NoError(t, ApplySchemaAndMigrations(d))
		_, err := d.Exec(`ALTER TABLE documents RENAME COLUMN title TO unavailable_title`)
		require.NoError(t, err)
		applied, err := ApplySchemaIfNeeded(d)
		require.NoError(t, err)
		assert.False(t, applied)
		require.NoError(t, ApplySchemaAndMigrations(d))
		hasCol, colErr := columnExists(d, "documents", "unavailable_title")
		require.NoError(t, colErr)
		assert.True(t, hasCol)
	})
	for _, tbl := range []string{"features", "entity_claims"} {
		t.Run("dropped_nonrepair_"+tbl+"_during_repair_fails_closed", func(t *testing.T) {
			d := open(t)
			require.NoError(t, ApplySchemaAndMigrations(d))
			_, err := d.Exec(`PRAGMA foreign_keys = OFF`)
			require.NoError(t, err)
			_, err = d.Exec(`DROP TABLE ` + quoteSQLiteIdent(tbl))
			require.NoError(t, err)
			_, err = d.Exec(`DROP VIEW viewer_task_relationships`)
			require.NoError(t, err)
			_, err = d.Exec(`PRAGMA foreign_keys = ON`)
			require.NoError(t, err)
			_, err = ApplySchemaIfNeeded(d)
			require.Error(t, err)
			assert.Contains(t, err.Error(), "refusing to fabricate empty replacement")
			exists, exErr := tableExists(d, tbl)
			require.NoError(t, exErr)
			assert.False(t, exists)
		})
	}
}

func runR8WarmMissingOrCorruptedMatrix(t *testing.T, open func(*testing.T) *sql.DB) {
	t.Helper()
	t.Run("renamed_table_sweep", func(t *testing.T) { runR8RenamedTableSweep(t, open) })
	runR8CorruptedColumnAndRepairMatrix(t, open)
}

func TestUATGuard_R8_WarmMissingOrCorruptedTables(t *testing.T) {
	runR8WarmMissingOrCorruptedMatrix(t, openRawTempSQLite)
}
