package commands

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/jwwelbor/shark-task-manager/internal/cli"
	"github.com/jwwelbor/shark-task-manager/internal/models"
	"github.com/jwwelbor/shark-task-manager/internal/repository"
	"github.com/jwwelbor/shark-task-manager/internal/repository/repoerr"
	"github.com/jwwelbor/shark-task-manager/internal/services"
	"github.com/spf13/cobra"
	"github.com/stretchr/testify/require"
)

func TestExitCodeSweep_NoOsExitInCommands(t *testing.T) {
	fset := token.NewFileSet()
	entries, err := os.ReadDir(".")
	require.NoError(t, err)
	for _, e := range entries {
		if e.IsDir() || !strings.HasSuffix(e.Name(), ".go") || strings.HasSuffix(e.Name(), "_test.go") {
			continue
		}
		f, parseErr := parser.ParseFile(fset, e.Name(), nil, 0)
		require.NoError(t, parseErr)
		ast.Inspect(f, func(n ast.Node) bool {
			call, ok := n.(*ast.CallExpr)
			if !ok {
				return true
			}
			sel, ok := call.Fun.(*ast.SelectorExpr)
			if !ok {
				return true
			}
			ident, ok := sel.X.(*ast.Ident)
			if ok && ident.Name == "os" && sel.Sel.Name == "Exit" {
				t.Errorf("forbidden os.Exit call at %s", fset.Position(call.Pos()))
			}
			return true
		})
	}
}

func TestExitCodeSweep_NoUnsafeInCLIPackage(t *testing.T) {
	dir := filepath.Join("..", "..", "cli")
	fset := token.NewFileSet()
	entries, err := os.ReadDir(dir)
	require.NoError(t, err)
	for _, e := range entries {
		if e.IsDir() || !strings.HasSuffix(e.Name(), ".go") || strings.HasSuffix(e.Name(), "_test.go") {
			continue
		}
		f, parseErr := parser.ParseFile(fset, filepath.Join(dir, e.Name()), nil, parser.ImportsOnly)
		require.NoError(t, parseErr)
		for _, imp := range f.Imports {
			require.NotEqual(t, `"unsafe"`, imp.Path.Value, "unsafe import in %s", e.Name())
		}
	}
}

// TestExitCodeSweep_TimeoutOrderAfterInit checks P1: every context.WithTimeout
// call in non-test command handlers (excluding init.go, run_leases.go,
// run_session.go) is preceded in its enclosing function body by initCommandDB
// or safeCallGetter.
func TestExitCodeSweep_TimeoutOrderAfterInit(t *testing.T) {
	exempt := map[string]bool{"init.go": true, "run_leases.go": true, "run_session.go": true}
	fset := token.NewFileSet()
	entries, err := os.ReadDir(".")
	require.NoError(t, err)
	checked := 0
	for _, e := range entries {
		if e.IsDir() || !strings.HasSuffix(e.Name(), ".go") || strings.HasSuffix(e.Name(), "_test.go") || exempt[e.Name()] {
			continue
		}
		f, parseErr := parser.ParseFile(fset, e.Name(), nil, 0)
		require.NoError(t, parseErr)
		checked += checkFileTimeoutOrder(t, fset, e.Name(), f)
	}
	require.GreaterOrEqual(t, checked, 29, "expected at least 29 timeout handlers checked")
}

func checkFileTimeoutOrder(t *testing.T, fset *token.FileSet, name string, f *ast.File) int {
	t.Helper()
	checked := 0
	ast.Inspect(f, func(n ast.Node) bool {
		body := funcBody(n)
		if body == nil {
			return true
		}
		firstTimeout := findFirstCallPos(body, isWithTimeoutCall)
		if firstTimeout == token.NoPos {
			return true
		}
		checked++
		firstInit := findFirstCallPos(body, isPreInitCall)
		if firstInit == token.NoPos || firstInit > firstTimeout {
			t.Errorf("%s: context.WithTimeout at %s is not preceded by initCommandDB/safeCallGetter", name, fset.Position(firstTimeout))
		}
		return true
	})
	return checked
}

