package server_test

// B103 A5: the wired server reports a transition rejection to HTTP and viewer
// callers as 422 with the remedy text, and keeps infrastructure faults generic.

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"path/filepath"
	"testing"
	"time"

	"github.com/jwwelbor/shark-task-manager/internal/config"
	"github.com/jwwelbor/shark-task-manager/internal/db"
	"github.com/jwwelbor/shark-task-manager/internal/models"
	"github.com/jwwelbor/shark-task-manager/internal/repository"
	viewerserver "github.com/jwwelbor/shark-task-manager/internal/viewer/server"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const rejectionSeed = `
INSERT INTO epics (id, key, title, status, priority, file_path) VALUES
  (1, 'E01', 'Research epic', 'research', 'high', 'docs/plan/E01/epic.md'),
  (2, 'E02', 'Draft epic', 'draft', 'high', 'docs/plan/E02/epic.md');
INSERT INTO features (id, epic_id, key, title, status, file_path) VALUES
  (1, 2, 'E02-F01', 'Draft feature', 'draft', 'docs/plan/E02/E02-F01/feature.md'),
  (2, 2, 'E02-F02', 'Research feature', 'research', 'docs/plan/E02/E02-F02/feature.md'),
  (3, 2, 'E02-F03', 'Parked feature', 'blocked', 'docs/plan/E02/E02-F03/feature.md'),
  (4, 2, 'E02-F04', 'Parked without history', 'blocked', 'docs/plan/E02/E02-F04/feature.md');
INSERT INTO tasks (feature_id, key, title, status, priority, agent_type) VALUES
  (1, 'T-E02-F01-001', 'Draft task', 'draft', 5, 'general');`

var rejectionPrefixes = []string{"/api/v1", "/api/v1/viewer"}

type rejectionServer struct {
	base, root string
	db         *repository.DB
}

// startRejectionServer serves a seeded temporary project with default workflows.
func startRejectionServer(t *testing.T) *rejectionServer {
	t.Helper()
	config.ClearWorkflowCache()
	t.Cleanup(config.ClearWorkflowCache)
	root := t.TempDir()
	sqlDB, err := db.InitDB(filepath.Join(root, "rejection.db"))
	require.NoError(t, err)
	database := repository.NewDB(sqlDB)
	t.Cleanup(func() { require.NoError(t, database.Close()) })
	_, err = database.Exec(rejectionSeed)
	require.NoError(t, err)
	parked := "research"
	require.NoError(t, repository.NewEntityHistoryRepository(database).Create(context.Background(), &models.EntityHistory{
		EntityType: models.EntityTypeFeature, EntityID: 3, FromStatus: &parked, ToStatus: "blocked", ChangedAt: time.Now(),
	}))
	return &rejectionServer{base: serveRejections(t, database, root), root: root, db: database}
}

type rejectionServerProcess struct {
	done   chan struct{}
	err    error
	cancel context.CancelFunc
}

func launchRejectionServer(opts viewerserver.Options) *rejectionServerProcess {
	ctx, cancel := context.WithCancel(context.Background())
	p := &rejectionServerProcess{done: make(chan struct{}), cancel: cancel}
	go func() { defer close(p.done); p.err = viewerserver.StartServer(ctx, opts) }()
	return p
}

func (p *rejectionServerProcess) stop() error {
	p.cancel()
	<-p.done
	return p.err
}

func serveRejections(t *testing.T, database *repository.DB, root string) string {
	t.Helper()
	ln := listenRandom(t)
	ready := make(chan struct{})
	p := launchRejectionServer(viewerserver.Options{Listener: ln, DB: database, ProjectRoot: root, Ready: ready})
	t.Cleanup(func() { require.NoError(t, p.stop()) })
	select {
	case <-ready:
	case <-p.done:
		t.Fatalf("server stopped before ready: %v", p.err)
	}
	return "http://" + ln.Addr().String()
}

// transition posts a transition request and returns the status and message.
func (s *rejectionServer) transition(t *testing.T, path, target string) (int, string) {
	t.Helper()
	body, err := json.Marshal(map[string]string{"target_status": target})
	require.NoError(t, err)
	client := &http.Client{Timeout: 10 * time.Second}
	resp, err := client.Post(s.base+path+"/transition", "application/json", bytes.NewReader(body))
	require.NoError(t, err)
	defer resp.Body.Close()
	var decoded struct {
		Message string `json:"message"`
	}
	require.NoError(t, json.NewDecoder(resp.Body).Decode(&decoded))
	return resp.StatusCode, decoded.Message
}

