package db

import (
	"context"
	"database/sql"
	"errors"
	"path/filepath"
	"strings"
	"testing"

	"github.com/jwwelbor/shark-task-manager/internal/repository/dbconn"
	searchrepo "github.com/jwwelbor/shark-task-manager/internal/repository/search"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func checkFTSRepairRoundTrip(t *testing.T, sqlDB *sql.DB, fast bool, version int) {
	t.Helper()
	require.NoError(t, ApplySchemaAndMigrations(sqlDB))
	_, err := sqlDB.Exec(`INSERT INTO epics (key, title, status, priority) VALUES ('E01', 'uniquesearchtoken', 'active', 'medium')`)
	require.NoError(t, err)
	require.NoError(t, migrateSearchFTS(sqlDB))

	repo := searchrepo.NewSearchRepository(dbconn.NewDB(sqlDB))
	before, err := repo.SearchAll(context.Background(), "uniquesearchtoken", nil)
	require.NoError(t, err)
	require.Len(t, before, 1, "control search must find seeded epic")

	_, err = sqlDB.Exec(`DROP TABLE entity_search_fts`)
	require.NoError(t, err)
	if version < CurrentSchemaVersion {
		_, err = sqlDB.Exec(`UPDATE schema_version SET version = ?`, version)
		require.NoError(t, err)
	}

	if fast {
		applied, aErr := ApplySchemaIfNeeded(sqlDB)
		require.NoError(t, aErr)
		assert.True(t, applied)
	} else {
		require.NoError(t, ApplySchemaAndMigrations(sqlDB))
	}

	after, err := repo.SearchAll(context.Background(), "uniquesearchtoken", nil)
	require.NoError(t, err)
	assert.Len(t, after, 1, "repaired FTS must preserve search result for version=%d fast=%t", version, fast)

	appliedAgain, err := applySchema(sqlDB, true)
	require.NoError(t, err)
	assert.False(t, appliedAgain, "healthy warm reopen must skip repair")

	afterWarm, err := repo.SearchAll(context.Background(), "uniquesearchtoken", nil)
	require.NoError(t, err)
	assert.Len(t, afterWarm, 1, "warm reopen must not duplicate FTS rows")
}

func TestUATGuard_F1_FTSRepairRebuildsSearchIndex(t *testing.T) {
	for _, ver := range []int{36, CurrentSchemaVersion} {
		for _, fast := range []bool{true, false} {
			if fast && ver == CurrentSchemaVersion {
				continue // ApplySchemaIfNeeded does not repair a current database
			}
			name := "current"
			if ver == 36 {
				name = "v36"
			}
			if fast {
				name += "_IfNeeded"
			} else {
				name += "_Always"
			}
			t.Run(name, func(t *testing.T) {
				sqlDB, err := InitImmediateDB(filepath.Join(t.TempDir(), "fts.db"))
				require.NoError(t, err)
				t.Cleanup(func() { _ = sqlDB.Close() })
				checkFTSRepairRoundTrip(t, sqlDB, fast, ver)
			})
		}
	}
}

func TestUATGuard_F2_TransientVersionReadNoReplay(t *testing.T) {
	for _, fast := range []bool{true, false} {
		name := "Always"
		if fast {
			name = "IfNeeded"
		}
		t.Run(name, func(t *testing.T) {
			dbPath := filepath.Join(t.TempDir(), "ver.db")
			seedDB, err := InitImmediateDB(dbPath)
			require.NoError(t, err)
			require.NoError(t, seedDB.Close())

			inject := true
			faultDB, _ := openInterceptedSQLite(t, dbPath, func(q string) error {
				if inject && strings.Contains(q, "SELECT version FROM schema_version") {
					return context.DeadlineExceeded
				}
				return nil
			})
			if fast {
				var applied bool
				applied, err = ApplySchemaIfNeeded(faultDB)
				assert.False(t, applied)
			} else {
				err = ApplySchemaAndMigrations(faultDB)
			}
			require.Error(t, err)
			assert.True(t, errors.Is(err, context.DeadlineExceeded))

			var verRows, legacyCnt int
			require.NoError(t, faultDB.QueryRow(`SELECT COUNT(*) FROM schema_version`).Scan(&verRows))
			require.NoError(t, faultDB.QueryRow(`SELECT COUNT(*) FROM sqlite_master WHERE type='table' AND name IN ('task_notes','task_relationships','epic_relationships','feature_relationships')`).Scan(&legacyCnt))
			assert.Equal(t, 1, verRows, "version read failure must not replay or append schema_version rows")
			assert.Equal(t, 0, legacyCnt, "version read failure must not create legacy tables")

			inject = false
			applied, err := applySchema(faultDB, true)
			require.NoError(t, err)
			assert.False(t, applied, "clean retry after transient fault must see healthy v37")
		})
	}
}

func seedInvalidChangeCardV36(t *testing.T, sqlDB *sql.DB, fkOn bool) {
	t.Helper()
	seedPopulatedV36Fixture(t, sqlDB)
	sqlDB.SetMaxOpenConns(1)
	sqlDB.SetMaxIdleConns(1)
	_, err := sqlDB.Exec(`PRAGMA foreign_keys = OFF`)
	require.NoError(t, err)
	_, err = sqlDB.Exec(`INSERT INTO change_cards (key, title, related_task_id) VALUES ('CC-BAD', 'invalid', 999999)`)
	require.NoError(t, err)
	if fkOn {
		_, err = sqlDB.Exec(`PRAGMA foreign_keys = ON`)
		require.NoError(t, err)
	}
}

func assertInvalidChangeCardRollbacksAndRecovers(t *testing.T, sqlDB *sql.DB, fkOn bool) {
	t.Helper()
	err := ApplySchemaAndMigrations(sqlDB)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "foreign_key_check")
	if fkOn {
		var fkEnabled int
		require.NoError(t, sqlDB.QueryRow(`PRAGMA foreign_keys`).Scan(&fkEnabled))
		assert.Equal(t, 1, fkEnabled, "PRAGMA foreign_keys must be restored to ON after rollback")
	}
	assertRollbackStatePreserved(t, sqlDB)

	_, err = sqlDB.Exec(`DELETE FROM change_cards WHERE key = 'CC-BAD'`)
	require.NoError(t, err)
	require.NoError(t, ApplySchemaAndMigrations(sqlDB))
	var maxVer int
	require.NoError(t, sqlDB.QueryRow(`SELECT MAX(version) FROM schema_version`).Scan(&maxVer))
	assert.Equal(t, CurrentSchemaVersion, maxVer)
	assertIntegrityAndFKClean(t, sqlDB)
}

