package services

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func setupUnifiedScopeRoots(t *testing.T) (realRoot, linkRoot, outsideFile string) {
	t.Helper()
	baseCanon, err := filepath.EvalSymlinks(t.TempDir())
	require.NoError(t, err)
	realRoot = filepath.Join(baseCanon, "real-root")
	require.NoError(t, os.MkdirAll(realRoot, 0o755))
	linkRoot = filepath.Join(baseCanon, "root-link")
	require.NoError(t, os.Symlink(realRoot, linkRoot))

	outsideDir := t.TempDir()
	outsideFile = filepath.Join(outsideDir, "escape.md")
	require.NoError(t, os.WriteFile(outsideFile, []byte("outside"), 0o644))

	writeTestFile(t, realRoot, "docs/spec.md", "hello\n")
	writeTestFile(t, realRoot, "main.go", "package main\n")
	writeTestFile(t, realRoot, ".env", "SECRET=1\n")
	writeTestFile(t, realRoot, ".git/config", "[core]\n")
	writeTestFile(t, realRoot, "secrets/token.txt", "initial-token\n")
	require.NoError(t, os.Symlink(outsideFile, filepath.Join(realRoot, "docs", "escape-link.md")))
	require.NoError(t, os.Symlink(filepath.Join(realRoot, "docs"), filepath.Join(realRoot, ".shark")))
	return realRoot, linkRoot, outsideFile
}

// TestFileScopeUnified_DecisionTable verifies CONTRACT-F02-003 across the
// closed fileScopeMode table on both regular and symlinked project roots.
func TestFileScopeUnified_DecisionTable(t *testing.T) {
	realRoot, linkRoot, _ := setupUnifiedScopeRoots(t)
	ctx := context.Background()

	for _, rootCase := range []struct {
		name string
		root string
	}{
		{"regular_root", realRoot},
		{"symlinked_root", linkRoot},
	} {
		t.Run(rootCase.name, func(t *testing.T) {
			runUnifiedScopeRootChecks(t, ctx, rootCase.root, realRoot)
		})
	}

	t.Run("symlinked_root_reentry_via_rootCanon", func(t *testing.T) {
		assertSymlinkedRootReentry(t, ctx, realRoot, linkRoot)
	})

	t.Run("invalid_mode_fails_closed", func(t *testing.T) {
		absRoot, rootCanon, err := resolveCanonicalRoot(realRoot, "test")
		require.NoError(t, err)
		var secErr *SecurityError
		err = checkPreflightScope(absRoot, rootCanon, filepath.Join(absRoot, "docs/spec.md"), fileScopeMode(99), nil)
		require.ErrorAs(t, err, &secErr)
		_, err = verifyCanonicalScope(rootCanon, filepath.Join(rootCanon, "docs/spec.md"), fileScopeMode(99), nil)
		require.ErrorAs(t, err, &secErr)
	})

	t.Run("no_duplicate_helpers_in_callers", func(t *testing.T) {
		for _, path := range []string{"viewer_file_scope.go", "edit_service.go"} {
			raw, err := os.ReadFile(path)
			require.NoError(t, err)
			src := string(raw)
			for _, forbidden := range []string{"checkPreflightReadScope", "checkFolderPreflightScope", "verifyCanonicalReadScope", "checkPreflightEditScope", "verifyCanonicalEditScope", "func resolveCanonicalRoot"} {
				assert.NotContains(t, src, forbidden, "%s must delegate to file_scope_policy.go", path)
			}
		}
	})
}

func assertSymlinkedRootReentry(t *testing.T, ctx context.Context, realRoot, linkRoot string) {
	t.Helper()
	viewerSvc := buildScopeTestViewerService(t, linkRoot).WithAuthTokenFile("secrets/token.txt")
	editSvc := NewEditService(linkRoot).WithAuthTokenFile("secrets/token.txt")

	_, err := editSvc.WriteFile(ctx, "../real-root/docs/x.md", "reentered\n")
	require.NoError(t, err)
	got, err := os.ReadFile(filepath.Join(realRoot, "docs/x.md"))
	require.NoError(t, err)
	assert.Equal(t, "reentered\n", string(got))

	folder, err := viewerSvc.FolderFiles(ctx, "../real-root/docs")
	require.NoError(t, err)
	assert.NotEmpty(t, folder.Entries)

	_, err = editSvc.WriteFile(ctx, "../real-root/.env", "bad\n")
	assertIsSecurityError(t, err, "write reentry .env")
	_, err = editSvc.WriteFile(ctx, "../real-root/main.go", "bad\n")
	assertIsSecurityError(t, err, "write reentry main.go")
}

func runUnifiedScopeRootChecks(t *testing.T, ctx context.Context, root, realRoot string) {
	t.Helper()
	viewerSvc := buildScopeTestViewerService(t, root).WithAuthTokenFile("secrets/token.txt")
	editSvc := NewEditService(root).WithAuthTokenFile("secrets/token.txt")

	assertScopeCases(t, "read", []scopeCheckCase{
		{"docs/spec.md", false}, {"main.go", false}, {".env", true},
		{".git/config", true}, {"secrets/token.txt", true}, {"../escape.md", true}, {"docs/escape-link.md", true},
	}, func(p string) error { _, err := viewerSvc.FileByPath(ctx, p); return err })

	assertScopeCases(t, "write", []scopeCheckCase{
		{"docs/spec.md", false}, {"docs/new.yaml", false}, {"main.go", true}, {"notes.json", true},
		{".env", true}, {".git/notes.md", true}, {"secrets/token.txt", true}, {"../escape.md", true}, {"docs/escape-link.md", true},
	}, func(p string) error { _, err := editSvc.WriteFile(ctx, p, "updated\n"); return err })

	tok, err := os.ReadFile(filepath.Join(realRoot, "secrets/token.txt"))
	require.NoError(t, err)
	assert.Equal(t, "initial-token\n", string(tok), "denied auth token file must not be overwritten")

	folder, err := viewerSvc.FolderFiles(ctx, "docs")
	require.NoError(t, err)
	assert.NotEmpty(t, folder.Entries)
	_, err = viewerSvc.FolderFiles(ctx, ".git")
	assertIsSecurityError(t, err, "folder .git")
	_, err = viewerSvc.FolderFiles(ctx, ".shark")
	assertIsSecurityError(t, err, "folder symlink .shark->docs")
	_, err = viewerSvc.FolderFiles(ctx, "../")
	assertIsSecurityError(t, err, "folder ../")
}

type scopeCheckCase struct {
	path    string
	wantErr bool
}

func assertScopeCases(t *testing.T, op string, cases []scopeCheckCase, call func(string) error) {
	t.Helper()
	for _, tc := range cases {
		err := call(tc.path)
		if tc.wantErr {
			assertIsSecurityError(t, err, op+" "+tc.path)
		} else {
			require.NoError(t, err, op+" "+tc.path)
		}
	}
}
