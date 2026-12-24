package contracts

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/jwwelbor/shark-task-manager/internal/db"
	"github.com/jwwelbor/shark-task-manager/internal/models"
	"github.com/jwwelbor/shark-task-manager/internal/repository"
	"github.com/jwwelbor/shark-task-manager/internal/services"
	viewerserver "github.com/jwwelbor/shark-task-manager/internal/viewer/server"
)

const expectedX18ViewerCSP = "default-src 'self'; script-src 'self'; style-src 'self' 'unsafe-inline'; img-src 'self' data: blob:; font-src 'self'; connect-src 'self'; object-src 'none'; base-uri 'none'; frame-ancestors 'none'; form-action 'none'"

var x18CSRFMetaRe = regexp.MustCompile(`<meta\s+name="shark-csrf-token"\s+content="([0-9a-f]{64})">`)

func repoRootForX18(t *testing.T) string {
	t.Helper()
	wd, err := os.Getwd()
	require.NoError(t, err)
	return filepath.Clean(filepath.Join(wd, "..", ".."))
}

func startX18Server(t *testing.T, root string) (string, *repository.DB) {
	t.Helper()
	sqlDB, err := db.InitDB(":memory:")
	require.NoError(t, err)
	repoDB := repository.NewDB(sqlDB)

	container, err := viewerserver.WireServicesWithConfig(repoDB, root)
	require.NoError(t, err)
	require.NotNil(t, container.ViewerService)
	require.NotNil(t, container.EditSvc)
	require.NotNil(t, container.MutationService)

	ln, err := (&net.ListenConfig{}).Listen(t.Context(), "tcp", "127.0.0.1:0")
	require.NoError(t, err)
	addr := ln.Addr().String()
	require.NoError(t, ln.Close())

	ready := make(chan struct{})
	srvErr := make(chan error, 1)
	ctx, cancel := context.WithCancel(t.Context())
	go func() {
		srvErr <- viewerserver.StartServer(ctx, viewerserver.Options{
			Addr:        addr,
			DB:          repoDB,
			ProjectRoot: root,
			Ready:       ready,
		})
	}()
	t.Cleanup(func() {
		cancel()
		select {
		case <-srvErr:
		case <-time.After(5 * time.Second):
		}
		// In-memory test DB holds no durable state.
		_ = repoDB.Close()
	})
	select {
	case <-ready:
	case err := <-srvErr:
		t.Fatalf("StartServer exited early: %v", err)
	case <-time.After(5 * time.Second):
		t.Fatal("StartServer did not become ready")
	}
	return "http://" + addr, repoDB
}

func x18DoRequest(t *testing.T, method, url, body string, headers map[string]string) (int, http.Header, []byte) {
	t.Helper()
	var r io.Reader
	if body != "" {
		r = bytes.NewBufferString(body)
	}
	req, err := http.NewRequestWithContext(t.Context(), method, url, r)
	require.NoError(t, err)
	for k, v := range headers {
		req.Header.Set(k, v)
	}
	client := &http.Client{Timeout: 5 * time.Second}
	resp, err := client.Do(req)
	require.NoError(t, err)
	data, err := io.ReadAll(resp.Body)
	require.NoError(t, err)
	assert.NoError(t, resp.Body.Close())
	return resp.StatusCode, resp.Header, data
}

func seedX18ContractFixture(t *testing.T, repoDB *repository.DB, root string) {
	t.Helper()
	ctx := t.Context()
	epic := &models.Epic{BaseEntity: models.BaseEntity{Key: "E01", Title: "X18 Epic"}, Status: models.EpicStatusActive, Priority: models.PriorityMedium}
	require.NoError(t, repository.NewEpicRepository(repoDB).Create(ctx, epic))
	feat := &models.Feature{BaseEntity: models.BaseEntity{Key: "E01-F01", Title: "X18 Feature"}, EpicID: epic.ID, Status: models.FeatureStatusActive}
	require.NoError(t, repository.NewFeatureRepository(repoDB).Create(ctx, feat))
	task := &models.Task{BaseEntity: models.BaseEntity{Key: "T-E01-F01-001", Title: "X18 Task"}, FeatureID: feat.ID, Status: models.TaskStatus("draft"), Priority: 1}
	require.NoError(t, repository.NewTaskRepository(repoDB).Create(ctx, task))
	now := time.Now().UTC()
	sprint := &models.Sprint{Key: "S001", Name: "X18 Sprint", Goal: "Verify X18", StartDate: now.Add(-24 * time.Hour), EndDate: now.Add(6 * 24 * time.Hour), Status: models.SprintStatus("active")}
	require.NoError(t, repository.NewSprintRepository(repoDB).Create(ctx, sprint))

	for rel, content := range map[string]string{
		"docs/plan/spec.md": "# Spec\nBefore.\n",
		".env":              "SECRET=keep\n",
		".sharkconfig.json": `{"database":{"backend":"sqlite"}}` + "\n",
	} {
		full := filepath.Join(root, filepath.FromSlash(rel))
		require.NoError(t, os.MkdirAll(filepath.Dir(full), 0o755))
		require.NoError(t, os.WriteFile(full, []byte(content), 0o600))
	}
}

