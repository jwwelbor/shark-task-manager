//go:build sqld

package db

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"testing"
	"time"

	_ "github.com/tursodatabase/libsql-client-go/libsql"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const sqldStartupTimeout = 10 * time.Second

func sqldFallbackPath() string {
	if home, err := os.UserHomeDir(); err == nil && home != "" {
		return filepath.Join(home, ".turso", "sqld")
	}
	return ""
}

var sqldTokenRedactRE = regexp.MustCompile(`(?i)(authorization["']?\s*[:=]\s*["']?(?:bearer|basic)\s+["']?|(?:auth[_-]?token|bearer|token)["']?\s*(?:[:=]\s*|\s+)["']?|authorization["']?\s*[:=]\s*["']?)[^\s&"',}]+`)

type safeLogBuffer struct {
	mu  sync.Mutex
	buf bytes.Buffer
}

func (b *safeLogBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.buf.Len() >= 8192 {
		return len(p), nil
	}
	return b.buf.Write(p)
}

func (b *safeLogBuffer) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return sqldTokenRedactRE.ReplaceAllString(b.buf.String(), "$1[REDACTED]")
}

func sqldSearchLocations(fallback string) string {
	if fallback != "" {
		return "SHARK_SQLD_BIN, " + fallback + ", PATH"
	}
	return "SHARK_SQLD_BIN, PATH"
}

func resolveSQLDBinary(t *testing.T) string {
	t.Helper()
	fallback := sqldFallbackPath()
	locs := sqldSearchLocations(fallback)
	if envBin := strings.TrimSpace(os.Getenv("SHARK_SQLD_BIN")); envBin != "" {
		info, err := os.Stat(envBin)
		if err != nil || info.IsDir() || info.Mode()&0o111 == 0 {
			t.Fatalf("SHARK_SQLD_BIN=%q is not executable (checked: %s)", envBin, locs)
		}
		return envBin
	}
	if fallback != "" {
		if info, err := os.Stat(fallback); err == nil && !info.IsDir() && info.Mode()&0o111 != 0 {
			return fallback
		}
	}
	if pathBin, err := exec.LookPath("sqld"); err == nil {
		return pathBin
	}
	t.Fatalf("sqld 0.24.32 binary not found (checked: %s)", locs)
	return ""
}

func reserveLoopbackPort(t *testing.T) int {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	require.NoError(t, err, "reserve ephemeral port for sqld")
	port := ln.Addr().(*net.TCPAddr).Port
	require.NoError(t, ln.Close())
	return port
}

func isolatedSQLDEnv() []string {
	blocked := map[string]bool{
		"SHARK_DB_BACKEND":    true,
		"SHARK_DB_URL":        true,
		"SHARK_DB_AUTH_TOKEN": true,
		"TURSO_DATABASE_URL":  true,
		"TURSO_AUTH_TOKEN":    true,
	}
	out := make([]string, 0, len(os.Environ()))
	for _, kv := range os.Environ() {
		key, _, _ := strings.Cut(kv, "=")
		if blocked[key] {
			continue
		}
		out = append(out, kv)
	}
	return out
}

func waitForSQLDHealth(t *testing.T, baseURL string, logs *safeLogBuffer, done <-chan struct{}, exitErr *error) {
	t.Helper()
	client := &http.Client{Timeout: 500 * time.Millisecond}
	ctx, cancel := context.WithTimeout(context.Background(), sqldStartupTimeout)
	defer cancel()
	ticker := time.NewTicker(50 * time.Millisecond)
	defer ticker.Stop()

	for {
		if resp, err := client.Get(baseURL + "/health"); err == nil {
			_ = resp.Body.Close() // best-effort close after health status read
			if resp.StatusCode == http.StatusOK {
				return
			}
		}
		select {
		case <-done:
			t.Fatalf("sqld exited early (%v):\n%s", *exitErr, logs.String())
		case <-ctx.Done():
			t.Fatalf("sqld health check timed out at %s:\n%s", baseURL, logs.String())
		case <-ticker.C:
		}
	}
}