func TestUATGuard_F3_PreCommitFKValidationAndAtomicRollback(t *testing.T) {
	for _, fkOn := range []bool{true, false} {
		name := "fk_off"
		if fkOn {
			name = "fk_on"
		}
		t.Run(name, func(t *testing.T) {
			sqlDB := openRawTempSQLite(t)
			seedInvalidChangeCardV36(t, sqlDB, fkOn)
			assertInvalidChangeCardRollbacksAndRecovers(t, sqlDB, fkOn)
		})
	}
	t.Run("pool_fallback_fk_violation_rolls_back", func(t *testing.T) {
		sqlDB := openRawTempSQLite(t)
		seedInvalidChangeCardV36(t, sqlDB, true)
		err := withDisabledFKTx(sqlDB, true, migrateV37)
		require.Error(t, err)
		assert.Contains(t, err.Error(), "foreign_key_check")
		assertRollbackStatePreserved(t, sqlDB)
	})
	t.Run("backfill_deadline_rolls_back_version_and_legacy_tables", func(t *testing.T) {
		dbPath := filepath.Join(t.TempDir(), "bf.db")
		seedDB := openRawTempSQLiteAtPath(t, dbPath)
		seedPopulatedV36Fixture(t, seedDB)
		require.NoError(t, seedDB.Close())

		inject := true
		faultDB, _ := openInterceptedSQLite(t, dbPath, func(q string) error {
			if inject && strings.HasPrefix(strings.TrimSpace(q), "INSERT INTO entity_history") {
				return context.DeadlineExceeded
			}
			return nil
		})
		err := ApplySchemaAndMigrations(faultDB)
		require.Error(t, err)
		assert.True(t, errors.Is(err, context.DeadlineExceeded))
		assertRollbackStatePreserved(t, faultDB)

		inject = false
		require.NoError(t, ApplySchemaAndMigrations(faultDB))
		var maxVer int
		require.NoError(t, faultDB.QueryRow(`SELECT MAX(version) FROM schema_version`).Scan(&maxVer))
		assert.Equal(t, CurrentSchemaVersion, maxVer)
	})
}

