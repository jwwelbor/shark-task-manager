package server

import (
	"context"
	"net"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/jwwelbor/shark-task-manager/internal/db"
	"github.com/jwwelbor/shark-task-manager/internal/repository"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestWireServicesWithConfig_SingleLoadAndAuthTokenPath(t *testing.T) {
	t.Run("missing config loads cleanly", func(t *testing.T) {
		assertMissingConfigLoads(t)
	})
	t.Run("malformed JSON fails WireServicesWithConfig and StartServer before Ready", func(t *testing.T) {
		assertMalformedConfigFails(t)
	})
	t.Run("non-object database section returns error", func(t *testing.T) {
		assertNonObjectDatabaseFails(t)
	})
	t.Run("authTokenPathFromDBConfig matches db/auth.go prefix rule", func(t *testing.T) {
		assert.Equal(t, "", authTokenPathFromDBConfig(""))
		assert.Equal(t, "secrets/turso.tok", authTokenPathFromDBConfig("secrets/turso.tok"))
		assert.Equal(t, "", authTokenPathFromDBConfig("eyJhbGciOiJIUzI1NiJ9.payload.sig"))
		assert.Equal(t, " eyJhbGciOiJIUzI1NiJ9.payload.sig", authTokenPathFromDBConfig(" eyJhbGciOiJIUzI1NiJ9.payload.sig"))
	})
	t.Run("expands env var and wires single config load with path-only deny list", func(t *testing.T) {
		assertSingleConfigLoadWiring(t)
	})
}

func assertMissingConfigLoads(t *testing.T) {
	t.Helper()
	repoDB := newWireTestRepoDB(t)
	c, err := WireServicesWithConfig(repoDB, t.TempDir())
	require.NoError(t, err)
	require.NotNil(t, c.ViewerService)
	require.NotNil(t, c.EditSvc)
}

func assertMalformedConfigFails(t *testing.T) {
	t.Helper()
	root := t.TempDir()
	require.NoError(t, os.WriteFile(filepath.Join(root, ".sharkconfig.json"), []byte(`{not-json}`), 0o600))
	repoDB := newWireTestRepoDB(t)
	_, err := WireServicesWithConfig(repoDB, root)
	require.Error(t, err)

	ln, err := net.Listen("tcp", "127.0.0.1:0")
	require.NoError(t, err)
	defer func() { _ = ln.Close() }()
	ready := make(chan struct{})
	require.Error(t, StartServer(context.Background(), Options{Listener: ln, DB: repoDB, ProjectRoot: root, Ready: ready}))
	select {
	case <-ready:
		t.Fatal("opts.Ready must not close when WireServicesWithConfig fails")
	default:
	}
}

func assertNonObjectDatabaseFails(t *testing.T) {
	t.Helper()
	root := t.TempDir()
	require.NoError(t, os.WriteFile(filepath.Join(root, ".sharkconfig.json"), []byte(`{"database":[]}`), 0o600))
	_, err := WireServicesWithConfig(newWireTestRepoDB(t), root)
	require.Error(t, err)
}

func newWireTestRepoDB(t *testing.T) *repository.DB {
	t.Helper()
	sqlDB, err := db.InitDB(":memory:")
	require.NoError(t, err)
	repoDB := repository.NewDB(sqlDB)
	t.Cleanup(func() { _ = repoDB.Close() })
	return repoDB
}

func assertSingleConfigLoadWiring(t *testing.T) {
	t.Helper()
	root := t.TempDir()
	require.NoError(t, os.MkdirAll(filepath.Join(root, "docs", "notes"), 0o755))
	t.Setenv("SHARK_TEST_TOKEN_FILE", filepath.Join(root, "turso.md"))
	require.NoError(t, os.WriteFile(filepath.Join(root, "turso.md"), []byte("tok-contents.md"), 0o600))
	require.NoError(t, os.WriteFile(filepath.Join(root, "tok-contents.md"), []byte("decoy"), 0o600))
	cfg := `{
		"database":{"backend":"turso","url":"libsql://example.turso.io","auth_token_file":"$SHARK_TEST_TOKEN_FILE"},
		"claim_ttl_seconds":45,
		"browsable_folders":[{"id":"docs/notes","label":"Notes","path":"docs/notes"}]
	}`
	require.NoError(t, os.WriteFile(filepath.Join(root, ".sharkconfig.json"), []byte(cfg), 0o600))

	sqlDB, err := db.InitDB(":memory:")
	require.NoError(t, err)
	repoDB := repository.NewDB(sqlDB)
	t.Cleanup(func() { _ = repoDB.Close() })

	c, err := WireServicesWithConfig(repoDB, root)
	require.NoError(t, err)
	require.NotNil(t, c.ViewerService)
	require.NotNil(t, c.EditSvc)

	// Deny-list blocks the configured file path (even .md), NOT a file named after token contents.
	_, err = c.ViewerService.FileByPath(context.Background(), "turso.md")
	require.Error(t, err)
	_, err = c.EditSvc.WriteFile(context.Background(), "turso.md", "overwrite")
	require.Error(t, err)
	resp, err := c.ViewerService.FileByPath(context.Background(), "tok-contents.md")
	require.NoError(t, err)
	require.Equal(t, "decoy", resp.Content)
	_, err = c.EditSvc.WriteFile(context.Background(), "tok-contents.md", "ok")
	require.NoError(t, err)

	assertSingleLoadSourceInvariants(t)
}

func assertSingleLoadSourceInvariants(t *testing.T) {
	t.Helper()
	// Confirm the 4 redundant per-reader config loader helpers were retired.
	for _, fname := range []string{"wire.go", "wire_helpers.go"} {
		raw, readErr := os.ReadFile(fname)
		require.NoError(t, readErr)
		src := string(raw)
		for _, retired := range []string{
			"loadAuthTokenFileConfig",
			"loadAdvanceGuardConfig",
			"loadTagEnforcementConfig",
			"loadBrowsableFoldersConfig",
		} {
			require.NotContains(t, src, retired, "retired helper %s still in %s", retired, fname)
		}
		if fname == "wire.go" {
			start := strings.Index(src, "func WireServicesWithConfig(")
			end := strings.Index(src, "func WireServices(")
			require.Greater(t, start, -1)
			require.Greater(t, end, start)
			body := src[start:end]
			require.Equal(t, 1, strings.Count(body, "config.NewManager("), "WireServicesWithConfig must construct config.Manager once")
			require.Equal(t, 1, strings.Count(body, ".Load()"), "WireServicesWithConfig must load .sharkconfig.json once")
		}
	}
}