func startEphemeralSQLD(t *testing.T) *sql.DB {
	t.Helper()
	bin := resolveSQLDBinary(t)
	port := reserveLoopbackPort(t)
	addr := fmt.Sprintf("127.0.0.1:%d", port)
	baseURL := "http://" + addr
	dbPath := filepath.Join(t.TempDir(), "test.db")

	ctx, cancel := context.WithCancel(context.Background())
	cmd := exec.CommandContext(ctx, bin, "--http-listen-addr", addr, "--db-path", dbPath)
	cmd.Env = isolatedSQLDEnv()
	logs := &safeLogBuffer{}
	cmd.Stdout = logs
	cmd.Stderr = logs

	require.NoError(t, cmd.Start(), "start sqld binary %s", bin)
	done := make(chan struct{})
	var exitErr error
	go func() {
		exitErr = cmd.Wait()
		close(done)
	}()
	t.Cleanup(func() {
		cancel()
		if cmd.Process != nil {
			_ = cmd.Process.Kill()
		}
		select {
		case <-done:
		case <-time.After(2 * time.Second):
		}
	})

	waitForSQLDHealth(t, baseURL, logs, done, &exitErr)

	sqlDB, err := sql.Open("libsql", baseURL)
	require.NoError(t, err, "open libsql connection to %s", baseURL)
	t.Cleanup(func() { _ = sqlDB.Close() })
	require.NoError(t, sqlDB.Ping(), "ping sqld at %s", baseURL)
	return sqlDB
}

func TestSQLD_TokenRedaction(t *testing.T) {
	buf := &safeLogBuffer{}
	raw := `Authorization: Bearer secret-jwt-123 {"Authorization": "Bearer json-bearer-456"} Authorization: Basic "dXNlcjpwYXNz" Bearer standalone-jwt-999 {"token":"json-sec"} authToken=abc auth_token standalone-tok-888`
	_, err := buf.Write([]byte(raw))
	require.NoError(t, err)
	out := buf.String()
	for _, secret := range []string{"secret-jwt-123", "json-bearer-456", "dXNlcjpwYXNz", "standalone-jwt-999", "json-sec", "abc", "standalone-tok-888"} {
		assert.NotContains(t, out, secret)
	}
	assert.Contains(t, out, "Authorization: Bearer [REDACTED]")
	assert.Contains(t, out, `"token":"[REDACTED]"`)
	assert.Contains(t, out, "authToken=[REDACTED]")
	assert.NotContains(t, out, "==[REDACTED]")
	assert.NotContains(t, out, `"=[REDACTED]"`)
}

func seedSQLDTask(t *testing.T, sqlDB *sql.DB) int64 {
	t.Helper()
	res, err := sqlDB.Exec(`INSERT INTO epics (key, title, status, priority) VALUES ('E01', 'Epic', 'active', 'medium')`)
	require.NoError(t, err)
	epicID, err := res.LastInsertId()
	require.NoError(t, err)

	res, err = sqlDB.Exec(`INSERT INTO features (epic_id, key, title, status) VALUES (?, 'E01-F01', 'Feature', 'active')`, epicID)
	require.NoError(t, err)
	featureID, err := res.LastInsertId()
	require.NoError(t, err)

	res, err = sqlDB.Exec(`INSERT INTO tasks (feature_id, key, title, status) VALUES (?, 'T-E01-F01-001', 'Task', 'development')`, featureID)
	require.NoError(t, err)
	taskID, err := res.LastInsertId()
	require.NoError(t, err)
	return taskID
}

func openFreshV37SQLD(t *testing.T) (*sql.DB, int64) {
	t.Helper()
	sqlDB := startEphemeralSQLD(t)
	require.NoError(t, ApplySchemaAndMigrations(sqlDB))
	return sqlDB, seedSQLDTask(t, sqlDB)
}

func assertMasterParity(t *testing.T, fresh, upgraded map[string]string) {
	t.Helper()
	assert.Equal(t, len(fresh), len(upgraded), "sqlite_master entry count mismatch between fresh v37 and upgraded v36")
	for k, freshSQL := range fresh {
		upSQL, ok := upgraded[k]
		if !ok {
			t.Errorf("upgraded v36 missing object %s", k)
			continue
		}
		assert.Equal(t, freshSQL, upSQL, "sqlite_master SQL mismatch for %s", k)
	}
	for k := range upgraded {
		if _, ok := fresh[k]; !ok {
			t.Errorf("upgraded v36 has unexpected extra object %s", k)
		}
	}
}

