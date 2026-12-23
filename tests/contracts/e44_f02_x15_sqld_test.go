//go:build sqld

package contracts

import (
	"context"
	"testing"

	"github.com/jwwelbor/shark-task-manager/internal/cli"
	"github.com/jwwelbor/shark-task-manager/internal/db"
	"github.com/jwwelbor/shark-task-manager/internal/dbinit"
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

	e44F02BindCLIToProjectRoot(t, root)
	cliSprintSvc := cli.GetSprintService()
	readiness, err := cliSprintSvc.GetSprintReadiness(ctx, "S001")
	require.NoError(t, err)
	require.Equal(t, 20, readiness.Factors[1].Score)

	planView, err := cliSprintSvc.PlanSprint(ctx, "S001")
	require.NoError(t, err)
	require.NotNil(t, planView.Readiness)
	require.Equal(t, 20, planView.Readiness.Factors[1].Score)

	container, err := viewerserver.WireServicesWithConfig(repoDB, root)
	require.NoError(t, err)

	overview, err := container.ViewerService.SprintOverview(ctx, "S001")
	require.NoError(t, err)
	require.Equal(t, 20, overview.Readiness.Factors[1].Score)

	assertE44F02ViewerReads(t, ctx, container.ViewerService)
	assertE44F02SharedFileScope(t, container.ViewerService, container.EditSvc)
}

func e44F02BindCLIToProjectRoot(t *testing.T, root string) {
	t.Helper()
	e43F02ClearDBEnv(t)
	prevJSON := cli.GlobalConfig.JSON
	prevCfgFile := cli.GlobalConfig.ConfigFile
	prevDBPath := cli.GlobalConfig.DBPath
	cli.GlobalConfig.JSON = false
	cli.GlobalConfig.ConfigFile = ""
	cli.GlobalConfig.DBPath = ""
	cli.ResetDB()
	cli.ResetServices()
	t.Chdir(root)
	t.Cleanup(func() {
		cli.ResetDB()
		cli.ResetServices()
		cli.GlobalConfig.JSON = prevJSON
		cli.GlobalConfig.ConfigFile = prevCfgFile
		cli.GlobalConfig.DBPath = prevDBPath
	})
}
