package server_test

import (
	"encoding/json"
	"io"
	"io/fs"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/jwwelbor/shark-task-manager/internal/models"
	"github.com/jwwelbor/shark-task-manager/internal/repository"
	"github.com/jwwelbor/shark-task-manager/internal/services"
	viewerassets "github.com/jwwelbor/shark-task-manager/internal/viewer"
)

var (
	htmlStylesheetHrefRe = regexp.MustCompile(`<link[^>]+rel="stylesheet"[^>]+href="([^"]+)"`)
	htmlScriptSrcRe      = regexp.MustCompile(`<script[^>]+src="([^"]+)"`)
	jsRelativeImportRe   = regexp.MustCompile(`(?m)^import\s+(?:[^;'"]*?\s+from\s+)?['"](\./[^'"]+)['"]`)
)

func fetchAndVerifyAsset(t *testing.T, baseURL, path, wantCT string, wantBytes []byte) []byte {
	t.Helper()
	resp := doGET(t, baseURL+path)
	defer resp.Body.Close()

	require.Equal(t, http.StatusOK, resp.StatusCode, "GET %s", path)
	assert.Equal(t, wantCT, resp.Header.Get("Content-Type"), "Content-Type for %s", path)
	assert.Equal(t, "nosniff", resp.Header.Get("X-Content-Type-Options"), "nosniff for %s", path)
	assert.Equal(t, "no-store", resp.Header.Get("Cache-Control"), "no-store for %s", path)

	body, err := io.ReadAll(resp.Body)
	require.NoError(t, err)
	assert.Equal(t, wantBytes, body, "body mismatch for %s", path)
	return body
}

func readEmbeddedBytes(t *testing.T, path string) (string, []byte) {
	t.Helper()
	switch {
	case strings.HasPrefix(path, "/assets/css/"):
		name := strings.TrimPrefix(path, "/assets/css/")
		data, err := fs.ReadFile(viewerassets.CSSFS, "assets/css/"+name)
		require.NoError(t, err, "embedded CSS %s", name)
		return "text/css; charset=utf-8", data
	case strings.HasPrefix(path, "/assets/js/"):
		name := strings.TrimPrefix(path, "/assets/js/")
		data, err := fs.ReadFile(viewerassets.JSFS, "assets/js/"+name)
		require.NoError(t, err, "embedded JS %s", name)
		return "text/javascript; charset=utf-8", data
	case strings.HasPrefix(path, "/assets/vendor/"):
		name := strings.TrimPrefix(path, "/assets/vendor/")
		data, err := fs.ReadFile(viewerassets.VendorFS, "assets/vendor/"+name)
		require.NoError(t, err, "embedded vendor %s", name)
		return "text/javascript; charset=utf-8", data
	default:
		t.Fatalf("unexpected asset URL referenced by shell: %s", path)
		return "", nil
	}
}

func walkCSSAssets(t *testing.T, baseURL, htmlText string) {
	t.Helper()
	cssMatches := htmlStylesheetHrefRe.FindAllStringSubmatch(htmlText, -1)
	require.Len(t, cssMatches, 6, "shell must link 6 CSS stylesheets")
	visited := make(map[string]bool, len(cssMatches))
	for _, m := range cssMatches {
		path := m[1]
		wantCT, wantBytes := readEmbeddedBytes(t, path)
		fetchAndVerifyAsset(t, baseURL, path, wantCT, wantBytes)
		visited[strings.TrimPrefix(path, "/assets/css/")] = true
	}
	cssEntries, err := fs.ReadDir(viewerassets.CSSFS, "assets/css")
	require.NoError(t, err)
	assert.Len(t, visited, len(cssEntries), "every embedded CSS file must be linked by shell")
}

func walkScriptAndModuleAssets(t *testing.T, baseURL, htmlText string) map[string][]byte {
	t.Helper()
	scriptMatches := htmlScriptSrcRe.FindAllStringSubmatch(htmlText, -1)
	require.Len(t, scriptMatches, 5, "shell must load 4 vendor scripts and 1 entry ES module")
	queue := make([]string, 0, 23)
	for _, m := range scriptMatches {
		path := m[1]
		wantCT, wantBytes := readEmbeddedBytes(t, path)
		fetchAndVerifyAsset(t, baseURL, path, wantCT, wantBytes)
		if strings.HasPrefix(path, "/assets/js/") {
			queue = append(queue, path)
		}
	}
	visitedJS := make(map[string][]byte)
	for len(queue) > 0 {
		path := queue[0]
		queue = queue[1:]
		name := strings.TrimPrefix(path, "/assets/js/")
		if _, seen := visitedJS[name]; seen {
			continue
		}
		wantCT, wantBytes := readEmbeddedBytes(t, path)
		body := fetchAndVerifyAsset(t, baseURL, path, wantCT, wantBytes)
		visitedJS[name] = body
		for _, imp := range jsRelativeImportRe.FindAllStringSubmatch(string(body), -1) {
			nextName := strings.TrimPrefix(imp[1], "./")
			if _, seen := visitedJS[nextName]; !seen {
				queue = append(queue, "/assets/js/"+nextName)
			}
		}
	}
	jsEntries, err := fs.ReadDir(viewerassets.JSFS, "assets/js")
	require.NoError(t, err)
	assert.Len(t, visitedJS, len(jsEntries), "every embedded ES module must be reachable via HTTP imports from app.js")
	return visitedJS
}

