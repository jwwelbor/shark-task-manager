package db

import (
	"context"
	"database/sql"
	"errors"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"github.com/jwwelbor/shark-task-manager/internal/models"
	"github.com/jwwelbor/shark-task-manager/internal/repository/dbconn"
	"github.com/jwwelbor/shark-task-manager/internal/repository/repoerr"
	"github.com/jwwelbor/shark-task-manager/internal/repository/steprun"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

var stepRunsCheckValuesRE = regexp.MustCompile(`CHECK\s*\(\s*result\s+IN\s*\(([^)]+)\)\s*\)`)

// seedPopulatedV37Fixture constructs a true v37-shaped database (no step_runs
// table, indexes, or triggers; schema_version = 37) populated with work_sessions
// and entity_history rows so v37->v38 upgrade parity and non-mutation can be proved.
func seedPopulatedV37Fixture(t *testing.T, sqlDB *sql.DB) {
	t.Helper()
	require.NoError(t, applyBaselineV37Schema(sqlDB))
	dropStepRunsV38Objects(t, sqlDB)
	_, err := sqlDB.Exec(`DELETE FROM schema_version`)
	require.NoError(t, err)
	require.NoError(t, setSchemaVersion(sqlDB, 37))

	groupA := seedNineEntities(t, sqlDB, "V37A")
	_, err = sqlDB.Exec(
		`INSERT INTO work_sessions (entity_type, entity_key, task_id, session_id, started_at) VALUES ('task', ?, ?, 'ws-pre-v38', '2026-12-20 10:00:00')`,
		groupA[0].key, groupA[0].id,
	)
	require.NoError(t, err)
	_, err = sqlDB.Exec(
		`INSERT INTO entity_history (entity_type, entity_id, from_status, to_status, changed_by) VALUES ('task', ?, 'todo', 'in_progress', 'dev')`,
		groupA[0].id,
	)
	require.NoError(t, err)
}

func dropStepRunsV38Objects(t *testing.T, sqlDB *sql.DB) {
	t.Helper()
	rows, err := sqlDB.Query(`SELECT name FROM sqlite_master WHERE type='trigger' AND name LIKE 'step_runs_cascade_delete_%'`)
	require.NoError(t, err)
	var trigs []string
	for rows.Next() {
		var name string
		require.NoError(t, rows.Scan(&name))
		trigs = append(trigs, name)
	}
	require.NoError(t, rows.Close())
	for _, trig := range trigs {
		_, err := sqlDB.Exec(`DROP TRIGGER IF EXISTS ` + quoteSQLiteIdent(trig))
		require.NoError(t, err)
	}
	_, err = sqlDB.Exec(`DROP TABLE IF EXISTS step_runs`)
	require.NoError(t, err)
}

func assertV38StepRunsShape(t *testing.T, sqlDB *sql.DB, master map[string]string) {
	t.Helper()
	var maxVer, colCount int
	require.NoError(t, sqlDB.QueryRow(`SELECT MAX(version) FROM schema_version`).Scan(&maxVer))
	assert.Equal(t, 38, maxVer)

	require.NoError(t, sqlDB.QueryRow(`SELECT COUNT(*) FROM pragma_table_info('step_runs')`).Scan(&colCount))
	assert.Equal(t, 20, colCount, "step_runs must have exactly 20 columns")

	tblSQL, ok := master["table:step_runs"]
	require.True(t, ok, "step_runs table must exist in sqlite_master")
	assert.Contains(t, tblSQL, "CHECK(result IN('running','succeeded','prework_failed','partway_failed'))")

	idx1, ok := master["index:idx_step_runs_entity_step"]
	require.True(t, ok, "idx_step_runs_entity_step must exist")
	assert.Contains(t, idx1, "ON step_runs(entity_type, entity_key, step)")

	idx2, ok := master["index:idx_step_runs_running_session"]
	require.True(t, ok, "idx_step_runs_running_session must exist")
	assert.Contains(t, idx2, "WHERE result = 'running'")

	for _, ent := range polymorphicCascadeEntities {
		key := "trigger:step_runs_cascade_delete_" + string(ent.entityType)
		_, exists := master[key]
		assert.True(t, exists, "missing cascade trigger %s", key)
	}
}

// TC-19a: Schema 37 -> 38 migration, fresh vs upgraded parity, health guards,
// idempotency, work_sessions/entity_history non-mutation, and rollback atomicity.
func TestTC19a_SchemaV38MigrationParityAndHealth(t *testing.T) {
	freshDB, err := InitImmediateDB(filepath.Join(t.TempDir(), "fresh-v38.db"))
	require.NoError(t, err)
	t.Cleanup(func() { _ = freshDB.Close() })
	freshMaster := readSQLiteMasterEntries(t, freshDB)
	assertV38StepRunsShape(t, freshDB, freshMaster)

	state, err := inspectSchemaHealth(freshDB)
	require.NoError(t, err)
	assert.False(t, state.needsRepair(), "fresh v38 must be healthy")
	require.NoError(t, CheckIntegrity(freshDB))

	t.Run("upgrade_via_ApplySchemaAndMigrations", func(t *testing.T) {
		verifyTC19aUpgrade(t, freshMaster, false)
	})
	t.Run("upgrade_via_ApplySchemaIfNeeded", func(t *testing.T) {
		verifyTC19aUpgrade(t, freshMaster, true)
	})
	t.Run("rollback_atomicity_on_mid_migration_error", testTC19aRollbackAtomicity)
	t.Run("health_detects_step_runs_column_drift", testTC19aHealthShapeDrift)
}

func verifyTC19aUpgrade(t *testing.T, freshMaster map[string]string, useIfNeeded bool) {
	t.Helper()
	upDB := openRawTempSQLite(t)
	seedPopulatedV37Fixture(t, upDB)

	if useIfNeeded {
		applied, err := ApplySchemaIfNeeded(upDB)
		require.NoError(t, err)
		assert.True(t, applied, "v37 DB must upgrade to v38")
	} else {
		require.NoError(t, ApplySchemaAndMigrations(upDB))
	}

	upMaster := readSQLiteMasterEntries(t, upDB)
	assertMasterMapsIdentical(t, freshMaster, upMaster)
	assertV38StepRunsShape(t, upDB, upMaster)
	assertIntegrityAndFKClean(t, upDB)

	// Negative case: work_sessions and entity_history must not be modified or backfilled.
	var wsCount, ehCount, srCount int
	require.NoError(t, upDB.QueryRow(`SELECT COUNT(*) FROM work_sessions`).Scan(&wsCount))
	require.NoError(t, upDB.QueryRow(`SELECT COUNT(*) FROM entity_history`).Scan(&ehCount))
	require.NoError(t, upDB.QueryRow(`SELECT COUNT(*) FROM step_runs`).Scan(&srCount))
	assert.Equal(t, 1, wsCount, "pre-existing work_sessions must remain untouched")
	assert.Equal(t, 1, ehCount, "pre-existing entity_history must remain untouched")
	assert.Equal(t, 0, srCount, "v38 migration must not backfill step_runs")

	// Idempotency and warm ApplySchemaIfNeeded check.
	require.NoError(t, ApplySchemaAndMigrations(upDB))
	appliedAgain, err := ApplySchemaIfNeeded(upDB)
	require.NoError(t, err)
	assert.False(t, appliedAgain, "healthy v38 must return applied=false")
}

func testTC19aRollbackAtomicity(t *testing.T) {
	dbPath := filepath.Join(t.TempDir(), "rollback-v38.db")
	seedDB := openRawTempSQLiteAtPath(t, dbPath)
	seedPopulatedV37Fixture(t, seedDB)
	require.NoError(t, seedDB.Close())

	injectErr := errors.New("injected v38 mid-migration failure")
	faultDB, _ := openInterceptedSQLite(t, dbPath, func(query string) error {
		if strings.Contains(query, "idx_step_runs_running_session") {
			return injectErr
		}
		return nil
	})

	err := ApplySchemaAndMigrations(faultDB)
	require.Error(t, err)
	assert.ErrorIs(t, err, injectErr)

	var maxVer int
	require.NoError(t, faultDB.QueryRow(`SELECT MAX(version) FROM schema_version`).Scan(&maxVer))
	assert.Equal(t, 37, maxVer, "failed v38 migration must leave schema_version at 37")

	exists, err := tableExists(faultDB, "step_runs")
	require.NoError(t, err)
	assert.False(t, exists, "failed v38 migration must roll back step_runs table creation")
}

func testTC19aHealthShapeDrift(t *testing.T) {
	sqlDB, err := InitImmediateDB(filepath.Join(t.TempDir(), "drift-v38.db"))
	require.NoError(t, err)
	t.Cleanup(func() { _ = sqlDB.Close() })

	// Replace step_runs with a drifted column nullability shape (attempt nullable).
	_, err = sqlDB.Exec(`DROP TABLE step_runs`)
	require.NoError(t, err)
	driftedDDL := strings.Replace(
		`CREATE TABLE step_runs (
			id INTEGER PRIMARY KEY AUTOINCREMENT, entity_type TEXT NOT NULL, entity_key TEXT NOT NULL,
			step TEXT NOT NULL, attempt INTEGER, launcher TEXT NOT NULL,
			requested_model TEXT NOT NULL DEFAULT '', reported_model TEXT NOT NULL DEFAULT '',
			model_class TEXT NOT NULL DEFAULT '', route_source TEXT NOT NULL, recorded_by TEXT NOT NULL,
			session_id TEXT NOT NULL DEFAULT '', run_id TEXT NOT NULL DEFAULT '',
			result TEXT NOT NULL DEFAULT 'running', failure_class TEXT NOT NULL DEFAULT '',
			output_tokens INTEGER, independence TEXT NOT NULL DEFAULT 'not_required',
			override_reason TEXT NOT NULL DEFAULT '', started_at TIMESTAMP NOT NULL DEFAULT CURRENT_TIMESTAMP,
			ended_at TIMESTAMP
		)`, "\n", " ", -1,
	)
	_, err = sqlDB.Exec(driftedDDL)
	require.NoError(t, err)

	state, err := inspectSchemaHealth(sqlDB)
	require.NoError(t, err)
	assert.True(t, state.driftedTableDDL, "health check must detect drifted step_runs table shape")
	assert.True(t, state.needsRepair())

	require.NoError(t, ApplySchemaAndMigrations(sqlDB))
	repaired, err := inspectSchemaHealth(sqlDB)
	require.NoError(t, err)
	assert.False(t, repaired.needsRepair(), "ApplySchemaAndMigrations must repair drifted step_runs shape")
}

// TC-19c: step_runs cascade delete triggers across all cascade-eligible entity types
// via real steprun.Repository, plus negative case verifying re-created entity keys
// inherit zero stale rows.
func TestTC19c_StepRunsCascadeDeleteAllEntityTypes(t *testing.T) {
	ctx := context.Background()
	sqlDB, err := InitImmediateDB(filepath.Join(t.TempDir(), "cascade-v38.db"))
	require.NoError(t, err)
	t.Cleanup(func() { _ = sqlDB.Close() })
	repo := steprun.NewRepository(dbconn.NewDB(sqlDB))

	groupA := seedNineEntities(t, sqlDB, "A")
	groupB := seedNineEntities(t, sqlDB, "B")
	idsA := make(map[string]int64, len(groupA))
	idsB := make(map[string]int64, len(groupB))
	for _, e := range groupA {
		idsA[e.entityType+":"+e.key] = seedStepRunRow(t, ctx, repo, e.entityType, e.key)
	}
	for _, e := range groupB {
		idsB[e.entityType+":"+e.key] = seedStepRunRow(t, ctx, repo, e.entityType, e.key)
	}

	for _, e := range groupA {
		_, delErr := sqlDB.Exec(`DELETE FROM `+e.table+` WHERE id = ?`, e.id)
		require.NoError(t, delErr, "delete parent %s (%s)", e.entityType, e.key)

		_, getErr := repo.GetByID(ctx, idsA[e.entityType+":"+e.key])
		require.ErrorIs(t, getErr, repoerr.ErrNotFound, "deleting %s %s must cascade-delete its step_runs rows", e.entityType, e.key)
	}

	// Unrelated group B rows must remain completely intact.
	for _, e := range groupB {
		got, getErr := repo.GetByID(ctx, idsB[e.entityType+":"+e.key])
		require.NoError(t, getErr, "unrelated %s %s step_runs row must survive", e.entityType, e.key)
		assert.Equal(t, strings.ToUpper(e.key), got.EntityKey)
	}

	// Negative case: re-creating a deleted entity key must not inherit stale step_runs rows.
	bugA := findSeededEntity(t, groupA, string(models.EntityTypeBug))
	_, err = sqlDB.Exec(`INSERT INTO bugs (key, title, status, severity) VALUES (?, 'Recreated Bug', 'reported', 'medium')`, bugA.key)
	require.NoError(t, err)
	var staleCount int
	require.NoError(t, sqlDB.QueryRow(
		`SELECT COUNT(*) FROM step_runs WHERE entity_type = 'bug' AND entity_key = ?`, bugA.key,
	).Scan(&staleCount))
	assert.Equal(t, 0, staleCount, "re-created key must inherit zero stale step_runs rows")
}

func seedStepRunRow(t *testing.T, ctx context.Context, repo *steprun.Repository, entityType, entityKey string) int64 {
	t.Helper()
	id, err := repo.Insert(ctx, &models.StepRun{
		EntityType:     models.EntityType(entityType),
		EntityKey:      entityKey,
		Step:           "development",
		Attempt:        1,
		Launcher:       "claude",
		RequestedModel: "sonnet",
		ModelClass:     "balanced",
		RouteSource:    "workflow_step",
		RecordedBy:     models.StepRunRecordedByRun,
		Result:         models.StepRunResultSucceeded,
		Independence:   models.StepRunIndependenceNotRequired,
	})
	require.NoError(t, err, "seed step_runs for %s %s", entityType, entityKey)
	return id
}

func findSeededEntity(t *testing.T, entities []seededEntity, entityType string) seededEntity {
	t.Helper()
	for _, e := range entities {
		if e.entityType == entityType {
			return e
		}
	}
	t.Fatalf("seeded entity type %q not found", entityType)
	return seededEntity{}
}

// TC-SR-03 (P1 exhaustiveness guard): models.AllStepRunResults(), live sqlite_master
// step_runs CHECK constraint, and models.StepRunAuthorClassification() must declare
// the exact same 4-element result set.
func TestTCSR03_StepRunsResultExhaustivenessGuard(t *testing.T) {
	sqlDB, err := InitImmediateDB(filepath.Join(t.TempDir(), "enum-guard.db"))
	require.NoError(t, err)
	t.Cleanup(func() { _ = sqlDB.Close() })

	var ddl string
	require.NoError(t, sqlDB.QueryRow(`SELECT sql FROM sqlite_master WHERE type='table' AND name='step_runs'`).Scan(&ddl))
	m := stepRunsCheckValuesRE.FindStringSubmatch(ddl)
	require.Len(t, m, 2, "step_runs DDL must contain CHECK(result IN (...)): %s", ddl)

	ddlSet := make(map[models.StepRunResult]bool)
	for _, raw := range strings.Split(m[1], ",") {
		val := strings.Trim(strings.TrimSpace(raw), "'")
		ddlSet[models.StepRunResult(val)] = true
	}

	allResults := models.AllStepRunResults()
	require.Len(t, allResults, 4, "AllStepRunResults must have exactly 4 closed values")
	modelSet := make(map[models.StepRunResult]bool, len(allResults))
	for _, r := range allResults {
		modelSet[r] = true
		assert.True(t, r.IsValid(), "result %q must be valid", r)
	}

	authorClass := models.StepRunAuthorClassification()
	require.Len(t, authorClass, 4, "StepRunAuthorClassification must map all 4 closed values explicitly")
	authorSet := make(map[models.StepRunResult]bool, len(authorClass))
	for r := range authorClass {
		authorSet[r] = true
	}

	assert.Equal(t, modelSet, ddlSet, "sqlite_master CHECK set must equal models.AllStepRunResults()")
	assert.Equal(t, modelSet, authorSet, "StepRunAuthorClassification keys must equal models.AllStepRunResults()")
	assert.True(t, authorClass[models.StepRunResultRunning])
	assert.True(t, authorClass[models.StepRunResultSucceeded])
	assert.True(t, authorClass[models.StepRunResultPartwayFailed])
	assert.False(t, authorClass[models.StepRunResultPreworkFailed])
}
