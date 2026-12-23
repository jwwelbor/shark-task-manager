//go:build sqld

package contracts

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/jwwelbor/shark-task-manager/internal/db"
	"github.com/jwwelbor/shark-task-manager/internal/dbinit"
	viewerserver "github.com/jwwelbor/shark-task-manager/internal/viewer/server"
	"github.com/stretchr/testify/require"
)

// TestSQLD_X15_F01_TursoServerConfigAndTimeoutClassification exercises the
// E43 -> E44-F01 X-15 consumer contract against a live local sqld 0.24.32
// instance and the built shark binary.
func TestSQLD_X15_F01_TursoServerConfigAndTimeoutClassification(t *testing.T) {
	ctx := context.Background()
	_, libsqlURL := startContractSQLD(t)
	root := writeSQLDSharkConfig(t, libsqlURL, false)

	repoDB, err := dbinit.Init(ctx, dbinit.Options{ProjectRoot: root})
	require.NoError(t, err)
	t.Cleanup(func() { _ = repoDB.Close() })

	var version int
	require.NoError(t, repoDB.QueryRowContext(ctx, "SELECT MAX(version) FROM schema_version").Scan(&version))
	require.Equal(t, db.CurrentSchemaVersion, version)

	container, err := viewerserver.WireServicesWithConfig(repoDB, root)
	require.NoError(t, err)
	require.NotNil(t, container.ViewerService)
	require.NotNil(t, container.EpicService)

	binary := b091Binary(t)
	stdout, stderr, code := runIsolatedShark(t, binary, root, "epic", "get", "E99", "--json")
	require.Equal(t, 1, code, "stdout=%s stderr=%s", stdout, stderr)
	var notFoundErr map[string]interface{}
	require.NoError(t, json.Unmarshal([]byte(stdout), &notFoundErr), "expected single JSON object, got: %s", stdout)
	require.Equal(t, true, notFoundErr["error"])

	badRoot := t.TempDir()
	require.NoError(t, os.WriteFile(
		filepath.Join(badRoot, ".sharkconfig.json"),
		[]byte(`{"database":{"backend":"turso","url":"libsql://127.0.0.1:1?tls=0"}}`),
		0o600,
	))
	stdout, stderr, code = runIsolatedShark(t, binary, badRoot, "epic", "get", "E01", "--json")
	require.Equal(t, 2, code, "stdout=%s stderr=%s", stdout, stderr)
	require.NotContains(t, stdout+stderr, "does not exist")
	require.NotContains(t, stdout+stderr, "goroutine ")
	var connErr map[string]interface{}
	require.NoError(t, json.Unmarshal([]byte(stdout), &connErr), "expected single JSON object, got: %s", stdout)
	require.Equal(t, true, connErr["error"])

	expiredCtx, cancel := context.WithDeadline(ctx, time.Now().Add(-time.Second))
	defer cancel()
	_, err = container.EpicService.GetEpic(expiredCtx, "E99")
	require.Error(t, err)
	require.ErrorIs(t, err, context.DeadlineExceeded)
}
