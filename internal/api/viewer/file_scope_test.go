package viewer

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/jwwelbor/shark-task-manager/internal/models"
	"github.com/jwwelbor/shark-task-manager/internal/services"
	"github.com/jwwelbor/shark-task-manager/internal/workflow"
)

type scopeStubEpicRepo struct{ services.ViewerEpicRepository }
type scopeStubFeatureRepo struct {
	services.ViewerFeatureRepository
}
type scopeStubBugRepo struct{ services.ViewerBugRepository }
type scopeStubChangeCardRepo struct {
	services.ViewerChangeCardRepository
}
type scopeStubHistoryRepo struct {
	services.ViewerEntityHistoryRepository
}

type scopeTestViewerService struct {
	MockViewerServicer
	real *services.ViewerService
}

func (s *scopeTestViewerService) File(ctx context.Context, key string) (*services.FileResponse, error) {
	return s.real.File(ctx, key)
}

func (s *scopeTestViewerService) FileByPath(ctx context.Context, filePath string) (*services.FileResponse, error) {
	return s.real.FileByPath(ctx, filePath)
}

func (s *scopeTestViewerService) FolderFiles(ctx context.Context, dirPath string) (*services.FolderFilesResponse, error) {
	return s.real.FolderFiles(ctx, dirPath)
}

type stubTaskRepo struct {
	services.ViewerTaskRepository
	task *models.Task
}

func (r *stubTaskRepo) GetByKey(_ context.Context, _ string) (*models.Task, error) {
	return r.task, nil
}

func writeScopeFixtureFile(t *testing.T, root, rel, content string) {
	t.Helper()
	full := filepath.Join(root, filepath.FromSlash(rel))
	require.NoError(t, os.MkdirAll(filepath.Dir(full), 0o755))
	require.NoError(t, os.WriteFile(full, []byte(content), 0o644))
}

func newRealViewerHandler(t *testing.T, root string, task *models.Task) *ViewerHandler {
	t.Helper()
	svc := services.NewViewerService(
		&scopeStubEpicRepo{},
		&scopeStubFeatureRepo{},
		&stubTaskRepo{task: task},
		&scopeStubBugRepo{},
		&scopeStubChangeCardRepo{},
		&scopeStubHistoryRepo{},
		workflow.NewService(root),
		nil,
		root,
		nil,
		services.NewEntityRegistry(),
	)
	return NewViewerHandler(&scopeTestViewerService{real: svc})
}

func putEditRequest(t *testing.T, h *EditHandler, relPath, content string) *httptest.ResponseRecorder {
	t.Helper()
	body, err := json.Marshal(map[string]string{"path": relPath, "content": content})
	require.NoError(t, err)
	req := httptest.NewRequest(http.MethodPut, "/api/v1/edit/file", bytes.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	h.PutFile(rec, req)
	return rec
}

func getViewerFile(h *ViewerHandler, relPath string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(http.MethodGet, "/api/v1/viewer/file/"+relPath, nil)
	req.SetPathValue("key", relPath)
	rec := httptest.NewRecorder()
	h.File(rec, req)
	return rec
}

func getViewerFolder(h *ViewerHandler, dirPath string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(http.MethodGet, "/api/v1/viewer/folder-files/"+dirPath, nil)
	req.SetPathValue("path", dirPath)
	rec := httptest.NewRecorder()
	h.FolderFiles(rec, req)
	return rec
}

// TestFileScope_PutFile verifies TD-286 AC1 through EditHandler.PutFile + real EditService.
func TestFileScope_PutFile(t *testing.T) {
	root := t.TempDir()
	h := NewEditHandler(services.NewEditService(root))

	cases := []struct {
		name       string
		path       string
		wantStatus int
	}{
		{"deny git hook", ".git/hooks/post-checkout", http.StatusForbidden},
		{"deny sharkconfig", ".sharkconfig.json", http.StatusForbidden},
		{"deny env", ".env", http.StatusForbidden},
		{"deny sqlite db", "shark-tasks.db", http.StatusForbidden},
		{"deny sqlite journal", "shark-tasks.db-journal", http.StatusForbidden},
		{"deny Makefile", "Makefile", http.StatusForbidden},
		{"deny go source", "main.go", http.StatusForbidden},
		{"allow markdown doc", "docs/plan/test.md", http.StatusOK},
		{"allow yaml override", "shark-data/overrides/task.yaml", http.StatusOK},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			writeScopeFixtureFile(t, root, tc.path, "seed\n")
			rec := putEditRequest(t, h, tc.path, "updated\n")
			assert.Equal(t, tc.wantStatus, rec.Code, "path=%s body=%s", tc.path, rec.Body.String())
			if tc.wantStatus == http.StatusForbidden {
				got, err := os.ReadFile(filepath.Join(root, tc.path))
				require.NoError(t, err)
				assert.Equal(t, "seed\n", string(got), "denied write must not mutate %s", tc.path)
			}
		})
	}
}