func funcBody(n ast.Node) *ast.BlockStmt {
	switch fn := n.(type) {
	case *ast.FuncDecl:
		return fn.Body
	case *ast.FuncLit:
		return fn.Body
	default:
		return nil
	}
}

func isWithTimeoutCall(c *ast.CallExpr) bool {
	sel, ok := c.Fun.(*ast.SelectorExpr)
	if !ok {
		return false
	}
	ident, ok2 := sel.X.(*ast.Ident)
	return ok2 && ident.Name == "context" && sel.Sel.Name == "WithTimeout"
}

func isPreInitCall(c *ast.CallExpr) bool {
	if id, ok := c.Fun.(*ast.Ident); ok {
		return id.Name == "initCommandDB" || id.Name == "safeCallGetter"
	}
	if idx, ok := c.Fun.(*ast.IndexExpr); ok {
		id, ok2 := idx.X.(*ast.Ident)
		return ok2 && id.Name == "safeCallGetter"
	}
	return false
}

func findFirstCallPos(root ast.Node, match func(*ast.CallExpr) bool) token.Pos {
	best := token.NoPos
	ast.Inspect(root, func(n ast.Node) bool {
		if call, ok := n.(*ast.CallExpr); ok && match(call) {
			if best == token.NoPos || call.Pos() < best {
				best = call.Pos()
			}
		}
		return true
	})
	return best
}

func isolateUnopenableDBEnv(t *testing.T) {
	t.Helper()
	origJSON := cli.GlobalConfig.JSON
	origConfigFile, origDBPath := cli.GlobalConfig.ConfigFile, cli.GlobalConfig.DBPath
	dbFlag := cli.RootCmd.PersistentFlags().Lookup("db")
	require.NotNil(t, dbFlag)
	origDBVal, origDBChanged := dbFlag.Value.String(), dbFlag.Changed
	origEpic, origCtx, origResume := epicSvcOverride, contextSvcOverride, resumeSvcOverride
	badRoot := t.TempDir()
	badDBDir := t.TempDir()
	cfgJSON := fmt.Sprintf(`{"database":{"backend":"sqlite","url":%q}}`, badDBDir)
	require.NoError(t, os.WriteFile(filepath.Join(badRoot, ".sharkconfig.json"), []byte(cfgJSON), 0o600))
	t.Chdir(badRoot)
	t.Cleanup(func() {
		cli.GlobalConfig.JSON = origJSON
		cli.GlobalConfig.ConfigFile, cli.GlobalConfig.DBPath = origConfigFile, origDBPath
		if err := dbFlag.Value.Set(origDBVal); err != nil {
			t.Errorf("restore --db flag: %v", err)
		}
		dbFlag.Changed = origDBChanged
		epicSvcOverride, contextSvcOverride, resumeSvcOverride = origEpic, origCtx, origResume
		cli.ResetDB()
	})
	cli.GlobalConfig.JSON = true
	cli.GlobalConfig.ConfigFile, cli.GlobalConfig.DBPath = "", ""
	dbFlag.Changed = false
	epicSvcOverride, contextSvcOverride, resumeSvcOverride = nil, nil, nil
	cli.ResetDB()
}

func TestExitCodeSweep_UnopenableDBExits2WithoutPanic(t *testing.T) {
	isolateUnopenableDBEnv(t)

	handlers := []struct {
		name string
		run  func() error
	}{
		{"epic_get", func() error { return runEpicGet(&cobra.Command{}, []string{"E01"}) }},
		{"context_get", func() error { return runContextGet(&cobra.Command{}, []string{"E01"}) }},
		{"task_resume", func() error { return runTaskResume(&cobra.Command{}, []string{"E01-F01-001"}) }},
	}

	for _, h := range handlers {
		t.Run(h.name, func(t *testing.T) {
			var err error
			require.NotPanics(t, func() { err = h.run() })
			var exitErr *cli.ExitError
			require.ErrorAs(t, err, &exitErr)
			require.Equal(t, 2, exitErr.Code)
			out := captureFD(t, &os.Stdout, func() {
				cli.ErrorJSON(cli.CLIError{Code: cli.ErrCodeCommandError, Message: exitErr.Error()})
			})
			var parsed cli.CLIError
			require.NoError(t, json.Unmarshal([]byte(out), &parsed))
			require.True(t, parsed.Error)
		})
	}
}

