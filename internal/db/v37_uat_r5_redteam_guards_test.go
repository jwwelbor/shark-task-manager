package db

import (
	"database/sql"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

var r5Earliest00297cf7Stmts = []string{
	`CREATE TABLE epics (
		id INTEGER PRIMARY KEY AUTOINCREMENT, key TEXT NOT NULL UNIQUE, title TEXT NOT NULL,
		description TEXT, status TEXT NOT NULL CHECK (status IN ('draft','active','completed','archived')),
		priority TEXT NOT NULL CHECK (priority IN ('high','medium','low')),
		business_value TEXT CHECK (business_value IN ('high','medium','low')),
		created_at TIMESTAMP NOT NULL DEFAULT CURRENT_TIMESTAMP,
		updated_at TIMESTAMP NOT NULL DEFAULT CURRENT_TIMESTAMP
	)`,
	`CREATE TABLE features (
		id INTEGER PRIMARY KEY AUTOINCREMENT, epic_id INTEGER NOT NULL, key TEXT NOT NULL UNIQUE,
		title TEXT NOT NULL, description TEXT,
		status TEXT NOT NULL CHECK (status IN ('draft','active','completed','archived')),
		progress_pct REAL NOT NULL DEFAULT 0.0 CHECK (progress_pct >= 0.0 AND progress_pct <= 100.0),
		created_at TIMESTAMP NOT NULL DEFAULT CURRENT_TIMESTAMP,
		updated_at TIMESTAMP NOT NULL DEFAULT CURRENT_TIMESTAMP,
		FOREIGN KEY (epic_id) REFERENCES epics(id) ON DELETE CASCADE
	)`,
	`CREATE TABLE tasks (
		id INTEGER PRIMARY KEY AUTOINCREMENT, feature_id INTEGER NOT NULL, key TEXT NOT NULL UNIQUE,
		title TEXT NOT NULL, description TEXT,
		status TEXT NOT NULL CHECK (status IN ('todo','in_progress','blocked','ready_for_review','completed','archived')),
		agent_type TEXT CHECK (agent_type IN ('frontend','backend','api','testing','devops','general')),
		priority INTEGER NOT NULL DEFAULT 5 CHECK (priority >= 1 AND priority <= 10),
		depends_on TEXT, assigned_agent TEXT, file_path TEXT, blocked_reason TEXT,
		created_at TIMESTAMP NOT NULL DEFAULT CURRENT_TIMESTAMP,
		started_at TIMESTAMP, completed_at TIMESTAMP, blocked_at TIMESTAMP,
		updated_at TIMESTAMP NOT NULL DEFAULT CURRENT_TIMESTAMP,
		FOREIGN KEY (feature_id) REFERENCES features(id) ON DELETE CASCADE
	)`,
	`CREATE TABLE task_history (
		id INTEGER PRIMARY KEY AUTOINCREMENT, task_id INTEGER NOT NULL, old_status TEXT,
		new_status TEXT NOT NULL, agent TEXT, notes TEXT,
		timestamp TIMESTAMP NOT NULL DEFAULT CURRENT_TIMESTAMP,
		FOREIGN KEY (task_id) REFERENCES tasks(id) ON DELETE CASCADE
	)`,
	`CREATE TABLE documents (
		id INTEGER PRIMARY KEY AUTOINCREMENT, title TEXT NOT NULL, file_path TEXT NOT NULL,
		created_at TIMESTAMP NOT NULL DEFAULT CURRENT_TIMESTAMP, UNIQUE(title, file_path)
	)`,
	`CREATE TABLE epic_documents (epic_id INTEGER NOT NULL, document_id INTEGER NOT NULL, created_at TIMESTAMP NOT NULL DEFAULT CURRENT_TIMESTAMP, PRIMARY KEY (epic_id, document_id), FOREIGN KEY (epic_id) REFERENCES epics(id) ON DELETE CASCADE, FOREIGN KEY (document_id) REFERENCES documents(id) ON DELETE CASCADE)`,
	`CREATE TABLE feature_documents (feature_id INTEGER NOT NULL, document_id INTEGER NOT NULL, created_at TIMESTAMP NOT NULL DEFAULT CURRENT_TIMESTAMP, PRIMARY KEY (feature_id, document_id), FOREIGN KEY (feature_id) REFERENCES features(id) ON DELETE CASCADE, FOREIGN KEY (document_id) REFERENCES documents(id) ON DELETE CASCADE)`,
	`CREATE TABLE task_documents (task_id INTEGER NOT NULL, document_id INTEGER NOT NULL, created_at TIMESTAMP NOT NULL DEFAULT CURRENT_TIMESTAMP, PRIMARY KEY (task_id, document_id), FOREIGN KEY (task_id) REFERENCES tasks(id) ON DELETE CASCADE, FOREIGN KEY (document_id) REFERENCES documents(id) ON DELETE CASCADE)`,
}

var r5Historical64a1d240Stmts = []string{
	`CREATE TABLE epics (
		id INTEGER PRIMARY KEY AUTOINCREMENT, key TEXT NOT NULL UNIQUE, title TEXT NOT NULL,
		description TEXT, status TEXT NOT NULL CHECK (status IN ('draft','active','completed','archived')),
		priority TEXT NOT NULL CHECK (priority IN ('high','medium','low')),
		business_value TEXT CHECK (business_value IN ('high','medium','low')),
		file_path TEXT, custom_folder_path TEXT,
		created_at TIMESTAMP NOT NULL DEFAULT CURRENT_TIMESTAMP,
		updated_at TIMESTAMP NOT NULL DEFAULT CURRENT_TIMESTAMP
	)`,
	`CREATE TABLE features (
		id INTEGER PRIMARY KEY AUTOINCREMENT, epic_id INTEGER NOT NULL, key TEXT NOT NULL UNIQUE,
		title TEXT NOT NULL, description TEXT,
		status TEXT NOT NULL CHECK (status IN ('draft','active','completed','archived')),
		progress_pct REAL NOT NULL DEFAULT 0.0 CHECK (progress_pct >= 0.0 AND progress_pct <= 100.0),
		execution_order INTEGER NULL, file_path TEXT, custom_folder_path TEXT,
		created_at TIMESTAMP NOT NULL DEFAULT CURRENT_TIMESTAMP,
		updated_at TIMESTAMP NOT NULL DEFAULT CURRENT_TIMESTAMP,
		FOREIGN KEY (epic_id) REFERENCES epics(id) ON DELETE CASCADE
	)`,
	`CREATE TABLE tasks (
		id INTEGER PRIMARY KEY AUTOINCREMENT, feature_id INTEGER NOT NULL, key TEXT NOT NULL UNIQUE,
		title TEXT NOT NULL, description TEXT,
		status TEXT NOT NULL CHECK (status IN ('todo','in_progress','blocked','ready_for_review','completed','archived')),
		agent_type TEXT, priority INTEGER NOT NULL DEFAULT 5 CHECK (priority >= 1 AND priority <= 10),
		depends_on TEXT, assigned_agent TEXT, file_path TEXT, blocked_reason TEXT,
		execution_order INTEGER NULL, created_at TIMESTAMP NOT NULL DEFAULT CURRENT_TIMESTAMP,
		started_at TIMESTAMP, completed_at TIMESTAMP, blocked_at TIMESTAMP,
		updated_at TIMESTAMP NOT NULL DEFAULT CURRENT_TIMESTAMP,
		FOREIGN KEY (feature_id) REFERENCES features(id) ON DELETE CASCADE
	)`,
	`CREATE TABLE task_history (
		id INTEGER PRIMARY KEY AUTOINCREMENT, task_id INTEGER NOT NULL, old_status TEXT,
		new_status TEXT NOT NULL, agent TEXT, notes TEXT, forced BOOLEAN DEFAULT FALSE,
		timestamp TIMESTAMP NOT NULL DEFAULT CURRENT_TIMESTAMP,
		FOREIGN KEY (task_id) REFERENCES tasks(id) ON DELETE CASCADE
	)`,
	`CREATE TABLE documents (
		id INTEGER PRIMARY KEY AUTOINCREMENT, title TEXT NOT NULL, file_path TEXT NOT NULL,
		created_at TIMESTAMP NOT NULL DEFAULT CURRENT_TIMESTAMP, UNIQUE(title, file_path)
	)`,
	`CREATE TABLE epic_documents (epic_id INTEGER NOT NULL, document_id INTEGER NOT NULL, created_at TIMESTAMP NOT NULL DEFAULT CURRENT_TIMESTAMP, PRIMARY KEY (epic_id, document_id), FOREIGN KEY (epic_id) REFERENCES epics(id) ON DELETE CASCADE, FOREIGN KEY (document_id) REFERENCES documents(id) ON DELETE CASCADE)`,
	`CREATE TABLE feature_documents (feature_id INTEGER NOT NULL, document_id INTEGER NOT NULL, created_at TIMESTAMP NOT NULL DEFAULT CURRENT_TIMESTAMP, PRIMARY KEY (feature_id, document_id), FOREIGN KEY (feature_id) REFERENCES features(id) ON DELETE CASCADE, FOREIGN KEY (document_id) REFERENCES documents(id) ON DELETE CASCADE)`,
	`CREATE TABLE task_documents (task_id INTEGER NOT NULL, document_id INTEGER NOT NULL, created_at TIMESTAMP NOT NULL DEFAULT CURRENT_TIMESTAMP, PRIMARY KEY (task_id, document_id), FOREIGN KEY (task_id) REFERENCES tasks(id) ON DELETE CASCADE, FOREIGN KEY (document_id) REFERENCES documents(id) ON DELETE CASCADE)`,
}

func assertNoStaleOldFKs(t *testing.T, d *sql.DB) {
	t.Helper()
	rows, err := d.Query(`SELECT m.name, f.[from], f.[table] FROM sqlite_master m JOIN pragma_foreign_key_list(m.name) f WHERE m.type='table'`)
	require.NoError(t, err)
	defer func() { _ = rows.Close() }()
	var stale []string
	for rows.Next() {
		var tbl, col, parent string
		require.NoError(t, rows.Scan(&tbl, &col, &parent))
		if strings.HasSuffix(strings.ToLower(parent), "_old") {
			stale = append(stale, tbl+"."+col+"->"+parent)
		}
	}
	require.NoError(t, rows.Err())
	assert.Empty(t, stale, "no table may retain a *_old foreign key target")
}

func seedR5HistoricalRows(t *testing.T, d *sql.DB, stmts []string) {
	t.Helper()
	for _, s := range stmts {
		_, err := d.Exec(s)
		require.NoError(t, err)
	}
	for _, q := range []string{
		`INSERT INTO epics (id, key, title, status, priority) VALUES (1, 'E01', 'Epic', 'active', 'medium')`,
		`INSERT INTO features (id, epic_id, key, title, status) VALUES (1, 1, 'E01-F01', 'Feature', 'active')`,
		`INSERT INTO tasks (id, feature_id, key, title, status) VALUES (1, 1, 'T-E01-F01-001', 'Task', 'todo')`,
		`INSERT INTO task_history (task_id, new_status, agent, notes) VALUES (1, 'todo', 'dev', 'initial')`,
		`INSERT INTO documents (id, title, file_path) VALUES (1, 'Doc', 'doc.md')`,
		`INSERT INTO task_documents (task_id, document_id) VALUES (1, 1)`,
	} {
		_, err := d.Exec(q)
		require.NoError(t, err)
	}
}

func runR5HistoricalUpgradeCase(t *testing.T, d *sql.DB, stmts []string, fast bool) {
	t.Helper()
	seedR5HistoricalRows(t, d, stmts)
	if fast {
		_, err := ApplySchemaIfNeeded(d)
		require.NoError(t, err)
	} else {
		require.NoError(t, ApplySchemaAndMigrations(d))
	}
	var version, thCount, ehCount, docCount int
	require.NoError(t, d.QueryRow(`SELECT MAX(version) FROM schema_version`).Scan(&version))
	require.NoError(t, d.QueryRow(`SELECT COUNT(*) FROM task_history WHERE task_id=1 AND notes='initial'`).Scan(&thCount))
	require.NoError(t, d.QueryRow(`SELECT COUNT(*) FROM entity_history WHERE entity_type='task' AND entity_id=1 AND notes='initial'`).Scan(&ehCount))
	require.NoError(t, d.QueryRow(`SELECT COUNT(*) FROM entity_documents WHERE entity_type='task' AND entity_id=1 AND document_id=1`).Scan(&docCount))
	assert.Equal(t, CurrentSchemaVersion, version)
	assert.Equal(t, 1, thCount)
	assert.Equal(t, 1, ehCount)
	assert.Equal(t, 1, docCount)
	assertNoStaleOldFKs(t, d)
}

func checkR5StaleV36TaskHistoryFK(t *testing.T, fast bool) {
	t.Helper()
	d := openRawTempSQLite(t)
	seedPopulatedV36Fixture(t, d)
	// Replace task_history with stale "tasks_old" FK, preserving rejection_reason & sqlite_sequence.
	_, err := d.Exec(`PRAGMA foreign_keys = OFF`)
	require.NoError(t, err)
	_, err = d.Exec(`DROP TABLE task_history`)
	require.NoError(t, err)
	_, err = d.Exec(`CREATE TABLE task_history (id INTEGER PRIMARY KEY AUTOINCREMENT, task_id INTEGER NOT NULL, old_status TEXT, new_status TEXT NOT NULL, agent TEXT, notes TEXT, forced BOOLEAN DEFAULT FALSE, rejection_reason TEXT, timestamp TIMESTAMP NOT NULL DEFAULT CURRENT_TIMESTAMP, FOREIGN KEY (task_id) REFERENCES "tasks_old"(id) ON DELETE CASCADE)`)
	require.NoError(t, err)
	_, err = d.Exec(`INSERT INTO task_history (id, task_id, old_status, new_status, agent, notes, forced, rejection_reason) VALUES (2, 1, 'todo', 'development', 'dev', 'hist', 0, 'bad-spec')`)
	require.NoError(t, err)
	_, err = d.Exec(`UPDATE sqlite_sequence SET seq = 9 WHERE name = 'task_history'`)
	require.NoError(t, err)
	_, err = d.Exec(`PRAGMA foreign_keys = ON`)
	require.NoError(t, err)

	if fast {
		_, err = ApplySchemaIfNeeded(d)
		require.NoError(t, err)
	} else {
		require.NoError(t, ApplySchemaAndMigrations(d))
	}
	assertNoStaleOldFKs(t, d)
	var rej string
	var seq int64
	require.NoError(t, d.QueryRow(`SELECT rejection_reason FROM task_history WHERE id=2`).Scan(&rej))
	require.NoError(t, d.QueryRow(`SELECT seq FROM sqlite_sequence WHERE name='task_history'`).Scan(&seq))
	assert.Equal(t, "bad-spec", rej)
	assert.Equal(t, int64(9), seq)

	fresh := openRawTempSQLite(t)
	require.NoError(t, ApplySchemaAndMigrations(fresh))
	a, b := readSQLiteMasterEntries(t, d), readSQLiteMasterEntries(t, fresh)
	assert.Equal(t, b, a, "sqlite_master parity mismatch vs fresh v37")
}

func checkR5EpicsOnlyStatusCheck(t *testing.T) {
	t.Helper()
	d := openRawTempSQLite(t)
	for _, s := range r5Historical64a1d240Stmts {
		if strings.Contains(s, "CREATE TABLE features") || strings.Contains(s, "CREATE TABLE tasks ") {
			s = strings.Replace(s, "status TEXT NOT NULL CHECK (status IN ('draft','active','completed','archived')),", "status TEXT NOT NULL,", 1)
			s = strings.Replace(s, "status TEXT NOT NULL CHECK (status IN ('todo','in_progress','blocked','ready_for_review','completed','archived')),", "status TEXT NOT NULL,", 1)
		}
		_, err := d.Exec(s)
		require.NoError(t, err)
	}
	require.NoError(t, ApplySchemaAndMigrations(d))
	assertNoStaleOldFKs(t, d)
}

func TestUATGuard_R5_F1_F2_HistoricalPredecessorsAndStaleTaskHistoryFK(t *testing.T) {
	for _, fast := range []bool{true, false} {
		mode := "full"
		if fast {
			mode = "fast"
		}
		t.Run("earliest_00297cf7_"+mode, func(t *testing.T) {
			runR5HistoricalUpgradeCase(t, openRawTempSQLite(t), r5Earliest00297cf7Stmts, fast)
		})
		t.Run("historical_64a1d240_"+mode, func(t *testing.T) {
			runR5HistoricalUpgradeCase(t, openRawTempSQLite(t), r5Historical64a1d240Stmts, fast)
		})
		t.Run("stale_v36_task_history_fk_"+mode, func(t *testing.T) {
			checkR5StaleV36TaskHistoryFK(t, fast)
		})
	}
	t.Run("epics_only_status_check_repairs_features_fk", checkR5EpicsOnlyStatusCheck)
}

func checkR5FeatureNumericAliasMigrationAndCascade(t *testing.T, d *sql.DB) {
	t.Helper()
	seedPopulatedV36Fixture(t, d)
	_, err := d.Exec(`INSERT INTO epics (id, key, title, status, priority) VALUES (91, 'E91', 'Epic 91', 'active', 'medium')`)
	require.NoError(t, err)
	_, err = d.Exec(`INSERT INTO features (id, epic_id, key, title, status, slug) VALUES (91, 91, 'E91-F01', 'Feature 91', 'active', 'example')`)
	require.NoError(t, err)
	for _, q := range []string{
		`INSERT INTO entity_claims (entity_type, entity_key, claimed_by, session_id, last_heartbeat) VALUES ('feature', 'E91-F01', 'first', 'canonical', '2026-01-01 00:00:00')`,
		`INSERT INTO entity_claims (entity_type, entity_key, claimed_by, session_id, last_heartbeat) VALUES ('feature', 'E91-F01-7', 'second', 'numeric', '2026-01-02 00:00:00')`,
		`INSERT INTO work_sessions (entity_type, entity_key, session_id, started_at) VALUES ('feature', 'E91-F01-7', 'numeric', '2026-01-02 00:00:00')`,
	} {
		_, err = d.Exec(q)
		require.NoError(t, err)
	}
	require.NoError(t, ApplySchemaAndMigrations(d))
	var n int
	var key, session string
	require.NoError(t, d.QueryRow(`SELECT COUNT(*) FROM entity_claims WHERE session_id IN ('canonical','numeric')`).Scan(&n))
	assert.Equal(t, 1, n)
	require.NoError(t, d.QueryRow(`SELECT entity_key, session_id FROM entity_claims WHERE session_id='numeric'`).Scan(&key, &session))
	assert.Equal(t, "E91-F01", key)
	require.NoError(t, d.QueryRow(`SELECT entity_key FROM work_sessions WHERE session_id='numeric'`).Scan(&key))
	assert.Equal(t, "E91-F01", key)

	// Verify raw-inserted numeric selector also cascades on delete.
	_, err = d.Exec(`INSERT INTO entity_claims (entity_type, entity_key, claimed_by, session_id) VALUES ('feature', 'E91-F01-07', 'raw', 's-raw')`)
	require.NoError(t, err)
	_, err = d.Exec(`DELETE FROM features WHERE id=91`)
	require.NoError(t, err)
	for _, tbl := range []string{"entity_claims", "work_sessions"} {
		require.NoError(t, d.QueryRow(`SELECT COUNT(*) FROM `+tbl+` WHERE entity_type='feature' AND entity_key LIKE 'E91-F01%'`).Scan(&n))
		assert.Zero(t, n, "remaining rows in %s", tbl)
	}
}

func TestUATGuard_R5_F3_FeatureNumericAliasMigrationAndCascade(t *testing.T) {
	checkR5FeatureNumericAliasMigrationAndCascade(t, openRawTempSQLite(t))
}

func seedStaleParentAndSessionFKs(t *testing.T, d *sql.DB) {
	t.Helper()
	// Use withDisabledFKTx so PRAGMA foreign_keys = OFF holds on a single pinned
	// connection across all statements on both SQLite and sqld.
	err := withDisabledFKTx(d, true, func(tx *sql.Tx) error {
		for _, q := range []string{
			`DROP TABLE IF EXISTS work_sessions`,
			`DROP TABLE IF EXISTS task_history`,
			`DROP TABLE IF EXISTS tasks`,
			`DROP TABLE IF EXISTS features`,
			strings.Replace(baselineFeaturesTableSQL, "REFERENCES epics(id)", `REFERENCES "epics_old"(id)`, 1),
			strings.Replace(baselineTasksTableSQL, "REFERENCES features(id)", `REFERENCES "features_old"(id)`, 1),
			strings.Replace(taskHistoryTableSQL, "REFERENCES tasks(id)", `REFERENCES "tasks_old"(id)`, 1),
			strings.Replace(baselineWorkSessionsTableSQL, "REFERENCES tasks(id)", `REFERENCES "tasks_old"(id)`, 1),
			`INSERT INTO epics (id, key, title, status, priority) VALUES (1, 'E01', 'Epic 1', 'active', 'medium')`,
			`INSERT INTO features (id, epic_id, key, title, status) VALUES (2, 1, 'E01-F01', 'Feature 1', 'active')`,
			`INSERT INTO tasks (id, feature_id, key, title, status) VALUES (3, 2, 'T-E01-F01-001', 'Task 1', 'todo')`,
			`INSERT INTO task_history (id, task_id, old_status, new_status, agent, notes, forced, rejection_reason) VALUES (4, 3, 'todo', 'in_progress', 'dev', 'note', 0, 'rej')`,
			`INSERT INTO work_sessions (id, entity_type, entity_key, task_id, session_id, started_at) VALUES (5, 'task', 'T-E01-F01-001', 3, 'ws-1', '2026-01-01 00:00:00')`,
			`DELETE FROM sqlite_sequence WHERE name IN ('features', 'tasks', 'task_history', 'work_sessions')`,
			`INSERT INTO sqlite_sequence (name, seq) VALUES ('features', 20), ('tasks', 30), ('task_history', 40), ('work_sessions', 50)`,
		} {
			if _, execErr := tx.Exec(q); execErr != nil {
				return execErr
			}
		}
		return nil
	})
	require.NoError(t, err)
}

func checkR6StaleV36ParentAndSessionFKs(t *testing.T, d *sql.DB, fast bool) {
	t.Helper()
	seedPopulatedV36Fixture(t, d)
	// Clear fixture rows child-to-parent so explicit IDs are clean.
	for _, tbl := range []string{"work_sessions", "task_history", "tasks", "features", "epics"} {
		_, err := d.Exec(`DELETE FROM ` + tbl)
		require.NoError(t, err)
	}
	seedStaleParentAndSessionFKs(t, d)

	var err error
	if fast {
		_, err = ApplySchemaIfNeeded(d)
		require.NoError(t, err)
	} else {
		require.NoError(t, ApplySchemaAndMigrations(d))
	}
	assertNoStaleOldFKs(t, d)
	for tbl, wantSeq := range map[string]int64{"features": 20, "tasks": 30, "task_history": 40, "work_sessions": 50} {
		var count int
		var seq int64
		require.NoError(t, d.QueryRow(`SELECT COUNT(*) FROM `+tbl).Scan(&count))
		require.NoError(t, d.QueryRow(`SELECT seq FROM sqlite_sequence WHERE name=?`, tbl).Scan(&seq))
		assert.Equal(t, 1, count, "row preserved in %s", tbl)
		assert.Equal(t, wantSeq, seq, "sqlite_sequence preserved for %s", tbl)
	}
	fresh := openRawTempSQLite(t)
	require.NoError(t, ApplySchemaAndMigrations(fresh))
	assert.Equal(t, readSQLiteMasterEntries(t, fresh), readSQLiteMasterEntries(t, d), "sqlite_master parity mismatch vs fresh v37")
}

func TestUATGuard_R6_StaleOldParentAndSessionFKs(t *testing.T) {
	for _, fast := range []bool{true, false} {
		mode := "full"
		if fast {
			mode = "fast"
		}
		t.Run("v36_stale_parent_and_session_fks_"+mode, func(t *testing.T) {
			checkR6StaleV36ParentAndSessionFKs(t, openRawTempSQLite(t), fast)
		})
	}
	t.Run("v37_health_repairs_stale_work_sessions_fk", func(t *testing.T) {
		d := openRawTempSQLite(t)
		require.NoError(t, ApplySchemaAndMigrations(d))
		_, err := d.Exec(`PRAGMA foreign_keys = OFF`)
		require.NoError(t, err)
		_, err = d.Exec(`DROP TABLE work_sessions`)
		require.NoError(t, err)
		_, err = d.Exec(strings.Replace(baselineWorkSessionsTableSQL, "REFERENCES tasks(id)", `REFERENCES "tasks_old"(id)`, 1))
		require.NoError(t, err)
		_, err = d.Exec(`PRAGMA foreign_keys = ON`)
		require.NoError(t, err)

		repaired, err := ApplySchemaIfNeeded(d)
		require.NoError(t, err)
		assert.True(t, repaired)
		assertNoStaleOldFKs(t, d)
	})
}