func assertX18MapsClosed(t *testing.T, repoRoot string) {
	t.Helper()
	mapFiles := []string{
		"docs/plan/E45-http-api-parity-modular-web-spa-release-modernizat/E45-cross-epic-map.md",
		"docs/plan/E44-core-service-cli-runner-decomposition/E44-cross-epic-map.md",
		"docs/product/cross-epic-integration-map.md",
	}
	for _, rel := range mapFiles {
		data, err := os.ReadFile(filepath.Join(repoRoot, filepath.FromSlash(rel)))
		require.NoError(t, err, "read %s", rel)
		foundRow := false
		for _, line := range strings.Split(string(data), "\n") {
			if strings.HasPrefix(line, "| X-18 |") {
				foundRow = true
				assert.Contains(t, line, "| covered |", "%s X-18 row must be marked covered", rel)
				assert.Contains(t, line, "X-18-E45-viewer-spa-consumer-coverage", "%s X-18 row missing closure key", rel)
			}
		}
		assert.True(t, foundRow, "%s missing X-18 table row", rel)
	}

	progressBytes, err := os.ReadFile(filepath.Join(repoRoot, "docs/product/progress.md"))
	require.NoError(t, err)
	assert.Contains(t, string(progressBytes), "Closed `X-18-E45-viewer-spa-consumer-coverage`", "progress.md missing appended X-18 closure row")
}

// TestX18_E45ViewerSPAConsumerCoverage verifies E45's consumption of E44's X-18
// viewer/server/service seams and asserts X-18 closure across all maps and logs.
func TestX18_E45ViewerSPAConsumerCoverage(t *testing.T) {
	root := t.TempDir()
	baseURL, repoDB := startX18Server(t, root)
	seedX18ContractFixture(t, repoDB, root)

	code, hdrs, body := x18DoRequest(t, http.MethodGet, baseURL+"/", "", nil)
	require.Equal(t, http.StatusOK, code)
	assert.Equal(t, expectedX18ViewerCSP, hdrs.Get("Content-Security-Policy"))
	m := x18CSRFMetaRe.FindSubmatch(body)
	require.Len(t, m, 2, "missing 64-hex CSRF meta tag")
	token := string(m[1])

	for _, asset := range []string{"/assets/css/01-base-layout.css", "/assets/js/app.js", "/assets/vendor/purify.min.js"} {
		ac, _, _ := x18DoRequest(t, http.MethodGet, baseURL+asset, "", nil)
		assert.Equal(t, http.StatusOK, ac, "GET %s", asset)
	}

	sc, _, sbody := x18DoRequest(t, http.MethodGet, baseURL+"/api/v1/viewer/workflow-meta", "", nil)
	require.Equal(t, http.StatusOK, sc)
	var meta services.WorkflowMetaResponse
	require.NoError(t, json.Unmarshal(sbody, &meta))
	assert.Contains(t, meta.Levels, "task")

	spc, _, spbody := x18DoRequest(t, http.MethodGet, baseURL+"/api/v1/viewer/sprint/overview?key=S001", "", nil)
	require.Equal(t, http.StatusOK, spc)
	assert.Contains(t, string(spbody), "S001")

	auth := map[string]string{"Origin": baseURL, "Content-Type": "application/json", "X-Shark-Token": token}
	ec, _, _ := x18DoRequest(t, http.MethodPut, baseURL+"/api/v1/edit/file", `{"path":"docs/plan/spec.md","content":"# Spec\nAfter.\n"}`, auth)
	assert.Equal(t, http.StatusOK, ec)
	dc, _, _ := x18DoRequest(t, http.MethodPut, baseURL+"/api/v1/edit/file", `{"path":".env","content":"pwned\n"}`, auth)
	assert.Equal(t, http.StatusForbidden, dc)

	tc, _, _ := x18DoRequest(t, http.MethodPost, baseURL+"/api/v1/viewer/tasks/T-E01-F01-001/transition", `{"target_status":"development"}`, auth)
	assert.Equal(t, http.StatusOK, tc)
	gotTask, err := repository.NewTaskRepository(repoDB).GetByKey(t.Context(), "T-E01-F01-001")
	require.NoError(t, err)
	assert.Equal(t, models.TaskStatus("development"), gotTask.Status)

	assertX18MapsClosed(t, repoRootForX18(t))
}