type stubFeatureCmdSvc struct {
	featureCommandServicer
	listErr     error
	getFeature  *models.Feature
	getErr      error
	tasks       []*models.Task
	listTaskErr error
}

func (s *stubFeatureCmdSvc) ListFeaturesByEpicKey(context.Context, services.FeatureFilters) ([]*models.Feature, error) {
	return nil, s.listErr
}
func (s *stubFeatureCmdSvc) GetFeature(context.Context, string) (*models.Feature, error) {
	return s.getFeature, s.getErr
}
func (s *stubFeatureCmdSvc) ListTasksForFeature(context.Context, int64) ([]*models.Task, error) {
	return s.tasks, s.listTaskErr
}

type stubCtxCmdSvc struct {
	contextCommandServicer
	err error
}

func (s *stubCtxCmdSvc) GetContext(context.Context, models.EntityType, string) (*models.ContextData, error) {
	return nil, s.err
}

type stubResumeCmdSvc struct{ err error }

func (s *stubResumeCmdSvc) GetTaskResume(context.Context, string) (*services.TaskResumeContext, error) {
	return nil, s.err
}

func newFeatureCmdWithFlags(force bool) *cobra.Command {
	cmd := &cobra.Command{}
	cmd.Flags().Bool("force", force, "")
	cmd.Flags().String("epic", "", "")
	cmd.Flags().String("status", "", "")
	cmd.Flags().String("sort-by", "", "")
	cmd.Flags().Bool("show-all", false, "")
	cmd.Flags().Bool("all", false, "")
	cmd.Flags().StringSlice("tag", nil, "")
	cmd.SetContext(context.Background())
	return cmd
}

func TestExitCodeSweep_AllEightHandlersAndOuterPassThrough(t *testing.T) {
	origEpic, origFeat, origCtx, origResume := epicSvcOverride, featureSvcOverride, contextSvcOverride, resumeSvcOverride
	origComplete, origJSON, origNoColor := featureCompletionCall, cli.GlobalConfig.JSON, cli.GlobalConfig.NoColor
	t.Cleanup(func() {
		epicSvcOverride, featureSvcOverride, contextSvcOverride, resumeSvcOverride = origEpic, origFeat, origCtx, origResume
		featureCompletionCall, cli.GlobalConfig.JSON, cli.GlobalConfig.NoColor = origComplete, origJSON, origNoColor
	})

	errCases := []struct {
		name      string
		err       error
		want      int
		wantNoDNE bool
	}{
		{"deadline", context.DeadlineExceeded, 2, true},
		{"db_failure", fmt.Errorf("lookup failed: %w", repoerr.ErrDatabaseFailure), 2, true},
		{"wrapped_unmarked_db", fmt.Errorf("lookup failed: %w", errors.New("sql: database is closed")), 2, true},
		{"not_found", fmt.Errorf("entity missing: %w", repository.ErrNotFound), 1, false},
	}

	for _, tc := range errCases {
		for _, jsonMode := range []bool{false, true} {
			t.Run(fmt.Sprintf("%s/json=%v", tc.name, jsonMode), func(t *testing.T) {
				cli.GlobalConfig.JSON, cli.GlobalConfig.NoColor = jsonMode, true
				epicSvcOverride = &stubEpicMutationSvc{getErr: tc.err}
				featureSvcOverride = &stubFeatureCmdSvc{listErr: tc.err, getErr: tc.err}
				contextSvcOverride = &stubCtxCmdSvc{err: tc.err}
				resumeSvcOverride = &stubResumeCmdSvc{err: tc.err}
				featureCompletionCall = func(context.Context, string, bool) (*services.FeatureCompleteResult, error) {
					return nil, tc.err
				}
				assertOuterHandlerCode(t, jsonMode, tc.want, tc.wantNoDNE, func() error { return runEpicGet(&cobra.Command{}, []string{"E01"}) })
				assertOuterHandlerCode(t, jsonMode, tc.want, tc.wantNoDNE, func() error { return performEpicDelete(context.Background(), "E01", false) })
				assertOuterHandlerCode(t, jsonMode, tc.want, tc.wantNoDNE, func() error { return performEpicUpdate(context.Background(), "E01", &cobra.Command{}) })
				assertOuterHandlerCode(t, jsonMode, tc.want, tc.wantNoDNE, func() error { return runFeatureList(newFeatureCmdWithFlags(false), []string{"E01"}) })
				assertOuterHandlerCode(t, jsonMode, tc.want, tc.wantNoDNE, func() error { return runFeatureDelete(newFeatureCmdWithFlags(false), []string{"E01-F01"}) })
				assertOuterHandlerCode(t, jsonMode, tc.want, tc.wantNoDNE, func() error { return runFeatureComplete(newFeatureCmdWithFlags(false), []string{"E01-F01"}) })
				assertOuterHandlerCode(t, jsonMode, tc.want, tc.wantNoDNE, func() error { return runContextGet(newFeatureCmdWithFlags(false), []string{"E01"}) })
				assertOuterHandlerCode(t, jsonMode, tc.want, tc.wantNoDNE, func() error { return runTaskResume(newFeatureCmdWithFlags(false), []string{"E01-F01-001"}) })
			})
		}
	}

	assertOuterSpecialExitCodes(t)
}

