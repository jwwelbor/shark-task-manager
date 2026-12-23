package contracts

import (
	"context"
	"database/sql"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/jwwelbor/shark-task-manager/internal/cli"
	"github.com/jwwelbor/shark-task-manager/internal/db"
	"github.com/jwwelbor/shark-task-manager/internal/dbinit"
	"github.com/jwwelbor/shark-task-manager/internal/repository/dbconn"
	"github.com/jwwelbor/shark-task-manager/internal/services"
	viewerserver "github.com/jwwelbor/shark-task-manager/internal/viewer/server"
	"github.com/stretchr/testify/require"
)

func seedE44F02ExternalDepSprint(t *testing.T, sqlDB *sql.DB) {
	t.Helper()
	start := time.Date(2026, 6, 1, 0, 0, 0, 0, time.UTC)
	end := time.Date(2026, 6, 14, 0, 0, 0, 0, time.UTC)

	epicID := e43ExecID(t, sqlDB, `INSERT INTO epics (key, title, status, priority) VALUES ('E01', 'Epic 1', 'active', 'medium')`)
	featID := e43ExecID(t, sqlDB, `INSERT INTO features (epic_id, key, title, status) VALUES (?, 'E01-F01', 'Feature 1', 'active')`, epicID)
	extTaskID := e43ExecID(t, sqlDB, `INSERT INTO tasks (feature_id, key, title, status, size) VALUES (?, 'T-E01-F01-001', 'Completed prereq', 'completed', 3)`, featID)
	inSprintTaskID := e43ExecID(t, sqlDB, `INSERT INTO tasks (feature_id, key, title, status, size, depends_on) VALUES (?, 'T-E01-F01-002', 'Sprint task', 'todo', 5, '["T-E01-F01-001"]')`, featID)

	sprintID := e43ExecID(t, sqlDB,
		`INSERT INTO sprints (key, name, goal, start_date, end_date, status, slug, file_path) VALUES ('S001', 'Sprint 1', 'Goal', ?, ?, 'planning', 'sprint-1', '')`,
		dbconn.FormatTime(start), dbconn.FormatTime(end),
	)
	e43ExecID(t, sqlDB,
		`INSERT INTO sprint_assignments (sprint_id, entity_type, entity_id, assigned_at, sprint_order) VALUES (?, 'task', ?, ?, 1)`,
		sprintID, inSprintTaskID, dbconn.FormatTime(start),
	)
	e43F02InsertEH(t, sqlDB, "task", extTaskID, e43F02StrPtr("review"), "completed", dbconn.FormatTime(start.Add(-24*time.Hour)))
}

func writeE44F02ScopeFiles(t *testing.T, root string) {
	t.Helper()
	require.NoError(t, os.MkdirAll(filepath.Join(root, "docs"), 0o755))
	require.NoError(t, os.WriteFile(filepath.Join(root, "docs", "ok.md"), []byte("ok\n"), 0o644))
	require.NoError(t, os.WriteFile(filepath.Join(root, "main.go"), []byte("package main\n"), 0o644))
	require.NoError(t, os.WriteFile(filepath.Join(root, ".env"), []byte("SECRET=1\n"), 0o600))
}

// TestX15_F02_SprintViewerServicesOverV37 verifies E43 -> E44-F02 X-15
// consumer contracts and X-18 producer readiness on pure-Go SQLite with
// testDefaultExternalTaskLookupFromDB guaranteed nil.
func TestX15_F02_SprintViewerServicesOverV37(t *testing.T) {
	root, sqlDB := e43F02SetupCLIProject(t)
	seedE44F02ExternalDepSprint(t, sqlDB)
	writeE44F02ScopeFiles(t, root)

	repoDB, err := dbinit.Init(context.Background(), dbinit.Options{ProjectRoot: root})
	require.NoError(t, err)
	t.Cleanup(func() { _ = repoDB.Close() })

	var version int
	require.NoError(t, repoDB.QueryRowContext(context.Background(), "SELECT MAX(version) FROM schema_version").Scan(&version))
	require.Equal(t, db.CurrentSchemaVersion, version)

	readiness, err := cli.GetSprintService().GetSprintReadiness(context.Background(), "S001")
	require.NoError(t, err)
	require.Equal(t, 20, readiness.Factors[1].Score)

	linkRoot := filepath.Join(t.TempDir(), "viewer-link")
	require.NoError(t, os.Symlink(root, linkRoot))
	container, err := viewerserver.WireServicesWithConfig(repoDB, linkRoot)
	require.NoError(t, err)

	ctx := context.Background()
	assertE44F02ViewerReads(t, ctx, container.ViewerService)

	sp, err := container.ViewerService.SprintPlan(ctx, "S001")
	require.NoError(t, err)
	require.Equal(t, 20, sp.Readiness.Factors[1].Score)

	assertE44F02SharedFileScope(t, container.ViewerService, container.EditSvc)
}

func assertE44F02ViewerReads(t *testing.T, ctx context.Context, viewerSvc *services.ViewerService) {
	t.Helper()
	hier, err := viewerSvc.Hierarchy(ctx, services.HierarchyOptions{})
	require.NoError(t, err)
	require.Len(t, hier.Epics, 1)
	require.Equal(t, 2, hier.Epics[0].Features[0].TaskCount)

	hist, err := viewerSvc.History(ctx, "T-E01-F01-001")
	require.NoError(t, err)
	require.Len(t, hist.Records, 1)
	require.Equal(t, "completed", hist.Records[0].ToStatus)

	ft, err := viewerSvc.FeatureTasks(ctx, "E01-F01", services.FeatureTaskOptions{})
	require.NoError(t, err)
	require.Equal(t, 2, ft.Total)
}
