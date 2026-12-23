//go:build sqld

package contracts

import (
	"context"
	"testing"

	"github.com/jwwelbor/shark-task-manager/internal/db"
	"github.com/jwwelbor/shark-task-manager/internal/dbinit"
	"github.com/jwwelbor/shark-task-manager/internal/services"
	viewerserver "github.com/jwwelbor/shark-task-manager/internal/viewer/server"
	"github.com/stretchr/testify/require"
)

// TestSQLD_X15_F02_SprintViewerOverSQLD verifies the E43 -> E44-F02 X-15
// service-consumer contract against a live local sqld 0.24.32 instance,
// proving production SprintExternalTaskLookupRepo wiring and Schema v37
// entity_history viewer reads with testDefaultExternalTaskLookupFromDB nil.
func TestSQLD_X15_F02_SprintViewerOverSQLD(t *testing.T) {
	ctx := context.Background()
	_, libsqlURL := startContractSQLD(t)
	root := writeSQLDSharkConfig(t, libsqlURL, false)

	repoDB, err := dbinit.Init(ctx, dbinit.Options{ProjectRoot: root})
	require.NoError(t, err)
	t.Cleanup(func() { _ = repoDB.Close() })

	var version int
	require.NoError(t, repoDB.QueryRowContext(ctx, "SELECT MAX(version) FROM schema_version").Scan(&version))
	require.Equal(t, db.CurrentSchemaVersion, version)

	seedE44F02ExternalDepSprint(t, repoDB.DB)
	writeE44F02ScopeFiles(t, root)

	container, err := viewerserver.WireServicesWithConfig(repoDB, root)
	require.NoError(t, err)

	overview, err := container.ViewerService.SprintOverview(ctx, "S001")
	require.NoError(t, err)
	require.Equal(t, 20, overview.Readiness.Factors[1].Score)

	hier, err := container.ViewerService.Hierarchy(ctx, services.HierarchyOptions{})
	require.NoError(t, err)
	require.Len(t, hier.Epics, 1)
	require.Equal(t, 2, hier.Epics[0].Features[0].TaskCount)

	hist, err := container.ViewerService.History(ctx, "T-E01-F01-001")
	require.NoError(t, err)
	require.Len(t, hist.Records, 1)
	require.Equal(t, "completed", hist.Records[0].ToStatus)

	ft, err := container.ViewerService.FeatureTasks(ctx, "E01-F01", services.FeatureTaskOptions{})
	require.NoError(t, err)
	require.Equal(t, 2, ft.Total)

	assertE44F02SharedFileScope(t, container.ViewerService, container.EditSvc)
}