func TestSQLD_TC012_FreshVsUpgradedV36Parity(t *testing.T) {
	freshDB := startEphemeralSQLD(t)
	require.NoError(t, ApplySchemaAndMigrations(freshDB))
	freshEntries := readSQLiteMasterEntries(t, freshDB)
	assertLegacyObjectsAbsent(t, freshEntries)
	assertTaskHistoryAndEntityHistory(t, freshDB, freshEntries)
	assertCompatViewsAndChangeCardFKs(t, freshDB, freshEntries)

	upgradedDB := startEphemeralSQLD(t)
	seedPopulatedV36Fixture(t, upgradedDB)
	require.NoError(t, ApplySchemaAndMigrations(upgradedDB))

	upgradedEntries := readSQLiteMasterEntries(t, upgradedDB)
	assertLegacyObjectsAbsent(t, upgradedEntries)
	assertMasterParity(t, freshEntries, upgradedEntries)
	assertIntegrityAndFKClean(t, upgradedDB)

	var maxVer, thCount, ehBackfilled int
	require.NoError(t, upgradedDB.QueryRow(`SELECT MAX(version) FROM schema_version`).Scan(&maxVer))
	require.NoError(t, upgradedDB.QueryRow(`SELECT COUNT(*) FROM task_history`).Scan(&thCount))
	require.NoError(t, upgradedDB.QueryRow(`SELECT COUNT(*) FROM entity_history WHERE entity_type='task' AND rejection_reason='missing check'`).Scan(&ehBackfilled))
	assert.Equal(t, CurrentSchemaVersion, maxVer)
	assert.Equal(t, 2, thCount)
	assert.Equal(t, 1, ehBackfilled)

	applied, err := ApplySchemaIfNeeded(upgradedDB)
	require.NoError(t, err)
	assert.False(t, applied, "healthy upgraded v37 sqld DB should not trigger repair")
	require.NoError(t, ApplySchemaAndMigrations(upgradedDB))
	assert.Equal(t, int64(0), countUnmatchedTH(t, upgradedDB))
}

func TestSQLD_TC012_PolymorphicCascadeDeletes_AllNineTypes(t *testing.T) {
	sqlDB := startEphemeralSQLD(t)
	require.NoError(t, ApplySchemaAndMigrations(sqlDB))

	var trigCount, ccSprintTrig int
	require.NoError(t, sqlDB.QueryRow(`SELECT COUNT(*) FROM sqlite_master WHERE type='trigger' AND name LIKE '%_cascade_delete_%'`).Scan(&trigCount))
	assert.Equal(t, 80, trigCount)
	require.NoError(t, sqlDB.QueryRow(`SELECT COUNT(*) FROM sqlite_master WHERE type='trigger' AND name='sprint_assignments_cascade_delete_change_card'`).Scan(&ccSprintTrig))
	assert.Equal(t, 1, ccSprintTrig)

	docID, tagID := seedSharedDocAndTag(t, sqlDB)
	groupA, groupB := seedNineEntities(t, sqlDB, "A"), seedNineEntities(t, sqlDB, "B")
	for _, e := range groupA {
		seedChildRowsForEntity(t, sqlDB, e, docID, tagID, groupA[8].id)
	}
	for _, e := range groupB {
		seedChildRowsForEntity(t, sqlDB, e, docID, tagID, groupB[8].id)
	}
	deleteAndVerifyCascades(t, sqlDB, groupA, groupB)
}

func TestSQLD_TC012_ChangeCardsFKRebuildAndViewParity(t *testing.T) {
	sqlDB := startEphemeralSQLD(t)
	_, groupB := seedPopulatedV36Fixture(t, sqlDB)
	t1, t2 := seedChangeCardIsolationRows(t, sqlDB)
	_, err := sqlDB.Exec(`CREATE VIEW custom_cc_view AS SELECT id, key FROM change_cards`)
	require.NoError(t, err)

	require.NoError(t, ApplySchemaAndMigrations(sqlDB))
	assertChangeCardsSchemaAndViews(t, sqlDB)
	assertChangeCardFKDeleteIsolation(t, sqlDB, t1, t2)
	assertUpgradedViewerViewResolvesNineTypes(t, sqlDB, groupB)

	emptyTaskID := seedSQLDEmptyTask(t, sqlDB)
	var raw string
	require.NoError(t, sqlDB.QueryRow(`SELECT relationships_json FROM viewer_task_relationships WHERE task_id = ?`, emptyTaskID).Scan(&raw))
	var rels []map[string]string
	require.NoError(t, json.Unmarshal([]byte(raw), &rels))
	assert.Equal(t, "[]", raw)
	assert.Empty(t, rels)
}

func seedSQLDEmptyTask(t *testing.T, sqlDB *sql.DB) int64 {
	t.Helper()
	var featureID int64
	require.NoError(t, sqlDB.QueryRow(`SELECT id FROM features LIMIT 1`).Scan(&featureID))
	res, err := sqlDB.Exec(`INSERT INTO tasks (feature_id, key, title, status) VALUES (?, 'T-SQLD-EMPTY', 'Empty', 'todo')`, featureID)
	require.NoError(t, err)
	id, err := res.LastInsertId()
	require.NoError(t, err)
	return id
}

