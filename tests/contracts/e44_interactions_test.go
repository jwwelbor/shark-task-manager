package contracts

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/jwwelbor/shark-task-manager/internal/cli"
	"github.com/jwwelbor/shark-task-manager/internal/cli/commands"
	"github.com/jwwelbor/shark-task-manager/internal/db"
	"github.com/jwwelbor/shark-task-manager/internal/repository"
	"github.com/jwwelbor/shark-task-manager/internal/services"
	viewerserver "github.com/jwwelbor/shark-task-manager/internal/viewer/server"
	"github.com/stretchr/testify/require"
)

func runIsolatedShark(t *testing.T, binary, dir string, args ...string) (string, string, int) {
	t.Helper()
	cmd := exec.Command(binary, args...)
	cmd.Dir = dir
	for _, entry := range os.Environ() {
		if strings.HasPrefix(entry, "SHARK_") || strings.HasPrefix(entry, "TURSO_") || strings.HasPrefix(entry, "WW_SHARK_") {
			continue
		}
		cmd.Env = append(cmd.Env, entry)
	}
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	err := cmd.Run()
	code := 0
	var exitErr *exec.ExitError
	if errors.As(err, &exitErr) {
		code = exitErr.ExitCode()
	} else {
		require.NoError(t, err)
	}
	return stdout.String(), stderr.String(), code
}

// TestTC_I01_CLITypedExitSingletonsAndServerWiring verifies cross-feature
// contract I-01 (E44-F01 -> E44-F02, E44-F03): typed *cli.ExitError,
// atomic singleton reset isolation, unchanged commands.DetectEntityType seam,
// and WireServicesWithConfig single project-config load.
func TestTC_I01_CLITypedExitSingletonsAndServerWiring(t *testing.T) {
	exitErr := cli.NewSilentExitError(2, context.DeadlineExceeded)
	require.Equal(t, 2, exitErr.Code)
	require.True(t, exitErr.Silent)
	require.ErrorIs(t, exitErr, context.DeadlineExceeded)

	require.Equal(t, "epic", commands.DetectEntityType("E01"))
	require.Equal(t, "feature", commands.DetectEntityType("E01-F01"))
	require.Equal(t, "task", commands.DetectEntityType("T-E01-F01-001"))

	cli.ResetServices()
	cli.ResetWorkflowService()
	t.Cleanup(func() {
		cli.ResetServices()
		cli.ResetWorkflowService()
	})
	wf1 := cli.GetWorkflowService()
	cli.ResetWorkflowService()
	wf2 := cli.GetWorkflowService()
	require.NotNil(t, wf1)
	require.NotNil(t, wf2)
	require.NotSame(t, wf1, wf2)

	sqlDB, err := db.InitDB(":memory:")
	require.NoError(t, err)
	repoDB := repository.NewDB(sqlDB)
	t.Cleanup(func() { _ = repoDB.Close() })

	container, err := viewerserver.WireServicesWithConfig(repoDB, t.TempDir())
	require.NoError(t, err)
	require.NotNil(t, container.TaskService)
	require.NotNil(t, container.FeatureService)
	require.NotNil(t, container.ViewerService)
}