func TestModularSPA_I01_EmbeddedAssetGraphStrictCSPAndCSRF(t *testing.T) {
	baseURL, _, cleanup := startTestViewerServer(t)
	defer cleanup()

	rootResp := doGET(t, baseURL+"/")
	defer rootResp.Body.Close()

	require.Equal(t, http.StatusOK, rootResp.StatusCode)
	assert.Equal(t, "text/html; charset=utf-8", rootResp.Header.Get("Content-Type"))
	assert.Equal(t, expectedCSP, rootResp.Header.Get("Content-Security-Policy"))
	assert.Equal(t, "nosniff", rootResp.Header.Get("X-Content-Type-Options"))
	assert.Equal(t, "no-referrer", rootResp.Header.Get("Referrer-Policy"))
	assert.Equal(t, "no-store", rootResp.Header.Get("Cache-Control"))

	rootBody, err := io.ReadAll(rootResp.Body)
	require.NoError(t, err)
	assert.True(t, csrfMetaTagPattern.Match(rootBody), "GET / must inject 64-hex CSRF meta tag")
	htmlText := string(rootBody)

	walkCSSAssets(t, baseURL, htmlText)
	servedJS := walkScriptAndModuleAssets(t, baseURL, htmlText)
	require.NoError(t, runModularSPABehaviorProbe(t, servedJS))
}

func seedX18Fixture(t *testing.T, repoDB *repository.DB, root string) {
	t.Helper()
	ctx := t.Context()

	epic := &models.Epic{
		BaseEntity: models.BaseEntity{Key: "E01", Title: "Viewer Epic"},
		Status:     models.EpicStatusActive,
		Priority:   models.PriorityMedium,
	}
	require.NoError(t, repository.NewEpicRepository(repoDB).Create(ctx, epic))

	feature := &models.Feature{
		BaseEntity: models.BaseEntity{Key: "E01-F01", Title: "Viewer Feature"},
		EpicID:     epic.ID,
		Status:     models.FeatureStatusActive,
	}
	require.NoError(t, repository.NewFeatureRepository(repoDB).Create(ctx, feature))

	task := &models.Task{
		BaseEntity: models.BaseEntity{Key: "T-E01-F01-001", Title: "Viewer Task"},
		FeatureID:  feature.ID,
		Status:     models.TaskStatus("draft"),
		Priority:   1,
	}
	require.NoError(t, repository.NewTaskRepository(repoDB).Create(ctx, task))

	now := time.Now().UTC()
	sprint := &models.Sprint{
		Key:       "S001",
		Name:      "Sprint 1",
		Goal:      "Exercise viewer sprint overview seam",
		StartDate: now.Add(-24 * time.Hour),
		EndDate:   now.Add(6 * 24 * time.Hour),
		Status:    models.SprintStatus("active"),
	}
	require.NoError(t, repository.NewSprintRepository(repoDB).Create(ctx, sprint))

	for rel, content := range map[string]string{
		"docs/plan/spec.md": "# Spec\nInitial content.\n",
		".env":              "SECRET=do-not-expose\n",
		".sharkconfig.json": `{"database":{"backend":"sqlite"}}` + "\n",
	} {
		full := filepath.Join(root, filepath.FromSlash(rel))
		require.NoError(t, os.MkdirAll(filepath.Dir(full), 0o755))
		require.NoError(t, os.WriteFile(full, []byte(content), 0o600))
	}
}