func checkExactMillisecondWindow(t *testing.T, sqlDB *sql.DB, taskID int64) {
	t.Helper()
	exactSecs := []string{"00:00:11", "00:01:03", "00:01:40", "12:15:00", "23:59:59"}
	for _, sec := range exactSecs {
		t.Run("exact_2050ms_"+sec, func(t *testing.T) {
			_, _ = sqlDB.Exec(`DELETE FROM entity_history; DELETE FROM task_history`)
			thTS := "2026-12-22 " + sec
			var ehTS string
			require.NoError(t, sqlDB.QueryRow(`SELECT strftime('%Y-%m-%d %H:%M:%f', ?, '+2.05 seconds') || '+00:00'`, thTS).Scan(&ehTS))
			tc := bvaDualWriteCase("exact_2050ms", thTS, ehTS, 0, 1)
			seedEH(t, sqlDB, taskID, tc.eh)
			seedTH(t, sqlDB, taskID, tc.th)
			assert.Equal(t, int64(0), countUnmatchedTH(t, sqlDB))
			inserted, err := BackfillTaskHistoryToEntityHistory(sqlDB)
			require.NoError(t, err)
			assert.Equal(t, int64(0), inserted)
			assert.Equal(t, 1, countEntityHistoryTasks(t, sqlDB))
		})
	}
	edgeCases := []struct {
		name  string
		delta string
		want  int64
	}{
		{"inside_2049ms", "+2.049 seconds", 0},
		{"outside_2051ms", "+2.051 seconds", 1},
		{"backward_1ms", "-0.001 seconds", 1},
	}
	for _, ec := range edgeCases {
		t.Run(ec.name, func(t *testing.T) {
			_, _ = sqlDB.Exec(`DELETE FROM entity_history`)
			_, _ = sqlDB.Exec(`DELETE FROM task_history`)
			thTS := "2026-12-22 00:00:11"
			var ehTS string
			require.NoError(t, sqlDB.QueryRow(`SELECT strftime('%Y-%m-%d %H:%M:%f', ?, ?) || '+00:00'`, thTS, ec.delta).Scan(&ehTS))
			tc := bvaDualWriteCase(ec.name, thTS, ehTS, ec.want, int(1+ec.want))
			seedEH(t, sqlDB, taskID, tc.eh)
			seedTH(t, sqlDB, taskID, tc.th)
			assert.Equal(t, ec.want, countUnmatchedTH(t, sqlDB))
		})
	}
	t.Run("pre_1970_subsecond", func(t *testing.T) {
		_, _ = sqlDB.Exec(`DELETE FROM entity_history`)
		_, _ = sqlDB.Exec(`DELETE FROM task_history`)
		tc := bvaDualWriteCase("pre1970", "1969-12-31 23:59:59.000+00:00", "1970-01-01 00:00:01.050+00:00", 0, 1)
		seedEH(t, sqlDB, taskID, tc.eh)
		seedTH(t, sqlDB, taskID, tc.th)
		assert.Equal(t, int64(0), countUnmatchedTH(t, sqlDB))
	})
	checkSubmsRoundingCases(t, sqlDB, taskID)
}