func assertOuterSpecialExitCodes(t *testing.T) {
	t.Helper()
	t.Run("feature_delete_has_tasks_exit_1", func(t *testing.T) {
		cli.GlobalConfig.JSON = true
		featureSvcOverride = &stubFeatureCmdSvc{
			getFeature: &models.Feature{BaseEntity: models.BaseEntity{ID: 1, Key: "E01-F01"}},
			tasks:      []*models.Task{{BaseEntity: models.BaseEntity{ID: 10}}},
		}
		assertOuterHandlerCode(t, true, 1, true, func() error { return runFeatureDelete(newFeatureCmdWithFlags(false), []string{"E01-F01"}) })
	})

	t.Run("feature_complete_incomplete_exit_3_single_json", func(t *testing.T) {
		cli.GlobalConfig.JSON = true
		featureCompletionCall = func(context.Context, string, bool) (*services.FeatureCompleteResult, error) {
			return &services.FeatureCompleteResult{TotalCount: 1, RequiresForce: true, AffectedTasks: []string{"T-E01-F01-001"}}, nil
		}
		out := assertOuterHandlerCode(t, true, 3, true, func() error { return runFeatureComplete(newFeatureCmdWithFlags(false), []string{"E01-F01"}) })
		var parsed map[string]interface{}
		require.NoError(t, json.Unmarshal([]byte(out), &parsed))
		require.Equal(t, true, parsed["requires_force"])
	})

	t.Run("feature_list_unregistered_tag_exit_3", func(t *testing.T) {
		cli.GlobalConfig.JSON = false
		withTagServiceFactory(t, func() tagServiceIface { return &mockTagService{} })
		featureSvcOverride = &stubFeatureCmdSvc{listErr: &services.UnregisteredTagError{Name: "bogus"}}
		cmd := newFeatureCmdWithFlags(false)
		require.NoError(t, cmd.Flags().Set("tag", "bogus"))
		var err error
		_ = captureFD(t, &os.Stderr, func() { err = runFeatureList(cmd, []string{"E01"}) })
		require.ErrorContains(t, err, "exit code 3:")
	})
}