func assertX18ReadRoutes(t *testing.T, baseURL string) {
	t.Helper()
	summaryResp := doGET(t, baseURL+"/api/v1/viewer/summary")
	summaryBody, err := io.ReadAll(summaryResp.Body)
	require.NoError(t, err)
	assert.NoError(t, summaryResp.Body.Close())
	require.Equal(t, http.StatusOK, summaryResp.StatusCode, "summary body=%s", string(summaryBody))
	var summary services.SummaryResponse
	require.NoError(t, json.Unmarshal(summaryBody, &summary))
	assert.Equal(t, 1, summary.Epics.Total, "seeded epics total")
	assert.Equal(t, 1, summary.Features.Total, "seeded features total")
	assert.Equal(t, 1, summary.Tasks.Total, "seeded tasks total")

	for _, tc := range []struct {
		path string
		want []string
	}{
		{path: "/api/v1/viewer/hierarchy", want: []string{"E01", "E01-F01"}},
		{path: "/api/v1/viewer/sprint/overview?key=S001", want: []string{"S001"}},
	} {
		resp := doGET(t, baseURL+tc.path)
		body, readErr := io.ReadAll(resp.Body)
		require.NoError(t, readErr)
		assert.NoError(t, resp.Body.Close())
		require.Equal(t, http.StatusOK, resp.StatusCode, "GET %s body=%s", tc.path, string(body))
		for _, sub := range tc.want {
			assert.Contains(t, string(body), sub, "GET %s missing expected content %q", tc.path, sub)
		}
	}

	fileRespRaw := doGET(t, baseURL+"/api/v1/viewer/file/docs/plan/spec.md")
	fileBody, err := io.ReadAll(fileRespRaw.Body)
	require.NoError(t, err)
	assert.NoError(t, fileRespRaw.Body.Close())
	require.Equal(t, http.StatusOK, fileRespRaw.StatusCode, "file body=%s", string(fileBody))
	var fileResp services.FileResponse
	require.NoError(t, json.Unmarshal(fileBody, &fileResp))
	assert.True(t, fileResp.Exists, "seeded spec.md must report exists=true")
	assert.Contains(t, fileResp.Content, "Initial content.")

	deniedRead := doGET(t, baseURL+"/api/v1/viewer/file/.env")
	assert.NoError(t, deniedRead.Body.Close())
	assert.Equal(t, http.StatusForbidden, deniedRead.StatusCode)
}

func assertX18ScopedEdits(t *testing.T, client *http.Client, baseURL, root string, authHeaders map[string]string) {
	t.Helper()
	okEdit := doRequest(t, client, http.MethodPut, baseURL+"/api/v1/edit/file", `{"path":"docs/plan/spec.md","content":"# Spec\nUpdated.\n"}`, authHeaders)
	assert.NoError(t, okEdit.Body.Close())
	assert.Equal(t, http.StatusOK, okEdit.StatusCode)
	updated, err := os.ReadFile(filepath.Join(root, "docs/plan/spec.md"))
	require.NoError(t, err)
	assert.Equal(t, "# Spec\nUpdated.\n", string(updated))

	for _, denied := range []string{".env", ".sharkconfig.json"} {
		before, readErr := os.ReadFile(filepath.Join(root, denied))
		require.NoError(t, readErr)
		resp := doRequest(t, client, http.MethodPut, baseURL+"/api/v1/edit/file", `{"path":"`+denied+`","content":"pwned\n"}`, authHeaders)
		assert.NoError(t, resp.Body.Close())
		assert.Equal(t, http.StatusForbidden, resp.StatusCode, "denied edit %s", denied)
		after, readErr := os.ReadFile(filepath.Join(root, denied))
		require.NoError(t, readErr)
		assert.Equal(t, before, after, "denied edit must leave %s untouched", denied)
	}
}

func TestModularSPA_X18_ConsumerMutationsAndScopedFileEdits(t *testing.T) {
	root := t.TempDir()
	baseURL, _, repoDB, cleanup := startTestViewerServerWithDB(t, root)
	defer cleanup()

	seedX18Fixture(t, repoDB, root)
	token := fetchCSRFToken(t, baseURL)
	client := &http.Client{Timeout: 5 * time.Second}
	authHeaders := map[string]string{
		"Origin":        baseURL,
		"Content-Type":  "application/json",
		"X-Shark-Token": token,
	}

	assertX18ReadRoutes(t, baseURL)
	assertX18ScopedEdits(t, client, baseURL, root, authHeaders)

	noTok := doRequest(t, client, http.MethodPost, baseURL+"/api/v1/viewer/tasks/T-E01-F01-001/transition",
		`{"target_status":"development"}`, map[string]string{"Origin": baseURL, "Content-Type": "application/json"})
	assert.NoError(t, noTok.Body.Close())
	assert.Equal(t, http.StatusForbidden, noTok.StatusCode)

	withTok := doRequest(t, client, http.MethodPost, baseURL+"/api/v1/viewer/tasks/T-E01-F01-001/transition",
		`{"target_status":"development"}`, authHeaders)
	txBody, err := io.ReadAll(withTok.Body)
	require.NoError(t, err)
	assert.NoError(t, withTok.Body.Close())
	require.Equal(t, http.StatusOK, withTok.StatusCode, "transition body=%s", string(txBody))

	var txResp map[string]any
	require.NoError(t, json.Unmarshal(txBody, &txResp))
	gotTask, err := repository.NewTaskRepository(repoDB).GetByKey(t.Context(), "T-E01-F01-001")
	require.NoError(t, err)
	assert.Equal(t, models.TaskStatus("development"), gotTask.Status)
}