// TestFileScope_GetFile verifies TD-286 AC2 through ViewerHandler.File + real ViewerService.
func TestFileScope_GetFile(t *testing.T) {
	base := t.TempDir()
	root := filepath.Join(base, "root")
	require.NoError(t, os.MkdirAll(root, 0o755))
	h := newRealViewerHandler(t, root, nil)

	cases := []struct {
		name       string
		path       string
		wantStatus int
		skipSeed   bool
	}{
		{"deny git config", ".git/config", http.StatusForbidden, false},
		{"deny shark dir", ".shark/state.json", http.StatusForbidden, false},
		{"deny env", ".env", http.StatusForbidden, false},
		{"deny env local", ".env.local", http.StatusForbidden, false},
		{"deny db", "shark-tasks.db", http.StatusForbidden, false},
		{"deny db wal", "shark-tasks.db-wal", http.StatusForbidden, false},
		{"deny db journal", "shark-tasks.db-journal", http.StatusForbidden, false},
		{"deny sqlite journal", "copy.sqlite-journal", http.StatusForbidden, false},
		{"deny sqlite3 wal", "copy.sqlite3-wal", http.StatusForbidden, false},
		{"deny outside root missing", "../nonexistent-outside-s005.md", http.StatusForbidden, true},
		{"deny sharkconfig", ".sharkconfig.json", http.StatusForbidden, false},
		{"deny key", "certs/server.key", http.StatusForbidden, false},
		{"deny pem", "certs/ca.pem", http.StatusForbidden, false},
		{"allow markdown", "docs/plan/test.md", http.StatusOK, false},
		{"allow json", "docs/plan/data.json", http.StatusOK, false},
		{"allow mermaid", "docs/plan/flow.mmd", http.StatusOK, false},
		{"allow svg", "docs/plan/diagram.svg", http.StatusOK, false},
		{"allow go source", "main.go", http.StatusOK, false},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if tc.skipSeed {
				_, statErr := os.Stat(filepath.Join(root, tc.path))
				require.True(t, os.IsNotExist(statErr), "missing outside-root path must not exist")
			} else {
				writeScopeFixtureFile(t, root, tc.path, "content\n")
			}
			rec := getViewerFile(h, tc.path)
			assert.Equal(t, tc.wantStatus, rec.Code, "path=%s body=%s", tc.path, rec.Body.String())
		})
	}
}

func TestFileScope_MissingOutsideFolderAndDeniedSymlinks(t *testing.T) {
	base := t.TempDir()
	root := filepath.Join(base, "root")
	outside := filepath.Join(base, "outside")
	require.NoError(t, os.MkdirAll(root, 0o755))
	require.NoError(t, os.MkdirAll(outside, 0o755))
	writeScopeFixtureFile(t, root, "allowed.md", "# ok\n")
	writeScopeFixtureFile(t, root, ".env", "SECRET=1\n")
	writeScopeFixtureFile(t, outside, "ext.md", "external\n")
	require.NoError(t, os.Symlink(filepath.Join(root, "allowed.md"), filepath.Join(root, "allowed-link.md")))
	require.NoError(t, os.Symlink(filepath.Join(outside, "ext.md"), filepath.Join(root, "escape-link.md")))
	require.NoError(t, os.Symlink(filepath.Join(root, ".env"), filepath.Join(root, "env-link.md")))

	h := newRealViewerHandler(t, root, nil)
	rec := getViewerFolder(h, "../nonexistent-folder-s005")
	assert.Equal(t, http.StatusForbidden, rec.Code)

	listRec := getViewerFolder(h, ".")
	require.Equal(t, http.StatusOK, listRec.Code)
	var resp services.FolderFilesResponse
	require.NoError(t, json.Unmarshal(listRec.Body.Bytes(), &resp))
	names := make([]string, 0, len(resp.Entries))
	for _, e := range resp.Entries {
		names = append(names, e.Name)
	}
	assert.Contains(t, names, "allowed.md")
	assert.Contains(t, names, "allowed-link.md")
	assert.NotContains(t, names, "escape-link.md")
	assert.NotContains(t, names, "env-link.md")
}