func (s *rejectionServer) statuses(t *testing.T) []string {
	t.Helper()
	rows, err := s.db.Query(`SELECT key || '=' || status FROM epics UNION ALL
		SELECT key || '=' || status FROM features UNION ALL SELECT key || '=' || status FROM tasks ORDER BY 1`)
	require.NoError(t, err)
	defer rows.Close()
	var found []string
	for rows.Next() {
		var row string
		require.NoError(t, rows.Scan(&row))
		found = append(found, row)
	}
	require.NoError(t, rows.Err())
	return found
}

type wiredRejection struct {
	path, target string
	fragments    []string
}

func wiredRejections() map[string]wiredRejection {
	return map[string]wiredRejection{
		"invalid_task": {path: "/tasks/T-E02-F01-001", target: "completed",
			fragments: []string{"Transition is not allowed; inspect the entity status and available transitions."}},
		"invalid_feature": {path: "/features/E02-F01", target: "completed",
			fragments: []string{"Transition is not allowed; inspect the entity status and available transitions."}},
		"invalid_epic": {path: "/epics/E02", target: "completed",
			fragments: []string{"Transition is not allowed; inspect the entity status and available transitions."}},
		"feature_research_without_report": {path: "/features/E02-F02", target: "specification",
			fragments: []string{"Research report is missing or invalid; inspect the entity research report and correct its contents."}},
		"epic_research_without_report": {path: "/epics/E01", target: "design",
			fragments: []string{"Research report is missing or invalid; inspect the entity research report and correct its contents."}},
		"parked_unlisted_exit": {path: "/features/E02-F03", target: "active",
			fragments: []string{"Parking exit is not allowed; use shark status advance to resume or use --force with --reason."}},
		"parked_without_history": {path: "/features/E02-F04", target: "active",
			fragments: []string{"Parking resume is unresolved; inspect shark status history and correct the history or use --force with --reason."}},
	}
}

func (s *rejectionServer) requireRejected(t *testing.T, path string, tc wiredRejection) {
	t.Helper()
	before := s.statuses(t)
	code, message := s.transition(t, path, tc.target)
	assert.Equal(t, http.StatusUnprocessableEntity, code, message)
	for _, fragment := range tc.fragments {
		assert.Contains(t, message, fragment)
	}
	assert.NotContains(t, message, s.root)
	assert.Equal(t, before, s.statuses(t), "a rejected request must not write")
}

func TestB103_A5_WiredServerReportsRejections(t *testing.T) {
	s := startRejectionServer(t)
	for name, tc := range wiredRejections() {
		for _, prefix := range rejectionPrefixes {
			t.Run(name+prefix, func(t *testing.T) { s.requireRejected(t, prefix+tc.path, tc) })
		}
	}
}

func TestB103_A5_WiredServerKeepsHistoryFaultGeneric(t *testing.T) {
	s := startRejectionServer(t)
	want := map[string]string{"/api/v1": "internal server error", "/api/v1/viewer": "mutation failed"}
	_, err := s.db.Exec("DROP TABLE entity_history")
	require.NoError(t, err)
	for _, prefix := range rejectionPrefixes {
		before := s.statuses(t)
		code, message := s.transition(t, prefix+"/features/E02-F03", "active")
		assert.Equal(t, http.StatusInternalServerError, code, prefix)
		assert.Equal(t, want[prefix], message, prefix)
		assert.Equal(t, before, s.statuses(t))
	}
}

func TestB103_A5_WiredServerStillTransitions(t *testing.T) {
	s := startRejectionServer(t)
	steps := []struct{ prefix, target string }{{"/api/v1", "development"}, {"/api/v1/viewer", "completed"}}
	for _, step := range steps {
		code, message := s.transition(t, step.prefix+"/tasks/T-E02-F01-001", step.target)
		require.Equal(t, http.StatusOK, code, message)
		assert.Contains(t, s.statuses(t), "T-E02-F01-001="+step.target)
	}
}
