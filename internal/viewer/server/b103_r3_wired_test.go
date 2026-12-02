package server_test

import (
	"context"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/jwwelbor/shark-task-manager/internal/config"
	"github.com/jwwelbor/shark-task-manager/internal/db"
	"github.com/jwwelbor/shark-task-manager/internal/models"
	"github.com/jwwelbor/shark-task-manager/internal/repository"
	"github.com/jwwelbor/shark-task-manager/internal/sharkdata"
	viewerserver "github.com/jwwelbor/shark-task-manager/internal/viewer/server"
	"github.com/jwwelbor/shark-task-manager/internal/workflow"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestB103_A8_WiredResearchPathIsPrivate(t *testing.T) {
	for _, row := range []struct{ entity, table, key, target string }{
		{"epic", "epics", "E01", "design"},
		{"feature", "features", "E02-F02", "specification"},
	} {
		t.Run(row.entity, func(t *testing.T) {
			s := startRejectionServer(t)
			outside := t.TempDir()
			rel, err := filepath.Rel(s.root, filepath.Join(outside, "entity.md"))
			require.NoError(t, err)
			require.False(t, filepath.IsLocal(rel))
			for _, absolute := range []bool{false, true} {
				path := rel
				if absolute {
					path = string(filepath.Separator) + rel
				}
				_, err = s.db.Exec("UPDATE "+row.table+" SET file_path=? WHERE key=?", path, row.key)
				require.NoError(t, err)
				for _, malformed := range []bool{false, true} {
					report := filepath.Join(outside, "research-report.md")
					if malformed {
						require.NoError(t, os.WriteFile(report, []byte("---\nresearch_schema: 2\nrigor: PRIVATE-B103-REASON\ncategories: [backend]\nrelated_work: false\n---\n"), 0600))
					} else {
						removeReportIfPresent(t, report)
					}
					before := s.statuses(t)
					for _, prefix := range rejectionPrefixes {
						code, message := s.transition(t, prefix+"/"+row.table+"/"+row.key, row.target)
						assert.Equal(t, http.StatusUnprocessableEntity, code)
						assert.Equal(t, "Research report is missing or invalid; inspect the entity research report and correct its contents.", message)
						assert.NotContains(t, message, "PRIVATE-B103")
						assert.Equal(t, before, s.statuses(t))
					}
				}
			}
		})
	}
}

func TestB103_A10_WiredHistoryValueIsPrivate(t *testing.T) {
	for _, column := range []string{"from_status", "to_status"} {
		t.Run(column, func(t *testing.T) {
			s := startRejectionServer(t)
			_, err := s.db.Exec("UPDATE entity_history SET "+column+"=? WHERE entity_type='feature' AND entity_id=3", "PRIVATE-B103-HISTORY")
			require.NoError(t, err)
			before := s.statuses(t)
			for _, prefix := range rejectionPrefixes {
				code, message := s.transition(t, prefix+"/features/E02-F03", "active")
				assert.Equal(t, http.StatusUnprocessableEntity, code)
				assert.Equal(t, "Parking resume is unresolved; inspect shark status history and correct the history or use --force with --reason.", message)
				assert.NotContains(t, message, "PRIVATE-B103")
				assert.Equal(t, before, s.statuses(t))
			}
		})
	}
}

func TestB103_A9_PreReadyFailureAllowsCleanup(t *testing.T) {
	root := t.TempDir()
	sqlDB, err := db.InitDB(filepath.Join(root, "failure.db"))
	require.NoError(t, err)
	database := repository.NewDB(sqlDB)
	t.Cleanup(func() { require.NoError(t, database.Close()) })
	ready := make(chan struct{})
	p := launchRejectionServer(viewerserver.Options{Addr: "invalid:address:port", DB: database, ProjectRoot: root, Ready: ready})
	select {
	case <-p.done:
		require.Error(t, p.err)
	case <-ready:
		t.Fatal("unexpected ready signal")
	case <-time.After(5 * time.Second):
		t.Fatal("server did not report startup failure")
	}
	stopped := make(chan error, 1)
	go func() { stopped <- p.stop() }()
	select {
	case err := <-stopped:
		require.Error(t, err)
	case <-time.After(5 * time.Second):
		t.Fatal("cleanup blocked after failure was observed")
	}
}

func TestB103_A10_WiredInvalidStatusIsPrivate(t *testing.T) {
	s := startRejectionServer(t)
	_, err := s.db.Exec("UPDATE tasks SET status=? WHERE key=?", "PRIVATE-B103-STATUS", "T-E02-F01-001")
	require.NoError(t, err)
	before := s.statuses(t)
	for _, prefix := range rejectionPrefixes {
		code, message := s.transition(t, prefix+"/tasks/T-E02-F01-001", "development")
		assert.Equal(t, http.StatusUnprocessableEntity, code)
		assert.Equal(t, "Transition is not allowed; inspect the entity status and available transitions.", message)
		assert.NotContains(t, message, "PRIVATE-B103")
		assert.Equal(t, before, s.statuses(t))
	}
}

func TestB103_A10_WiredInvalidTargetIsPrivate(t *testing.T) {
	s := startRejectionServer(t)
	before := s.statuses(t)
	for _, prefix := range rejectionPrefixes {
		code, message := s.transition(t, prefix+"/tasks/T-E02-F01-001", "PRIVATE-B103-TARGET")
		assert.Equal(t, http.StatusUnprocessableEntity, code)
		assert.Equal(t, "Transition is not allowed; inspect the entity status and available transitions.", message)
		assert.NotContains(t, message, "PRIVATE-B103")
		assert.Equal(t, before, s.statuses(t))
	}
}

func TestB103_A10_WiredParkingTargetIsPrivate(t *testing.T) {
	config.ClearWorkflowCache()
	t.Cleanup(config.ClearWorkflowCache)
	root := t.TempDir()
	original, err := sharkdata.ReadEmbedded("workflow/feature.yaml")
	require.NoError(t, err)
	changed := strings.Replace(string(original), "    prompt: feature/blocked.md\n", "    prompt: feature/blocked.md\n    outcomes: {pass: PRIVATE-B103-PARK, fail: research}\n", 1)
	changed += "  PRIVATE-B103-PARK:\n    phase: execution\n    action: pause\n"
	path := filepath.Join(root, "shark-data/workflow/feature.yaml")
	require.NoError(t, os.MkdirAll(filepath.Dir(path), 0700))
	require.NoError(t, os.WriteFile(path, []byte(changed), 0600))
	require.NoError(t, os.WriteFile(filepath.Join(root, ".sharkconfig.json"), []byte(`{"workflow_config":"shark-data/workflow"}`), 0600))
	require.Contains(t, workflow.NewService(root).ForLevel(workflow.LevelFeature).GetValidTransitions("blocked"), "PRIVATE-B103-PARK")
	sqlDB, err := db.InitDB(filepath.Join(root, "parking.db"))
	require.NoError(t, err)
	database := repository.NewDB(sqlDB)
	t.Cleanup(func() { require.NoError(t, database.Close()) })
	_, err = database.Exec(rejectionSeed)
	require.NoError(t, err)
	parked := "research"
	require.NoError(t, repository.NewEntityHistoryRepository(database).Create(context.Background(), &models.EntityHistory{
		EntityType: models.EntityTypeFeature, EntityID: 3, FromStatus: &parked, ToStatus: "blocked", ChangedAt: time.Now(),
	}))
	s := &rejectionServer{base: serveRejections(t, database, root), root: root, db: database}
	before := s.statuses(t)
	for _, prefix := range rejectionPrefixes {
		code, message := s.transition(t, prefix+"/features/E02-F03", "PRIVATE-B103-PARK")
		assert.Equal(t, http.StatusUnprocessableEntity, code)
		assert.Equal(t, "Parking exit is not allowed; use shark status advance to resume or use --force with --reason.", message)
		assert.NotContains(t, message, "PRIVATE-B103")
		assert.Equal(t, before, s.statuses(t))
	}
}

func removeReportIfPresent(t *testing.T, path string) {
	t.Helper()
	err := os.Remove(path)
	if err != nil && !os.IsNotExist(err) {
		require.NoError(t, err)
	}
}