func assertOuterHandlerCode(t *testing.T, jsonMode bool, want int, wantNoDNE bool, run func() error) string {
	t.Helper()
	stream := &os.Stderr
	if jsonMode {
		stream = &os.Stdout
	}
	var err error
	out := captureFD(t, stream, func() { err = run() })
	var exitErr *cli.ExitError
	require.ErrorAs(t, err, &exitErr, "got err=%v out=%q", err, out)
	require.Equal(t, want, exitErr.Code)
	require.True(t, exitErr.Silent)
	if wantNoDNE {
		require.NotContains(t, out, "not found:")
		require.NotContains(t, out, "Epic E01 does not exist")
		require.NotContains(t, out, "Feature E01-F01 does not exist")
		require.NotContains(t, out, "shark epic list")
		require.NotContains(t, out, "shark feature list")
	}
	if jsonMode {
		var parsed map[string]interface{}
		require.NoError(t, json.Unmarshal([]byte(out), &parsed), "expected single JSON object, got: %s", out)
	}
	return out
}

func TestExitCodeSweep_AC04AndAC05SplitFileLengths(t *testing.T) {
	files := []string{
		filepath.Join("..", "services_global.go"),
		filepath.Join("..", "services_task_accessors.go"),
		filepath.Join("..", "services_domain_accessors.go"),
		"helpers.go",
		"helpers_scope.go",
		"helpers_error.go",
		"epic_display_helpers.go",
		"epic_json_helpers.go",
		"epic_mutation_helpers.go",
		"idea.go",
		"idea_convert.go",
	}
	for _, path := range files {
		raw, err := os.ReadFile(path)
		require.NoError(t, err, path)
		lines := strings.Count(string(raw), "\n")
		if len(raw) > 0 && raw[len(raw)-1] != '\n' {
			lines++
		}
		require.LessOrEqual(t, lines, 450, "%s has %d lines (AC-04/AC-05 max 450)", path, lines)
	}
}

func TestRenderIncompleteEpicCompletion_IncludesFeatureBreakdown(t *testing.T) {
	origJSON := cli.GlobalConfig.JSON
	t.Cleanup(func() { cli.GlobalConfig.JSON = origJSON })

	cli.GlobalConfig.JSON = false
	result := &services.EpicCompleteResult{
		EpicKey:         "E01",
		TotalCount:      3,
		RequiresForce:   true,
		StatusBreakdown: map[string]int{"todo": 2, "blocked": 1},
		IncompleteDetails: map[string]services.FeatureIncompleteDetails{
			"E01-F01": {
				TotalTasks:      3,
				IncompleteCount: 3,
				StatusBreakdown: map[string]int{"todo": 2, "blocked": 1},
			},
		},
	}
	var err error
	out := captureFD(t, &os.Stdout, func() { err = renderIncompleteEpicCompletion(result) })
	var exitErr *cli.ExitError
	require.ErrorAs(t, err, &exitErr)
	require.Equal(t, 3, exitErr.Code)
	require.Contains(t, out, "E01-F01: 3 tasks (3 incomplete) (2 todo, 1 blocked)")

	cli.GlobalConfig.JSON = true
	var jsonErr error
	jsonOut := captureFD(t, &os.Stdout, func() { jsonErr = renderIncompleteEpicCompletion(result) })
	var jsonExit *cli.ExitError
	require.ErrorAs(t, jsonErr, &jsonExit)
	require.Equal(t, 3, jsonExit.Code)
	var parsed map[string]interface{}
	require.NoError(t, json.Unmarshal([]byte(jsonOut), &parsed))
	require.Equal(t, true, parsed["requires_force"])
}

func TestExitCodeSweep_CLIErrorReturnsSilent(t *testing.T) {
	// Guard Q2: cli.Error calls in claim.go, status_advance.go, and
	// status_shared.go must not be followed by a non-silent error return.
	for _, fname := range []string{"claim.go", "status_advance.go", "status_shared.go"} {
		raw, err := os.ReadFile(fname)
		require.NoError(t, err)
		lines := strings.Split(string(raw), "\n")
		for i, line := range lines {
			if !strings.Contains(line, "cli.Error(") {
				continue
			}
			for j := i + 1; j < len(lines) && j <= i+12; j++ {
				trimmed := strings.TrimSpace(lines[j])
				if strings.HasPrefix(trimmed, "return ") {
					require.Contains(t, trimmed, "NewSilentExitError", "%s:%d returns unsilenced error after cli.Error: %s", fname, j+1, trimmed)
					break
				}
			}
		}
	}
}