// TestTC_I02_ValidateAndPreflightExitPropagation verifies cross-feature
// contract I-02 (E44-F01 -> E44-F04) end-to-end against the built shark binary.
func TestTC_I02_ValidateAndPreflightExitPropagation(t *testing.T) {
	binary := b091Binary(t)
	proj := newB091Project(t, binary)

	_, _, code := runIsolatedShark(t, binary, proj.dir, "admin", "validate", "--db", proj.db)
	require.Equal(t, 0, code)

	// Create a task and delete its file so admin validate reports an integrity error.
	proj.ok("task", "create", "E01", "F01", "Missing file task")
	var taskFile string
	err := filepath.WalkDir(filepath.Join(proj.dir, "docs"), func(p string, d os.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		if !d.IsDir() && strings.Contains(d.Name(), "T-E01-F01-001") {
			taskFile = p
		}
		return nil
	})
	require.NoError(t, err)
	require.NotEmpty(t, taskFile, "expected created task markdown file")
	require.NoError(t, os.Remove(taskFile))
	out, _, code := runIsolatedShark(t, binary, proj.dir, "admin", "validate", "--db", proj.db)
	require.Equal(t, 1, code, "validate output: %s", out)

	assertValidateJSONExit(t, binary, proj.dir, 1, false, "admin", "validate", "--json", "--db", proj.db)
	assertValidateJSONExit(t, binary, proj.dir, 1, false, "admin", "validate", "--json", "--verbose", "--db", proj.db)
	assertValidateJSONExit(t, binary, proj.dir, 2, true, "admin", "validate", "--json", "--db", t.TempDir())

	stdout, _, code := runIsolatedShark(t, binary, proj.dir, "admin", "workflow", "validate-actions", "--level=bogus", "--json")
	require.Equal(t, 1, code)
	var parsed map[string]interface{}
	require.NoError(t, json.Unmarshal([]byte(stdout), &parsed), "expected single JSON object, got: %s", stdout)
	require.Equal(t, true, parsed["error"])

	badDBDir := t.TempDir()
	stdout, stderr, code := runIsolatedShark(t, binary, proj.dir, "epic", "get", "E01", "--json", "--db", badDBDir)
	require.Equal(t, 2, code, "stdout=%s stderr=%s", stdout, stderr)
	require.NotContains(t, stdout+stderr, "does not exist")
	require.NotContains(t, stdout+stderr, "goroutine ")
	var dbErr map[string]interface{}
	require.NoError(t, json.Unmarshal([]byte(stdout), &dbErr), "expected single JSON object, got: %s", stdout)
	require.Equal(t, true, dbErr["error"])
}

func assertValidateJSONExit(t *testing.T, binary, dir string, wantCode int, wantErrFlag bool, args ...string) {
	t.Helper()
	stdout, stderr, code := runIsolatedShark(t, binary, dir, args...)
	require.Equal(t, wantCode, code, "args=%v stdout=%s stderr=%s", args, stdout, stderr)
	var parsed map[string]interface{}
	require.NoError(t, json.Unmarshal([]byte(stdout), &parsed), "expected single JSON object for %v, got: %s", args, stdout)
	if wantErrFlag {
		require.Equal(t, true, parsed["error"])
	}
}

// TestTC_I03_DecomposedSprintViewerAndFileScopeSeams verifies cross-feature
// contract I-03 (E44-F02 -> E44-F03) in package contracts, where
// testDefaultExternalTaskLookupFromDB is guaranteed nil (matching production).
func TestTC_I03_DecomposedSprintViewerAndFileScopeSeams(t *testing.T) {
	root, sqlDB := e43F02SetupCLIProject(t)
	seedE44F02ExternalDepSprint(t, sqlDB)
	writeE44F02ScopeFiles(t, root)

	cliSprintSvc := cli.GetSprintService()
	readiness, err := cliSprintSvc.GetSprintReadiness(context.Background(), "S001")
	require.NoError(t, err)
	require.Equal(t, 20, readiness.Factors[1].Score, "CLI GetSprintService must inject external task lookup repo")

	planView, err := cliSprintSvc.PlanSprint(context.Background(), "S001")
	require.NoError(t, err)
	require.NotNil(t, planView.Readiness)
	require.Equal(t, 20, planView.Readiness.Factors[1].Score)

	repoDB := repository.NewDB(sqlDB)
	container, err := viewerserver.WireServicesWithConfig(repoDB, root)
	require.NoError(t, err)
	overview, err := container.ViewerService.SprintOverview(context.Background(), "S001")
	require.NoError(t, err)
	require.Equal(t, 20, overview.Readiness.Factors[1].Score, "Viewer WireServicesWithConfig must inject external task lookup repo")

	assertE44F02SharedFileScope(t, container.ViewerService, container.EditSvc)
}

func assertE44F02SharedFileScope(t *testing.T, viewerSvc *services.ViewerService, editSvc *services.EditService) {
	t.Helper()
	ctx := context.Background()
	resp, err := viewerSvc.FileByPath(ctx, "docs/ok.md")
	require.NoError(t, err)
	require.True(t, resp.Exists)

	var secErr *services.SecurityError
	_, err = viewerSvc.FileByPath(ctx, ".env")
	require.ErrorAs(t, err, &secErr)
	_, err = editSvc.WriteFile(ctx, "main.go", "package main\n")
	require.ErrorAs(t, err, &secErr)
	_, err = editSvc.WriteFile(ctx, "docs/ok.md", "updated\n")
	require.NoError(t, err)
}