func TestSQLD_TC012_UnmatchedTaskHistoryQuery_Counterexamples(t *testing.T) {
	cases := append(tc007TransitionCases(), tc007BVAWindowCases()...)
	cases = append(cases, tc007EdgeCases()...)

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			sqlDB, taskID := openFreshV37SQLD(t)
			if tc.taskStatus != "" {
				_, err := sqlDB.Exec(`UPDATE tasks SET status = ? WHERE id = ?`, tc.taskStatus, taskID)
				require.NoError(t, err)
			}
			seedEH(t, sqlDB, taskID, tc.eh)
			seedTH(t, sqlDB, taskID, tc.th)

			assert.Equal(t, tc.wantUnmatched, countUnmatchedTH(t, sqlDB), "CTE count mismatch over sqld HTTP")
			assert.Equal(t, tc.wantUnmatched > 0, healthQueryReportsUnmigrated(t, sqlDB), "schemaHealthQuery mismatch over sqld HTTP")

			needed, err := hasUnmatchedTaskHistory(sqlDB)
			require.NoError(t, err)
			assert.Equal(t, tc.wantUnmatched > 0, needed)

			inserted, err := BackfillTaskHistoryToEntityHistory(sqlDB)
			require.NoError(t, err)
			assert.Equal(t, tc.wantUnmatched, inserted)
			assert.Equal(t, tc.wantTotalEH, countEntityHistoryTasks(t, sqlDB))
			assert.Equal(t, int64(0), countUnmatchedTH(t, sqlDB))

			retryInserted, err := BackfillTaskHistoryToEntityHistory(sqlDB)
			require.NoError(t, err)
			assert.Equal(t, int64(0), retryInserted)

			if tc.verify != nil {
				tc.verify(t, sqlDB, taskID)
			}
		})
	}
}

func TestSQLD_TC012_DualReconciliationSeamsAndMissingTables(t *testing.T) {
	t.Run("ApplySchemaIfNeeded_repairs_history_drift", func(t *testing.T) {
		sqlDB, taskID := openFreshV37SQLD(t)
		seedTH(t, sqlDB, taskID, []thSeed{{oldStatus: ns("todo"), newStatus: "development", timestamp: "2026-12-22 04:00:00"}})
		applied, err := ApplySchemaIfNeeded(sqlDB)
		require.NoError(t, err)
		assert.True(t, applied)
		assert.Equal(t, int64(0), countUnmatchedTH(t, sqlDB))
		assert.Equal(t, 1, countEntityHistoryTasks(t, sqlDB))
	})
	t.Run("ApplySchemaAndMigrations_repairs_history_drift", func(t *testing.T) {
		sqlDB, taskID := openFreshV37SQLD(t)
		seedTH(t, sqlDB, taskID, []thSeed{{oldStatus: ns("todo"), newStatus: "development", timestamp: "2026-12-22 04:01:00"}})
		require.NoError(t, ApplySchemaAndMigrations(sqlDB))
		assert.Equal(t, int64(0), countUnmatchedTH(t, sqlDB))
		assert.Equal(t, 1, countEntityHistoryTasks(t, sqlDB))
	})
	for _, missingTable := range []string{"task_history", "entity_history", "tasks"} {
		t.Run("missing_table_"+missingTable, func(t *testing.T) {
			sqlDB, _ := openFreshV37SQLD(t)
			_, err := sqlDB.Exec(`DROP TABLE ` + missingTable)
			require.NoError(t, err)

			rows, rawErr := sqlDB.Query(schemaHealthQuery)
			if rows != nil {
				_ = rows.Close()
			}
			require.Error(t, rawErr)
			assert.Contains(t, strings.ToLower(rawErr.Error()), "no such table: ")

			needs, err := needsSchemaRepair(sqlDB)
			require.NoError(t, err)
			assert.True(t, needs)

			applied, err := ApplySchemaIfNeeded(sqlDB)
			require.NoError(t, err)
			assert.True(t, applied)
			exists, err := tableExists(sqlDB, missingTable)
			require.NoError(t, err)
			assert.True(t, exists)
		})
	}
}

func TestSQLD_TC_F02_018_L4SameSecondRollback(t *testing.T) {
	runTCF02018L4SameSecondRollbackCheck(t, startEphemeralSQLD)
}

func TestSQLD_TC_F02_019_L3ClockAheadCreation(t *testing.T) {
	runTCF02019L3ClockAheadCreationCheck(t, startEphemeralSQLD)
}
