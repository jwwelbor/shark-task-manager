//go:build sqld

package contracts

import (
	"bytes"
	"context"
	"database/sql"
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

	"github.com/jwwelbor/shark-task-manager/internal/cli"
	"github.com/jwwelbor/shark-task-manager/internal/config"
	"github.com/jwwelbor/shark-task-manager/internal/db"
	"github.com/jwwelbor/shark-task-manager/internal/dbinit"
	"github.com/jwwelbor/shark-task-manager/internal/models"
	"github.com/jwwelbor/shark-task-manager/internal/repository"
	"github.com/jwwelbor/shark-task-manager/internal/repository/dbconn"
	ehrepo "github.com/jwwelbor/shark-task-manager/internal/repository/entityhistory"
	epicrepo "github.com/jwwelbor/shark-task-manager/internal/repository/epic"
	featurerepo "github.com/jwwelbor/shark-task-manager/internal/repository/feature"
	noterepo "github.com/jwwelbor/shark-task-manager/internal/repository/note"
	"github.com/jwwelbor/shark-task-manager/internal/repository/sprint"
	taskrepo "github.com/jwwelbor/shark-task-manager/internal/repository/task"
	"github.com/jwwelbor/shark-task-manager/internal/repository/templateenrich"
)

const contractSQLDStartupTimeout = 10 * time.Second

var contractSQLDTokenRedactRE = regexp.MustCompile(`(?i)(authorization["']?\s*[:=]\s*["']?(?:bearer|basic)\s+["']?|(?:auth[_-]?token|bearer|token)["']?\s*(?:[:=]\s*|\s+)["']?|authorization["']?\s*[:=]\s*["']?)[^\s&"',}]+`)

type contractSQLDLogBuf struct {
	mu  sync.Mutex
	buf bytes.Buffer
}

func (b *contractSQLDLogBuf) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.buf.Len() >= 8192 {
		return len(p), nil
	}
	return b.buf.Write(p)
}

func (b *contractSQLDLogBuf) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return contractSQLDTokenRedactRE.ReplaceAllString(b.buf.String(), "$1[REDACTED]")
}

func isExecutableFile(path string) bool {
	info, err := os.Stat(path)
	return err == nil && !info.IsDir() && info.Mode()&0o111 != 0
}

func resolveContractSQLDBin(t *testing.T) string {
	t.Helper()
	if envBin := strings.TrimSpace(os.Getenv("SHARK_SQLD_BIN")); envBin != "" {
		if !isExecutableFile(envBin) {
			t.Fatalf("SHARK_SQLD_BIN=%q is not executable", envBin)
		}
		return envBin
	}
	if home, err := os.UserHomeDir(); err == nil && home != "" {
		cand := filepath.Join(home, ".turso", "sqld")
		if isExecutableFile(cand) {
			return cand
		}
	}
	if pathBin, err := exec.LookPath("sqld"); err == nil {
		return pathBin
	}
	t.Fatalf("sqld 0.24.32 binary not found (checked SHARK_SQLD_BIN, ~/.turso/sqld, PATH)")
	return ""
}

func reserveContractSQLDPort(t *testing.T) int {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	require.NoError(t, err)
	port := ln.Addr().(*net.TCPAddr).Port
	require.NoError(t, ln.Close())
	return port
}