func TestFileScope_FolderFilesSymlinkLoopAndDanglingENOENT(t *testing.T) {
	base := t.TempDir()
	root := filepath.Join(base, "root")
	require.NoError(t, os.MkdirAll(root, 0o755))
	writeScopeFixtureFile(t, root, "ok.md", "# ok\n")
	require.NoError(t, os.Symlink(filepath.Join(root, "loop-b.md"), filepath.Join(root, "loop-a.md")))
	require.NoError(t, os.Symlink(filepath.Join(root, "loop-a.md"), filepath.Join(root, "loop-b.md")))
	require.NoError(t, os.Symlink(filepath.Join(root, "nonexistent-target.md"), filepath.Join(root, "dangling.md")))

	h := newRealViewerHandler(t, root, nil)
	listRec := getViewerFolder(h, ".")
	require.Equal(t, http.StatusOK, listRec.Code, "body=%s", listRec.Body.String())
	var resp services.FolderFilesResponse
	require.NoError(t, json.Unmarshal(listRec.Body.Bytes(), &resp))
	names := make([]string, 0, len(resp.Entries))
	for _, e := range resp.Entries {
		names = append(names, e.Name)
	}
	assert.Contains(t, names, "ok.md")
	assert.Contains(t, names, "dangling.md", "dangling ENOENT symlink has no target and must remain distinguishable from ELOOP")
	assert.NotContains(t, names, "loop-a.md", "ELOOP symlink must fail closed and be omitted")
	assert.NotContains(t, names, "loop-b.md", "ELOOP symlink must fail closed and be omitted")

	loopFileRec := getViewerFile(h, "loop-a.md")
	assert.GreaterOrEqual(t, loopFileRec.Code, http.StatusBadRequest, "ELOOP symlink read must not succeed")
}

func TestFileScope_SymlinkedRootAllowsCanonicalAbsDBPath(t *testing.T) {
	realRoot := t.TempDir()
	linkParent := t.TempDir()
	linkRoot := filepath.Join(linkParent, "link-root")
	require.NoError(t, os.Symlink(realRoot, linkRoot))
	writeScopeFixtureFile(t, realRoot, "docs/ok.md", "# ok\n")
	canonFile, err := filepath.EvalSymlinks(filepath.Join(realRoot, "docs/ok.md"))
	require.NoError(t, err)
	task := &models.Task{BaseEntity: models.BaseEntity{Key: "T-E01-F01-002", FilePath: &canonFile}}
	h := newRealViewerHandler(t, linkRoot, task)
	rec := getViewerFile(h, "T-E01-F01-002")
	assert.Equal(t, http.StatusOK, rec.Code, "body=%s", rec.Body.String())
}

// TestFileScope_FolderFiles verifies TD-286 AC3 through ViewerHandler.FolderFiles + real ViewerService.
func TestFileScope_FolderFiles(t *testing.T) {
	root := t.TempDir()
	for _, rel := range []string{
		".git/config",
		".shark/cache",
		".shark-backups/snap.db",
		".shark-run-worktrees/w1/a.md",
		".sharkconfig.json",
		".env",
		".env.production",
		"shark-tasks.db",
		"server.key",
		"docs/readme.md",
		".github/workflows/ci.yml",
		"data.json",
	} {
		writeScopeFixtureFile(t, root, rel, "x\n")
	}

	h := newRealViewerHandler(t, root, nil)

	for _, deniedDir := range []string{".git", ".shark", ".shark-backups", ".shark-run-worktrees"} {
		t.Run("deny_"+deniedDir, func(t *testing.T) {
			rec := getViewerFolder(h, deniedDir)
			assert.Equal(t, http.StatusForbidden, rec.Code, "dir=%s body=%s", deniedDir, rec.Body.String())
		})
	}

	t.Run("omit_sensitive_entries_from_root", func(t *testing.T) {
		rec := getViewerFolder(h, ".")
		require.Equal(t, http.StatusOK, rec.Code, "body=%s", rec.Body.String())
		var resp services.FolderFilesResponse
		require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &resp))
		names := make([]string, 0, len(resp.Entries))
		for _, e := range resp.Entries {
			names = append(names, e.Name)
		}
		assert.Contains(t, names, "docs")
		assert.Contains(t, names, ".github")
		assert.Contains(t, names, "data.json")
		for _, forbidden := range []string{".git", ".shark", ".shark-backups", ".shark-run-worktrees", ".sharkconfig.json", ".env", ".env.production", "shark-tasks.db", "server.key"} {
			assert.NotContains(t, names, forbidden)
		}
	})
}

// TestFileScope_GetEntityFileBlocksSensitiveDBPath verifies DB-stored sensitive file_path returns 403.
func TestFileScope_GetEntityFileBlocksSensitiveDBPath(t *testing.T) {
	root := t.TempDir()
	writeScopeFixtureFile(t, root, ".env", "SECRET=1\n")
	fp := ".env"
	task := &models.Task{BaseEntity: models.BaseEntity{Key: "T-E01-F01-001", FilePath: &fp}}
	h := newRealViewerHandler(t, root, task)

	rec := getViewerFile(h, "T-E01-F01-001")
	assert.Equal(t, http.StatusForbidden, rec.Code, "body=%s", rec.Body.String())
}
