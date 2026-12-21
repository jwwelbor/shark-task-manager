package services

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/jwwelbor/shark-task-manager/internal/config"
)

func TestIsDeniedPath(t *testing.T) {
	cases := []struct {
		name   string
		path   string
		extra  []string
		denied bool
	}{
		{"empty path is root", "", nil, false},
		{"dot path is root", ".", nil, false},
		{"dot git dir", ".git", nil, true},
		{"dot git nested", "sub/.git/config", nil, true},
		{"dot git uppercase", "SUB/.GIT/HEAD", nil, true},
		{"dot shark dir", ".shark/state.json", nil, true},
		{"dot shark backups", ".shark-backups/2026.db", nil, true},
		{"dot shark run worktrees", ".shark-run-worktrees/w1/a.md", nil, true},
		{"sharkconfig json", ".sharkconfig.json", nil, true},
		{"nested sharkconfig json", "sub/.sharkconfig.json", nil, true},
		{"env exact", ".env", nil, true},
		{"env local", ".env.local", nil, true},
		{"env production nested", "deploy/.env.production", nil, true},
		{"env uppercase", ".ENV.SECRET", nil, true},
		{"db suffix", "shark-tasks.db", nil, true},
		{"db wal suffix", "data/shark-tasks.db-wal", nil, true},
		{"db shm suffix", "data/shark-tasks.db-shm", nil, true},
		{"sqlite suffix", "local.sqlite", nil, true},
		{"sqlite3 suffix", "local.sqlite3", nil, true},
		{"pem suffix", "certs/ca.pem", nil, true},
		{"key suffix", "certs/server.key", nil, true},
		{"extra denied exact", "secrets/token", []string{"secrets/token"}, true},
		{"extra denied child", "secrets/dir/tok", []string{"secrets/dir"}, true},
		{"extra denied case insensitive", "Secrets/Token", []string{"secrets/token"}, true},
		{"extra denied non matching prefix", "secrets/token2", []string{"secrets/token"}, false},
		{"github allowed", ".github/workflows/ci.yml", nil, false},
		{"gitignore allowed", ".gitignore", nil, false},
		{"environment doc allowed", ".environment.md", nil, false},
		{"markdown allowed", "docs/plan/test.md", nil, false},
		{"go source allowed for read", "internal/main.go", nil, false},
		{"json allowed for read", "docs/report.json", nil, false},
		{"svg allowed for read", "docs/diagram.svg", nil, false},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			assert.Equal(t, tc.denied, isDeniedPath(tc.path, tc.extra...), "path=%q", tc.path)
		})
	}
}

func TestValidateReadFileScope(t *testing.T) {
	cases := []struct {
		name    string
		path    string
		extra   []string
		wantErr bool
	}{
		{"allows md", "docs/readme.md", nil, false},
		{"allows go", "cmd/shark/main.go", nil, false},
		{"allows png", "assets/logo.png", nil, false},
		{"allows mmd", "docs/arch.mmd", nil, false},
		{"denies env", ".env", nil, true},
		{"denies db", "shark-tasks.db", nil, true},
		{"denies configured auth token", "tokens/turso.tok", []string{"tokens/turso.tok"}, true},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			err := validateReadFileScope(tc.path, tc.extra...)
			if tc.wantErr {
				var secErr *SecurityError
				require.ErrorAs(t, err, &secErr)
				return
			}
			require.NoError(t, err)
		})
	}
}

func TestValidateEditFileScope(t *testing.T) {
	cases := []struct {
		name    string
		path    string
		extra   []string
		wantErr bool
	}{
		{"allow .md", "docs/plan/test.md", nil, false},
		{"allow .markdown", "docs/notes.markdown", nil, false},
		{"allow .yaml", "shark-data/overrides/task.yaml", nil, false},
		{"allow .yml", ".github/workflows/ci.yml", nil, false},
		{"allow .txt", "notes.txt", nil, false},
		{"allow .mmd", "docs/flow.mmd", nil, false},
		{"allow uppercase .MD", "README.MD", nil, false},
		{"deny .go", "main.go", nil, true},
		{"deny .json", "package.json", nil, true},
		{"deny .sh", "scripts/run.sh", nil, true},
		{"deny extensionless Makefile", "Makefile", nil, true},
		{"deny empty path", "", nil, true},
		{"deny sensitive path with allowed ext", ".git/notes.md", nil, true},
		{"deny env.md", ".env.md", nil, true},
		{"deny auth token with allowed ext", "secrets/token.txt", []string{"secrets/token.txt"}, true},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			err := validateEditFileScope(tc.path, tc.extra...)
			if tc.wantErr {
				var secErr *SecurityError
				require.ErrorAs(t, err, &secErr)
				return
			}
			require.NoError(t, err)
		})
	}
}

func TestResolveDeniedPaths(t *testing.T) {
	root := t.TempDir()
	outside := t.TempDir()
	absRoot, err := filepath.Abs(root)
	require.NoError(t, err)
	rootCanon, err := filepath.EvalSymlinks(absRoot)
	require.NoError(t, err)

	insideToken := filepath.Join(root, "secrets", "turso.tok")
	writeTestFile(t, root, "secrets/turso.tok", "tok")
	outsideToken := filepath.Join(outside, "external.tok")
	require.NoError(t, os.WriteFile(outsideToken, []byte("ext"), 0o600))

	linkToken := filepath.Join(root, "alias.tok")
	require.NoError(t, os.Symlink(insideToken, linkToken))

	denied := resolveDeniedPaths(
		absRoot,
		rootCanon,
		"",
		"   ",
		"eyJhbGciOiJIUzI1NiJ9.payload.sig",
		outsideToken,
		"secrets/turso.tok",
		"alias.tok",
	)

	assert.Contains(t, denied, "secrets/turso.tok")
	assert.Contains(t, denied, "alias.tok")
	assert.NotContains(t, denied, outsideToken)
	for _, d := range denied {
		assert.NotContains(t, d, "eyJ")
	}
}