func waitContractSQLDHealth(t *testing.T, baseURL string, logs *contractSQLDLogBuf, done <-chan struct{}, exitErr *error) {
	t.Helper()
	client := &http.Client{Timeout: 500 * time.Millisecond}
	ctx, cancel := context.WithTimeout(context.Background(), contractSQLDStartupTimeout)
	defer cancel()
	ticker := time.NewTicker(50 * time.Millisecond)
	defer ticker.Stop()
	for {
		if resp, err := client.Get(baseURL + "/health"); err == nil {
			_ = resp.Body.Close()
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

func startContractSQLD(t *testing.T) (*sql.DB, string) {
	t.Helper()
	e43F02ClearDBEnv(t)
	bin := resolveContractSQLDBin(t)
	port := reserveContractSQLDPort(t)
	addr := fmt.Sprintf("127.0.0.1:%d", port)
	baseURL := "http://" + addr
	libsqlURL := fmt.Sprintf("libsql://%s?tls=0", addr)
	dbPath := filepath.Join(t.TempDir(), "contract.db")

	ctx, cancel := context.WithCancel(context.Background())
	cmd := exec.CommandContext(ctx, bin, "--http-listen-addr", addr, "--db-path", dbPath)
	cmd.Env = isolatedContractSQLDEnv()
	logs := &contractSQLDLogBuf{}
	cmd.Stdout, cmd.Stderr = logs, logs
	require.NoError(t, cmd.Start())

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

	waitContractSQLDHealth(t, baseURL, logs, done, &exitErr)
	sqlDB, err := sql.Open("libsql", baseURL)
	require.NoError(t, err)
	t.Cleanup(func() { _ = sqlDB.Close() })
	require.NoError(t, sqlDB.Ping())
	return sqlDB, libsqlURL
}

func isolatedContractSQLDEnv() []string {
	out := make([]string, 0, len(os.Environ()))
	blocked := make(map[string]bool, len(e43F02DBEnvVars))
	for _, k := range e43F02DBEnvVars {
		blocked[k] = true
	}
	for _, kv := range os.Environ() {
		key, _, _ := strings.Cut(kv, "=")
		if !blocked[key] {
			out = append(out, kv)
		}
	}
	return out
}

func writeSQLDSharkConfig(t *testing.T, libsqlURL string, skipMigrations bool) string {
	t.Helper()
	dir := t.TempDir()
	cfg := fmt.Sprintf(`{"database":{"backend":"turso","url":%q,"skip_migrations":%t}}`, libsqlURL, skipMigrations)
	require.NoError(t, os.WriteFile(filepath.Join(dir, ".sharkconfig.json"), []byte(cfg), 0o644))
	return dir
}

// TestSQLD_E43F02_DBInitStartupReconciliation verifies AC-03 / TC-F02-010 /
// TC-F02-011 end-to-end through dbinit.Init against live ephemeral sqld 0.24.32.
func TestSQLD_E43F02_DBInitStartupReconciliation(t *testing.T) {
	ctx := context.Background()
	for _, tc := range []struct {
		name           string
		skipMigrations bool
	}{
		{"skip_migrations_false", false},
		{"skip_migrations_true", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			sqlDB, libsqlURL := startContractSQLD(t)
			require.NoError(t, db.ApplySchemaAndMigrations(sqlDB))
			taskID := e43F02SeedInterveningLegacyTH(t, sqlDB)
			assert.Equal(t, 4, e43Count(t, sqlDB, `SELECT COUNT(*) FROM (`+db.UnmatchedTaskHistoryQuery+`)`))

			projectRoot := writeSQLDSharkConfig(t, libsqlURL, tc.skipMigrations)
			repoDB, err := dbinit.Init(ctx, dbinit.Options{ProjectRoot: projectRoot})
			require.NoError(t, err)
			e43F02AssertReconciled(t, repoDB.DB, taskID)
			require.NoError(t, repoDB.Close())

			// Second dbinit.Init must be idempotent (0 duplicates inserted).
			repoDB2, err := dbinit.Init(ctx, dbinit.Options{ProjectRoot: projectRoot})
			require.NoError(t, err)
			defer func() { _ = repoDB2.Close() }()
			e43F02AssertReconciled(t, repoDB2.DB, taskID)
		})
	}
}

func assertSQLDTaskForcedAndCascades(t *testing.T, ctx context.Context, repoDB *repository.DB, projectRoot string) {
	t.Helper()
	sqlDB := repoDB.DB
	conn := dbconn.NewDB(sqlDB)
	epicID := e43ExecID(t, sqlDB, `INSERT INTO epics (key, title, status, priority) VALUES ('E10', 'SQLD Epic', 'active', 'medium')`)
	featID := e43ExecID(t, sqlDB, `INSERT INTO features (epic_id, key, title, status) VALUES (?, 'E10-F01', 'SQLD Feature', 'active')`, epicID)
	taskID := e43ExecID(t, sqlDB, `INSERT INTO tasks (feature_id, key, title, status) VALUES (?, 'T-E10-F01-001', 'SQLD Task', 'todo')`, featID)

	taskRepo := taskrepo.NewTaskRepository(conn)
	note := "sqld override"
	require.NoError(t, taskRepo.UpdateStatus(ctx, taskID, "in_progress", nil, &note))
	require.NoError(t, taskRepo.UpdateStatusForced(ctx, taskID, "completed", nil, &note, nil, nil, true))

	e43F02ResetCLIAtDir(t, projectRoot)
	byKey, err := cli.GetTaskServiceWithHistory().GetTaskHistory(ctx, "T-E10-F01-001")
	require.NoError(t, err)
	require.Len(t, byKey, 2)
	assert.False(t, byKey[0].Forced)
	assert.True(t, byKey[1].Forced)

	byEntity, err := ehrepo.NewEntityHistoryRepository(conn).ListByEntity(ctx, models.EntityTypeTask, taskID)
	require.NoError(t, err)
	require.Len(t, byEntity, 2)
	assert.True(t, byEntity[0].Forced)

	featRepo := featurerepo.NewFeatureRepository(conn)
	require.NoError(t, featRepo.CascadeStatusToTasks(ctx, featID, models.TaskStatus("blocked")))
	epicRepo := epicrepo.NewEpicRepository(conn)
	require.NoError(t, epicRepo.CascadeStatusToFeaturesAndTasks(ctx, epicID, models.FeatureStatus("completed"), models.TaskStatus("completed")))
	assert.Equal(t, 4, e43Count(t, sqlDB, `SELECT COUNT(*) FROM entity_history WHERE entity_type='task' AND entity_id=?`, taskID))
	assert.Equal(t, 0, e43Count(t, sqlDB, `SELECT COUNT(*) FROM task_history`))
}

func assertSQLDEnrichNoteRemapAndAnalytics(t *testing.T, ctx context.Context, repoDB *repository.DB, libsqlURL string) {
	t.Helper()
	sqlDB := repoDB.DB
	conn := dbconn.NewDB(sqlDB)

	// Zero-struct exemption on missing task ID (I-04).
	missing, err := templateenrich.NewTemplateEnrichmentRepository(conn).GetTaskEnrichment(ctx, 999999)
	require.NoError(t, err)
	assert.Equal(t, config.TemplateEnrichmentData{}, *missing)

	// Seed mixed-entity sprint with overlapping id=1 plus legacy empty from_status.
	var featID int64
	require.NoError(t, sqlDB.QueryRow(`SELECT id FROM features LIMIT 1`).Scan(&featID))
	assert.Equal(t, int64(1), e43CountInt64(t, sqlDB, `SELECT id FROM tasks WHERE id = 1`))
	e43ExecID(t, sqlDB, `INSERT INTO bugs (id, key, title, status, severity, size) VALUES (1, 'B001', 'Bug 1', 'completed', 'medium', 3)`)
	e43ExecID(t, sqlDB, `INSERT INTO change_cards (id, key, title, status, size) VALUES (1, 'CC-001', 'Change 1', 'completed', 2)`)
	e43ExecID(t, sqlDB, `INSERT INTO tech_debts (id, key, title, status, size) VALUES (1, 'TD-001', 'TD 1', 'resolved', 8)`)

	start := time.Date(2026, 5, 1, 0, 0, 0, 0, time.UTC)
	end := time.Date(2026, 5, 15, 0, 0, 0, 0, time.UTC)
	sprintID := e43ExecID(t, sqlDB,
		`INSERT INTO sprints (key, name, goal, start_date, end_date, status, slug, file_path) VALUES ('S-SQLD', 'SQLD', 'G', ?, ?, 'completed', 's-sqld', '')`,
		dbconn.FormatTime(start), dbconn.FormatTime(end))
	for _, et := range []string{"task", "bug", "change_card", "tech_debt"} {
		e43ExecID(t, sqlDB, `INSERT INTO sprint_assignments (sprint_id, entity_type, entity_id, assigned_at) VALUES (?, ?, 1, ?)`, sprintID, et, dbconn.FormatTime(start))
	}
	e43ExecID(t, sqlDB, `DELETE FROM entity_history WHERE entity_type='task' AND entity_id=1`)
	e43F02InsertEH(t, sqlDB, "task", 1, e43F02StrPtr(""), "development", dbconn.FormatTime(start.Add(-48*time.Hour)))
	e43F02SeedMixedCycleTimelines(t, sqlDB, start)

	sRepo := sprint.NewSprintAnalyticsRepository(conn)
	events, err := sRepo.GetCompletionEvents(ctx, sprintID, start, end)
	require.NoError(t, err)
	gotTypes := make(map[string]bool)
	for _, ev := range events {
		gotTypes[ev.EntityType] = true
		assert.NotEqual(t, "change", ev.EntityType)
	}
	for _, want := range []string{"task", "bug", "change_card", "tech_debt"} {
		assert.True(t, gotTypes[want], "missing completion event type %s on sqld", want)
	}

	phases, err := sRepo.GetCycleTimeByPhase(ctx, sprintID)
	require.NoError(t, err)
	require.Len(t, phases, 2, "legacy empty from_status must not produce blank phase on sqld")
	assert.Equal(t, "development", phases[0].Phase)
	assert.InDelta(t, 4.0, phases[0].AverageDays, 1e-6)
	assert.Equal(t, "review", phases[1].Phase)
	assert.InDelta(t, 5.0, phases[1].AverageDays, 1e-6)

	assertSQLDNoteRemapAndReaderOrder(t, ctx, sqlDB, featID, libsqlURL)
}

func e43CountInt64(t *testing.T, sqlDB *sql.DB, query string, args ...any) int64 {
	t.Helper()
	var n int64
	require.NoError(t, sqlDB.QueryRow(query, args...).Scan(&n))
	return n
}

func assertSQLDNoteRemapAndReaderOrder(t *testing.T, ctx context.Context, sqlDB *sql.DB, featID int64, libsqlURL string) {
	t.Helper()
	tid := e43ExecID(t, sqlDB, `INSERT INTO tasks (feature_id, key, title, status) VALUES (?, 'T-E10-F01-002', 'SQLD Remap', 'development')`, featID)
	ehID := e43ExecID(t, sqlDB, `INSERT INTO entity_history (entity_type, entity_id, from_status, to_status, changed_at) VALUES ('task', ?, 'review', 'development', '2026-12-22 10:00:03')`, tid)
	e43ExecID(t, sqlDB, `INSERT INTO entity_notes (entity_type, entity_id, note_type, content, metadata) VALUES ('task', ?, 'rejection', 'sqld rej', ?)`,
		tid, fmt.Sprintf(`{"history_id":%d,"from_status":"review","to_status":"development"}`, ehID))
	e43ExecID(t, sqlDB, `INSERT INTO task_history (task_id, old_status, new_status, timestamp) VALUES (?, NULL, 'draft', '2026-12-22 10:00:01')`, tid)

	projectRoot := writeSQLDSharkConfig(t, libsqlURL, true)
	reopened, err := dbinit.Init(ctx, dbinit.Options{ProjectRoot: projectRoot})
	require.NoError(t, err)
	defer func() { _ = reopened.Close() }()

	var newEHID int64
	require.NoError(t, reopened.DB.QueryRow(`SELECT id FROM entity_history WHERE entity_type='task' AND entity_id=? AND from_status='review' AND to_status='development'`, tid).Scan(&newEHID))
	require.NotEqual(t, ehID, newEHID)

	rejs, err := noterepo.NewEntityNoteRepository(dbconn.NewDB(reopened.DB)).GetRejectionHistory(ctx, models.EntityTypeTask, tid)
	require.NoError(t, err)
	require.Len(t, rejs, 1)
	assert.Equal(t, newEHID, rejs[0].HistoryID)

	enrich, err := templateenrich.NewTemplateEnrichmentRepository(dbconn.NewDB(reopened.DB)).GetTaskEnrichment(ctx, tid)
	require.NoError(t, err)
	assert.Equal(t, "review", enrich.PreviousStatus)
}

// TestSQLD_E43F02_RuntimeRepositoriesParity exercises changed F02 repositories
// (Task, TaskHistory, Epic/Feature cascades, TemplateEnrichment, EntityNote,
// and SprintAnalytics) through dbinit.Init against live ephemeral sqld 0.24.32.
func TestSQLD_E43F02_RuntimeRepositoriesParity(t *testing.T) {
	ctx := context.Background()
	_, libsqlURL := startContractSQLD(t)
	projectRoot := writeSQLDSharkConfig(t, libsqlURL, false)
	repoDB, err := dbinit.Init(ctx, dbinit.Options{ProjectRoot: projectRoot})
	require.NoError(t, err)
	defer func() { _ = repoDB.Close() }()

	assertSQLDTaskForcedAndCascades(t, ctx, repoDB, projectRoot)
	assertSQLDEnrichNoteRemapAndAnalytics(t, ctx, repoDB, libsqlURL)
}
