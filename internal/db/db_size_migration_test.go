package db

import (
	"database/sql"
	"fmt"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestMigration_SizeColumn_AllSixTables(t *testing.T) {
	db, err := InitDB(t.TempDir() + "/test.db")
	require.NoError(t, err, "InitDB should succeed")
	defer func() { _ = db.Close() }()

	for _, table := range []string{"epics", "features", "tasks", "bugs", "change_cards", "ideas"} {
		t.Run(table, func(t *testing.T) {
			var count int
			err := db.QueryRow(`SELECT COUNT(*) FROM pragma_table_info(?) WHERE name = 'size'`, table).Scan(&count)
			require.NoError(t, err)
			assert.Equal(t, 1, count, "size column should exist in table %s", table)
		})
	}
}

func seedSizeNullCheckRows(t *testing.T, db *sql.DB) map[string]int64 {
	t.Helper()
	seeds := []struct {
		table string
		stmt  string
		args  []any
	}{
		{"epics", `INSERT INTO epics (key, title, status, priority) VALUES (?, ?, ?, ?)`, []any{"TEST-E99", "Test Epic", "todo", "medium"}},
		{"features", `INSERT INTO features (key, epic_id, title, status) VALUES (?, (SELECT id FROM epics WHERE key=?), ?, ?)`, []any{"TEST-E99-F01", "TEST-E99", "Test Feature", "todo"}},
		{"tasks", `INSERT INTO tasks (key, feature_id, title, status) VALUES (?, (SELECT id FROM features WHERE key=?), ?, ?)`, []any{"T-TEST-E99-F01-001", "TEST-E99-F01", "Test Task", "todo"}},
		{"bugs", `INSERT INTO bugs (key, title, severity) VALUES (?, ?, ?)`, []any{"TEST-B999", "Test Bug", "low"}},
		{"change_cards", `INSERT INTO change_cards (key, title) VALUES (?, ?)`, []any{"TEST-CC-999", "Test Change Card"}},
		{"ideas", `INSERT INTO ideas (key, title, created_date, status) VALUES (?, ?, ?, ?)`, []any{"I-2099-01-01-01", "Test Idea", "2099-01-01", "new"}},
		{"tech_debts", `INSERT INTO tech_debts (key, title) VALUES (?, ?)`, []any{"TD-999", "Test Tech-Debt"}},
	}
	insertedIDs := make(map[string]int64, len(seeds))
	for _, s := range seeds {
		res, err := db.Exec(s.stmt, s.args...)
		require.NoError(t, err, "seed insert failed for table %s", s.table)
		id, err := res.LastInsertId()
		require.NoError(t, err)
		insertedIDs[s.table] = id
	}
	return insertedIDs
}

func TestMigration_SizeColumn_ExistingRowsHaveNullSize(t *testing.T) {
	db, err := InitDB(t.TempDir() + "/test.db")
	require.NoError(t, err, "InitDB should succeed")
	defer func() { _ = db.Close() }()

	insertedIDs := seedSizeNullCheckRows(t, db)
	for table, id := range insertedIDs {
		t.Run(table, func(t *testing.T) {
			var sizeVal sql.NullInt64
			err := db.QueryRow(fmt.Sprintf(`SELECT size FROM %s WHERE id = ?`, table), id).Scan(&sizeVal)
			require.NoError(t, err)
			assert.False(t, sizeVal.Valid, "size should be NULL for seeded row in table %s", table)
		})
	}
}

func TestMigration_SizeColumn_Idempotent(t *testing.T) {
	db, err := InitDB(t.TempDir() + "/test.db")
	require.NoError(t, err)
	defer func() { _ = db.Close() }()

	require.NoError(t, migrateAddSizeColumns(db))
	for _, table := range []string{"epics", "features", "tasks", "bugs", "change_cards", "ideas", "tech_debts"} {
		t.Run(table, func(t *testing.T) {
			var count int
			require.NoError(t, db.QueryRow(`SELECT COUNT(*) FROM pragma_table_info(?) WHERE name = 'size'`, table).Scan(&count))
			assert.Equal(t, 1, count)
		})
	}
}

func seedLargeDB(t *testing.T, db *sql.DB, totalRows int) {
	t.Helper()
	epicID, featureID := seedLargeHierarchy(t, db)
	taskCount := totalRows / 2
	bugCount := totalRows * 15 / 100
	changeCount := totalRows * 15 / 100
	ideaCount := totalRows / 10
	epicCount := totalRows * 5 / 100
	featureCount := totalRows - taskCount - bugCount - changeCount - ideaCount - epicCount

	tx, err := db.Begin()
	require.NoError(t, err)
	seedLargeTasksAndBugs(t, tx, featureID, taskCount, bugCount)
	seedLargeChangesAndIdeas(t, tx, changeCount, ideaCount)
	seedLargeEpicsAndFeatures(t, tx, epicID, epicCount, featureCount)
	require.NoError(t, tx.Commit())
}

func seedLargeHierarchy(t *testing.T, db *sql.DB) (int64, int64) {
	t.Helper()
	_, err := db.Exec(`INSERT INTO epics (key, title, status, priority) VALUES ('TEST-SEED-E01', 'Seed Epic', 'todo', 'medium')`)
	require.NoError(t, err)
	var epicID, featureID int64
	require.NoError(t, db.QueryRow(`SELECT id FROM epics WHERE key='TEST-SEED-E01'`).Scan(&epicID))
	_, err = db.Exec(`INSERT INTO features (key, epic_id, title, status) VALUES ('TEST-SEED-E01-F01', ?, 'Seed Feature', 'todo')`, epicID)
	require.NoError(t, err)
	require.NoError(t, db.QueryRow(`SELECT id FROM features WHERE key='TEST-SEED-E01-F01'`).Scan(&featureID))
	return epicID, featureID
}

func seedLargeTasksAndBugs(t *testing.T, tx *sql.Tx, featureID int64, taskCount, bugCount int) {
	t.Helper()
	for i := 0; i < taskCount; i++ {
		_, err := tx.Exec(`INSERT INTO tasks (key, feature_id, title, status) VALUES (?, ?, ?, 'todo')`,
			fmt.Sprintf("T-SEED-%06d", i), featureID, fmt.Sprintf("Seed Task %d", i))
		require.NoError(t, err)
	}
	for i := 0; i < bugCount; i++ {
		_, err := tx.Exec(`INSERT INTO bugs (key, title, status, severity) VALUES (?, ?, 'open', 'low')`,
			fmt.Sprintf("SEED-B%06d", i), fmt.Sprintf("Seed Bug %d", i))
		require.NoError(t, err)
	}
}

func seedLargeChangesAndIdeas(t *testing.T, tx *sql.Tx, changeCount, ideaCount int) {
	t.Helper()
	for i := 0; i < changeCount; i++ {
		_, err := tx.Exec(`INSERT INTO change_cards (key, title, status) VALUES (?, ?, 'draft')`,
			fmt.Sprintf("SEED-CC-%06d", i), fmt.Sprintf("Seed Change %d", i))
		require.NoError(t, err)
	}
	for i := 0; i < ideaCount; i++ {
		_, err := tx.Exec(`INSERT INTO ideas (key, title, created_date, status) VALUES (?, ?, '2099-01-01', 'new')`,
			fmt.Sprintf("I-2099-01-%06d", i+1), fmt.Sprintf("Seed Idea %d", i))
		require.NoError(t, err)
	}
}

func seedLargeEpicsAndFeatures(t *testing.T, tx *sql.Tx, epicID int64, epicCount, featureCount int) {
	t.Helper()
	for i := 0; i < epicCount; i++ {
		_, err := tx.Exec(`INSERT INTO epics (key, title, status, priority) VALUES (?, ?, 'todo', 'medium')`,
			fmt.Sprintf("SEED-E%06d", i), fmt.Sprintf("Seed Epic %d", i))
		require.NoError(t, err)
	}
	for i := 0; i < featureCount; i++ {
		_, err := tx.Exec(`INSERT INTO features (key, epic_id, title, status) VALUES (?, ?, ?, 'todo')`,
			fmt.Sprintf("SEED-E01-F%06d", i), epicID, fmt.Sprintf("Seed Feature %d", i))
		require.NoError(t, err)
	}
}

func TestMigration_SizeColumn_PerformanceUnder1Second(t *testing.T) {
	db, err := sql.Open("sqlite", t.TempDir()+"/perf.db")
	require.NoError(t, err)
	defer func() { _ = db.Close() }()

	require.NoError(t, ApplySchemaAndMigrations(db))
	for _, table := range []string{"epics", "features", "tasks", "bugs", "change_cards", "ideas"} {
		if _, dropErr := db.Exec(fmt.Sprintf(`ALTER TABLE %s DROP COLUMN size`, table)); dropErr != nil {
			t.Skipf("SQLite version does not support DROP COLUMN; skipping perf test (err: %v)", dropErr)
		}
	}
	seedLargeDB(t, db, 10_000)

	start := time.Now()
	require.NoError(t, migrateAddSizeColumns(db))
	elapsed := time.Since(start)
	t.Logf("migrateAddSizeColumns on 10 000-row DB took %v", elapsed)
	assert.Less(t, elapsed, time.Second)
}