func setupSymlinkScopeFixture(t *testing.T) (string, *EditService, *ViewerService) {
	t.Helper()
	root := t.TempDir()
	writeTestFile(t, root, ".env", "SECRET=1\n")
	writeTestFile(t, root, ".git/config", "[core]\n")
	writeTestFile(t, root, "main.go", "package main\n")
	writeTestFile(t, root, "secrets/turso.tok", "secret-token\n")
	writeTestFile(t, root, "docs/visible.md", "ok\n")
	require.NoError(t, os.Symlink(filepath.Join(root, ".env"), filepath.Join(root, "docs", "env-link.md")))
	require.NoError(t, os.Symlink(filepath.Join(root, "main.go"), filepath.Join(root, "docs", "go-link.md")))
	require.NoError(t, os.Symlink(filepath.Join(root, ".git"), filepath.Join(root, "docs", "git-link")))
	return root, NewEditService(root).WithAuthTokenFile("secrets/turso.tok"), buildScopeTestViewerService(t, root).WithAuthTokenFile("secrets/turso.tok")
}

func assertIsSecurityError(t *testing.T, err error, label string) {
	t.Helper()
	var secErr *SecurityError
	require.ErrorAs(t, err, &secErr, label)
}

func TestFileScope_SymlinksAndProbes_Write(t *testing.T) {
	_, editSvc, _ := setupSymlinkScopeFixture(t)
	ctx := context.Background()

	cases := []struct {
		name string
		path string
	}{
		{"write symlink to .env", "docs/env-link.md"},
		{"write symlink to main.go", "docs/go-link.md"},
		{"write missing sensitive path", ".git/hooks/missing.md"},
		{"write auth token file", "secrets/turso.tok"},
	}
	for _, tc := range cases {
		_, err := editSvc.WriteFile(ctx, tc.path, "overwrite")
		assertIsSecurityError(t, err, tc.name)
	}
}

func TestFileScope_SymlinksAndProbes_ReadAndFolder(t *testing.T) {
	_, _, viewerSvc := setupSymlinkScopeFixture(t)
	ctx := context.Background()

	_, err := viewerSvc.FileByPath(ctx, "docs/env-link.md")
	assertIsSecurityError(t, err, "read symlink to .env")
	_, err = viewerSvc.FileByPath(ctx, ".env.missing")
	assertIsSecurityError(t, err, "read missing sensitive probe")
	_, err = viewerSvc.FileByPath(ctx, "secrets/turso.tok")
	assertIsSecurityError(t, err, "read auth token file")

	_, err = viewerSvc.FolderFiles(ctx, "docs/git-link")
	assertIsSecurityError(t, err, "list symlink to .git")
	_, err = viewerSvc.FolderFiles(ctx, ".shark-backups")
	assertIsSecurityError(t, err, "list missing denied dir")

	docsListing, err := viewerSvc.FolderFiles(ctx, "docs")
	require.NoError(t, err)
	names := make([]string, 0, len(docsListing.Entries))
	for _, e := range docsListing.Entries {
		names = append(names, e.Name)
	}
	assert.Contains(t, names, "visible.md")
	assert.NotContains(t, names, "env-link.md")
	assert.NotContains(t, names, "git-link")

	secretsListing, err := viewerSvc.FolderFiles(ctx, "secrets")
	require.NoError(t, err)
	assert.Empty(t, secretsListing.Entries)
}

func TestViewerService_NavFolders_RejectsDeniedFolders(t *testing.T) {
	root := t.TempDir()
	for _, dir := range []string{"docs/architecture", "docs/product", "docs/guides", ".git", "secrets"} {
		require.NoError(t, os.MkdirAll(filepath.Join(root, dir), 0o755))
	}
	require.NoError(t, os.Symlink(filepath.Join(root, ".git"), filepath.Join(root, "docs", "git-link")))

	svc := buildScopeTestViewerService(t, root).
		WithAuthTokenFile("secrets").
		WithBrowsableFolders([]config.BrowsableFolder{
			{Label: "Git", Path: ".git"},
			{Label: "GitLink", Path: "docs/git-link"},
			{Label: "Secrets", Path: "secrets"},
			{Label: "Guides", Path: "docs/guides"},
		})

	resp, err := svc.NavFolders(context.Background())
	require.NoError(t, err)
	paths := make([]string, 0, len(resp.Folders))
	for _, f := range resp.Folders {
		paths = append(paths, f.Path)
	}
	assert.Contains(t, paths, "docs/guides")
	assert.NotContains(t, paths, ".git")
	assert.NotContains(t, paths, "docs/git-link")
	assert.NotContains(t, paths, "secrets")
}

func buildScopeTestViewerService(t *testing.T, root string) *ViewerService {
	t.Helper()
	return NewViewerService(
		&mockViewerEpicRepo{},
		&mockViewerFeatureRepo{},
		&mockViewerTaskRepo{},
		&mockViewerBugRepo{},
		&mockViewerChangeCardRepo{},
		&mockViewerHistoryRepo{},
		testWorkflowSvc(t),
		nil,
		root,
		buildNoopEntityRelSvc(),
		NewEntityRegistry(),
	)
}
