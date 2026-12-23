package contracts

import (
	"context"
	"net"
	"os"
	"path/filepath"
	"testing"

	"github.com/jwwelbor/shark-task-manager/internal/db"
	"github.com/jwwelbor/shark-task-manager/internal/dbinit"
	viewerserver "github.com/jwwelbor/shark-task-manager/internal/viewer/server"
	"github.com/stretchr/testify/require"
)

// TestX15_F01_CLIServerDBInitAndConfigLoader exercises the E43 -> E44-F01 X-15
// consumer seam on pure-Go SQLite: dbinit.LoadDatabaseConfig (strict mode),
// dbinit.ParseDatabaseConfig, dbinit.Init at Schema v37, WireServicesWithConfig,
// and viewerserver.StartServer.
func TestX15_F01_CLIServerDBInitAndConfigLoader(t *testing.T) {
	root := t.TempDir()
	dbPath := filepath.Join(root, "shark-tasks.db")
	cfgPath := filepath.Join(root, ".sharkconfig.json")
	cfgJSON := `{"database":{"backend":"sqlite","url":"` + dbPath + `"}}`
	require.NoError(t, os.WriteFile(cfgPath, []byte(cfgJSON), 0o600))

	dbCfg, err := dbinit.LoadDatabaseConfig(cfgPath, root, dbinit.LoadConfigOptions{FallbackOnLoadError: false})
	require.NoError(t, err)
	require.Equal(t, "sqlite", dbCfg.Backend)
	require.Equal(t, dbPath, dbCfg.URL)

	repoDB, err := dbinit.Init(context.Background(), dbinit.Options{ProjectRoot: root})
	require.NoError(t, err)
	t.Cleanup(func() { _ = repoDB.Close() })

	var version int
	require.NoError(t, repoDB.QueryRowContext(context.Background(), "SELECT MAX(version) FROM schema_version").Scan(&version))
	require.Equal(t, db.CurrentSchemaVersion, version)

	container, err := viewerserver.WireServicesWithConfig(repoDB, root)
	require.NoError(t, err)
	require.NotNil(t, container.ViewerService)

	ln, err := net.Listen("tcp", "127.0.0.1:0")
	require.NoError(t, err)
	ctx, cancel := context.WithCancel(context.Background())
	ready := make(chan struct{})
	done := make(chan error, 1)
	go func() {
		done <- viewerserver.StartServer(ctx, viewerserver.Options{Listener: ln, DB: repoDB, ProjectRoot: root, Ready: ready})
	}()
	<-ready
	cancel()
	require.NoError(t, <-done)
}