func checkSubmsRoundingCases(t *testing.T, sqlDB *sql.DB, taskID int64) {
	t.Helper()
	roundingCases := []struct {
		name string
		thTS string
		ehTS string
	}{
		{"subms_9999_midnight", "2026-12-22 23:59:58", "2026-12-22 23:59:59.999900000+00:00"},
		{"subms_9995_non59", "2026-12-22 23:59:10", "2026-12-22 23:59:11.999500000+00:00"},
		{"subms_9995_pre1970", "1969-12-31 23:59:58", "1969-12-31 23:59:59.999500000+00:00"},
	}
	for _, rc := range roundingCases {
		t.Run(rc.name, func(t *testing.T) {
			_, _ = sqlDB.Exec(`DELETE FROM entity_history`)
			_, _ = sqlDB.Exec(`DELETE FROM task_history`)
			tc := bvaDualWriteCase(rc.name, rc.thTS, rc.ehTS, 0, 1)
			seedEH(t, sqlDB, taskID, tc.eh)
			seedTH(t, sqlDB, taskID, tc.th)
			assert.Equal(t, int64(0), countUnmatchedTH(t, sqlDB))
		})
	}
	t.Run("subms_9999_midnight_ordering", func(t *testing.T) {
		var earlier, later int64
		q := `SELECT ` + epochMillisExpr("?") + `, ` + epochMillisExpr("?")
		require.NoError(t, sqlDB.QueryRow(q, "2026-12-22 23:59:59.999900000+00:00", "2026-12-23 00:00:00.100000000+00:00").Scan(&earlier, &later))
		assert.Less(t, earlier, later, "23:59:59.9999 must sort strictly before 00:00:00.100")
	})
}

func TestUATGuard_F4_ExactIntegerMillisecondWindow(t *testing.T) {
	sqlDB, taskID := openReconcileTestDB(t)
	checkExactMillisecondWindow(t, sqlDB, taskID)
}

func assertSameColumnDefinitions(t *testing.T, sqlDB, freshDB *sql.DB, table string) {
	t.Helper()
	assert.Equal(t, readTableColumnDefs(t, freshDB, table), readTableColumnDefs(t, sqlDB, table), "table %s column definitions differ", table)
	assert.Equal(t, readTableFKDefs(t, freshDB, table), readTableFKDefs(t, sqlDB, table), "table %s foreign keys differ", table)
}

func readTableFKDefs(t *testing.T, sqlDB *sql.DB, table string) []string {
	t.Helper()
	rows, err := sqlDB.Query(`SELECT "table", "from", COALESCE("to", ''), on_delete FROM pragma_foreign_key_list('` + table + `') ORDER BY id, seq`)
	require.NoError(t, err)
	defer func() { _ = rows.Close() }()
	var out []string
	for rows.Next() {
		var tbl, from, to, onDel string
		require.NoError(t, rows.Scan(&tbl, &from, &to, &onDel))
		out = append(out, tbl+"|"+from+"|"+to+"|"+onDel)
	}
	require.NoError(t, rows.Err())
	return out
}

func readTableColumnDefs(t *testing.T, sqlDB *sql.DB, table string) map[string]string {
	t.Helper()
	rows, err := sqlDB.Query(`SELECT name, type, "notnull", COALESCE(dflt_value, ''), pk FROM pragma_table_info('` + table + `')`)
	require.NoError(t, err)
	defer func() { _ = rows.Close() }()
	defs := make(map[string]string)
	for rows.Next() {
		var name, typ, dflt string
		var notNull, pk int
		require.NoError(t, rows.Scan(&name, &typ, &notNull, &dflt, &pk))
		defs[name] = typ + "|" + string(rune('0'+notNull)) + "|" + dflt + "|" + string(rune('0'+pk))
	}
	require.NoError(t, rows.Err())
	return defs
}

func assertPredecessorParity(t *testing.T, sqlDB *sql.DB, freshDB *sql.DB, freshMaster map[string]string) {
	t.Helper()
	require.NoError(t, ApplySchemaAndMigrations(sqlDB))
	upMaster := readSQLiteMasterEntries(t, sqlDB)
	for k, fSQL := range freshMaster {
		uSQL, ok := upMaster[k]
		if !ok {
			t.Errorf("object %s present in fresh v37 but missing after legacy upgrade", k)
			continue
		}
		if k == "table:tasks" && uSQL != fSQL {
			// Legacy v4 adds context_data before v6 adds completion metadata; compare exact column defs.
			assertSameColumnDefinitions(t, sqlDB, freshDB, "tasks")
			continue
		}
		if uSQL != fSQL {
			t.Errorf("SQL mismatch for %s:\n  fresh:    %s\n  upgraded: %s", k, fSQL, uSQL)
		}
	}
	for k := range upMaster {
		if _, ok := freshMaster[k]; !ok {
			t.Errorf("object %s present after legacy upgrade but missing in fresh v37", k)
		}
	}
	assertIntegrityAndFKClean(t, sqlDB)

	applied, err := applySchema(sqlDB, true)
	require.NoError(t, err)
	assert.False(t, applied, "warm ApplySchemaIfNeeded after upgrade must report healthy")
}

func assertSprintUpdatedAtTriggerFires(t *testing.T, sqlDB *sql.DB) {
	t.Helper()
	_, err := sqlDB.Exec(`INSERT INTO sprints (key, name, start_date, end_date, updated_at) VALUES ('S-TRG', 'Old', '2026-01-01', '2026-01-14', '2020-01-01 00:00:00')`)
	require.NoError(t, err)
	_, err = sqlDB.Exec(`UPDATE sprints SET name = 'New' WHERE key = 'S-TRG'`)
	require.NoError(t, err)
	var updated string
	require.NoError(t, sqlDB.QueryRow(`SELECT CAST(updated_at AS TEXT) FROM sprints WHERE key = 'S-TRG'`).Scan(&updated))
	assert.NotEqual(t, "2020-01-01 00:00:00", updated, "sprints_updated_at trigger must maintain updated_at")
}

func TestUATGuard_F5_LegacyPredecessorArtifactParity(t *testing.T) {
	freshDB, err := InitImmediateDB(filepath.Join(t.TempDir(), "fresh.db"))
	require.NoError(t, err)
	t.Cleanup(func() { _ = freshDB.Close() })
	freshMaster := readSQLiteMasterEntries(t, freshDB)

	for _, startVer := range []int{0, 16, 28, 34} {
		t.Run("from_v"+string(rune('0'+startVer/10))+string(rune('0'+startVer%10)), func(t *testing.T) {
			sqlDB, openErr := sql.Open("sqlite", SQLiteImmediateDSN(filepath.Join(t.TempDir(), "old.db")))
			require.NoError(t, openErr)
			t.Cleanup(func() { _ = sqlDB.Close() })
			require.NoError(t, createLegacyPreQuestionBaseSchema(sqlDB))
			if startVer > 0 {
				require.NoError(t, runVersionedMigrationsUpTo(sqlDB, 0, startVer))
			}
			require.NoError(t, setSchemaVersion(sqlDB, startVer))
			if startVer == 16 {
				exists, tErr := tableExists(sqlDB, "sprints")
				require.NoError(t, tErr)
				require.False(t, exists, "pre-v18 DB must not have sprints table before upgrade")
			}
			assertPredecessorParity(t, sqlDB, freshDB, freshMaster)
			assertSprintUpdatedAtTriggerFires(t, sqlDB)
		})
	}
}

func TestUATGuard_F5_TableIntroducedVersionExhaustive(t *testing.T) {
	for _, stmt := range baselineTableStatements() {
		if stmt.name == "table entity_search_fts" {
			continue
		}
		_, ok := tableIntroducedVersion(stmt.name)
		assert.True(t, ok, "baseline table %q missing from baselineTableIntroducedVersion", stmt.name)
	}
}
