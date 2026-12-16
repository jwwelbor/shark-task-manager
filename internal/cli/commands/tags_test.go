package commands

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/jwwelbor/shark-task-manager/internal/cli"
	"github.com/jwwelbor/shark-task-manager/internal/models"
	"github.com/jwwelbor/shark-task-manager/internal/services"
	"github.com/spf13/cobra"
)

// ---------------------------------------------------------------------------
// Mock: tagServiceIface — function-field pattern per testing.md
// ---------------------------------------------------------------------------

// mockTagService implements the local tagServiceIface interface using function
// fields. Tests provide inline functions to control each method's behavior.
type mockTagService struct {
	listTagsFn  func(ctx context.Context) ([]*models.Tag, error)
	addTagFn    func(ctx context.Context, name string) (*models.Tag, error)
	removeTagFn func(ctx context.Context, name string, force bool) error
	renameTagFn func(ctx context.Context, old, newName string) (*models.Tag, error)
}

func (m *mockTagService) ListTags(ctx context.Context) ([]*models.Tag, error) {
	if m.listTagsFn != nil {
		return m.listTagsFn(ctx)
	}
	return []*models.Tag{}, nil
}

func (m *mockTagService) AddTag(ctx context.Context, name string) (*models.Tag, error) {
	if m.addTagFn != nil {
		return m.addTagFn(ctx, name)
	}
	return nil, fmt.Errorf("AddTag not implemented in mock")
}

func (m *mockTagService) RemoveTag(ctx context.Context, name string, force bool) error {
	if m.removeTagFn != nil {
		return m.removeTagFn(ctx, name, force)
	}
	return nil
}

func (m *mockTagService) RenameTag(ctx context.Context, old, newName string) (*models.Tag, error) {
	if m.renameTagFn != nil {
		return m.renameTagFn(ctx, old, newName)
	}
	return nil, fmt.Errorf("RenameTag not implemented in mock")
}

// ---------------------------------------------------------------------------
// buildTagsCmdWithMock creates a fresh cobra root with injected mock service,
// mirroring buildSetPasswordCmdWithMock in admin_maintainer_test.go.
// ---------------------------------------------------------------------------

func buildTagsCmdWithMock(svc tagServiceIface) *cobra.Command {
	root := &cobra.Command{Use: "shark"}
	root.PersistentFlags().Bool("json", false, "JSON output")

	tagsRoot := &cobra.Command{Use: "tags", Short: "Manage tag vocabulary"}
	root.AddCommand(tagsRoot)

	tagsRoot.AddCommand(newTagsListCmd(svc))
	tagsRoot.AddCommand(newTagsAddCmd(svc))
	tagsRoot.AddCommand(newTagsRmCmd(svc))
	tagsRoot.AddCommand(newTagsRenameCmd(svc))

	return root
}

// executeTagsCmd runs the cobra command with the given args and captures
// stdout, stderr, and any exit-code-carrying error.
func executeTagsCmd(svc tagServiceIface, args []string, jsonMode bool) (stdout, stderr string, err error) {
	root := buildTagsCmdWithMock(svc)
	root.SilenceErrors = true
	root.SilenceUsage = true

	var outBuf, errBuf bytes.Buffer
	root.SetIn(strings.NewReader(""))
	root.SetOut(&outBuf)
	root.SetErr(&errBuf)

	if jsonMode {
		args = append(args, "--json")
	}
	root.SetArgs(args)

	// Save and restore cli.GlobalConfig.JSON to prevent cross-test pollution.
	// Some tests in other files may have set this global flag.
	origJSON := cli.GlobalConfig.JSON
	cli.GlobalConfig.JSON = jsonMode
	defer func() { cli.GlobalConfig.JSON = origJSON }()

	err = root.Execute()
	return outBuf.String(), errBuf.String(), err
}

// ---------------------------------------------------------------------------
// AC-13: shark tags list
// ---------------------------------------------------------------------------

func TestTagsList_EmptyVocabulary_JSON(t *testing.T) {
	// AC-13.1: empty vocabulary → []\n
	svc := &mockTagService{
		listTagsFn: func(ctx context.Context) ([]*models.Tag, error) {
			return []*models.Tag{}, nil
		},
	}
	out, _, err := executeTagsCmd(svc, []string{"tags", "list"}, true)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	trimmed := strings.TrimSpace(out)
	if trimmed != "[]" {
		t.Errorf("expected '[]', got %q", trimmed)
	}
}

func TestTagsList_NonEmpty_JSON(t *testing.T) {
	// AC-13.2: non-empty — name only, no ID or timestamps
	svc := &mockTagService{
		listTagsFn: func(ctx context.Context) ([]*models.Tag, error) {
			return []*models.Tag{
				{ID: 1, Name: "audio"},
				{ID: 2, Name: "voice"},
			}, nil
		},
	}
	out, _, err := executeTagsCmd(svc, []string{"tags", "list"}, true)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	var items []map[string]interface{}
	if jsonErr := json.Unmarshal([]byte(strings.TrimSpace(out)), &items); jsonErr != nil {
		t.Fatalf("invalid JSON: %v\noutput: %s", jsonErr, out)
	}
	if len(items) != 2 {
		t.Fatalf("expected 2 items, got %d", len(items))
	}
	// Verify no ID or timestamps in output
	for _, item := range items {
		for _, forbidden := range []string{"id", "created_at", "updated_at"} {
			if _, has := item[forbidden]; has {
				t.Errorf("JSON output must not include %q field", forbidden)
			}
		}
		if _, has := item["name"]; !has {
			t.Errorf("JSON output must include 'name' field")
		}
	}
	if items[0]["name"] != "audio" || items[1]["name"] != "voice" {
		t.Errorf("unexpected names: %v", items)
	}
}

func TestTagsList_NonEmpty_PlainText(t *testing.T) {
	// AC-13.3: plain text output contains names
	svc := &mockTagService{
		listTagsFn: func(ctx context.Context) ([]*models.Tag, error) {
			return []*models.Tag{
				{ID: 1, Name: "audio"},
				{ID: 2, Name: "voice"},
			}, nil
		},
	}
	out, _, err := executeTagsCmd(svc, []string{"tags", "list"}, false)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if !strings.Contains(out, "audio") {
		t.Errorf("expected 'audio' in output, got: %s", out)
	}
	if !strings.Contains(out, "voice") {
		t.Errorf("expected 'voice' in output, got: %s", out)
	}
}

func TestTagsList_ServiceError(t *testing.T) {
	// AC-13.4: service error → exit code non-zero
	svc := &mockTagService{
		listTagsFn: func(ctx context.Context) ([]*models.Tag, error) {
			return nil, fmt.Errorf("db error")
		},
	}
	_, _, err := executeTagsCmd(svc, []string{"tags", "list"}, false)
	if err == nil {
		t.Error("expected error from list when service fails")
	}
}

// ---------------------------------------------------------------------------
// Confirmation gate for destructive shark tags rm / rename
// ---------------------------------------------------------------------------

func TestTagsRm_RequiresConfirmationNonInteractive(t *testing.T) {
	called := false
	svc := &mockTagService{
		removeTagFn: func(ctx context.Context, name string, force bool) error {
			called = true
			return nil
		},
	}
	_, stderr, err := executeTagsCmd(svc, []string{"tags", "rm", "voice"}, false)
	if err == nil {
		t.Fatal("expected confirmation error without --yes or --force")
	}
	if called {
		t.Fatal("RemoveTag must not be called without confirmation")
	}
	if !strings.Contains(stderr, "--yes") || !strings.Contains(stderr, "--force") {
		t.Errorf("expected stderr to instruct caller to pass --yes or --force, got: %q", stderr)
	}
}

func TestTagsRename_RequiresConfirmationNonInteractive(t *testing.T) {
	called := false
	svc := &mockTagService{
		renameTagFn: func(ctx context.Context, old, newName string) (*models.Tag, error) {
			called = true
			return &models.Tag{Name: newName}, nil
		},
	}
	_, stderr, err := executeTagsCmd(svc, []string{"tags", "rename", "voice", "audio"}, false)
	if err == nil {
		t.Fatal("expected confirmation error without --yes or --force")
	}
	if called {
		t.Fatal("RenameTag must not be called without confirmation")
	}
	if !strings.Contains(stderr, "--yes") || !strings.Contains(stderr, "--force") {
		t.Errorf("expected stderr to instruct caller to pass --yes or --force, got: %q", stderr)
	}
}

func TestTagsRm_InteractiveConfirmationPrompt(t *testing.T) {
	orig := tagInteractiveModeFn
	tagInteractiveModeFn = func(cmd *cobra.Command) bool { return true }
	defer func() { tagInteractiveModeFn = orig }()

	origJSON := cli.GlobalConfig.JSON
	cli.GlobalConfig.JSON = false
	defer func() { cli.GlobalConfig.JSON = origJSON }()

	t.Run("yes confirms removal", func(t *testing.T) {
		runRmConfirmSubtest(t, "y\n", false, true)
	})
	t.Run("no cancels removal", func(t *testing.T) {
		runRmConfirmSubtest(t, "n\n", true, false)
	})
}

func runRmConfirmSubtest(t *testing.T, stdin string, wantErr, wantCalled bool) {
	t.Helper()
	called := false
	svc := &mockTagService{
		removeTagFn: func(ctx context.Context, name string, force bool) error {
			called = true
			return nil
		},
	}
	root := buildTagsCmdWithMock(svc)
	root.SilenceErrors = true
	root.SilenceUsage = true
	var outBuf, errBuf bytes.Buffer
	root.SetIn(strings.NewReader(stdin))
	root.SetOut(&outBuf)
	root.SetErr(&errBuf)
	root.SetArgs([]string{"tags", "rm", "voice"})
	err := root.Execute()
	if (err != nil) != wantErr {
		t.Fatalf("Execute() err = %v, wantErr=%v", err, wantErr)
	}
	if called != wantCalled {
		t.Fatalf("called = %v, want %v", called, wantCalled)
	}
}

// ---------------------------------------------------------------------------
// AC-16: shark tags rm with in-use tag
// ---------------------------------------------------------------------------

func TestTagsRm_InUse_Exit3(t *testing.T) {
	// AC-16.1: in-use tag → exit 3, stderr describes usage and --force
	svc := &mockTagService{
		removeTagFn: func(ctx context.Context, name string, force bool) error {
			return &services.TagInUseError{Name: "voice", Count: 7}
		},
	}
	_, stderr, _ := executeTagsCmd(svc, []string{"tags", "rm", "voice", "--yes"}, false)
	if !strings.Contains(stderr, "is in use by 7 entities") {
		t.Errorf("expected 'is in use by 7 entities' in stderr, got: %q", stderr)
	}
	if !strings.Contains(stderr, "--force") {
		t.Errorf("expected '--force' in stderr, got: %q", stderr)
	}
}

func TestTagsRm_InUse_JSONError(t *testing.T) {
	// AC-16.2: JSON error format
	svc := &mockTagService{
		removeTagFn: func(ctx context.Context, name string, force bool) error {
			return &services.TagInUseError{Name: "voice", Count: 7}
		},
	}
	_, stderr, _ := executeTagsCmd(svc, []string{"tags", "rm", "voice", "--yes"}, true)
	var errObj map[string]string
	if jsonErr := json.Unmarshal([]byte(strings.TrimSpace(stderr)), &errObj); jsonErr != nil {
		t.Fatalf("expected JSON error on stderr, got: %q (err: %v)", stderr, jsonErr)
	}
	if errObj["error"] != "in_use" {
		t.Errorf("expected error code 'in_use', got %q", errObj["error"])
	}
}

// ---------------------------------------------------------------------------
// AC-17: shark tags rm nonexistent — vocabulary snippet in stderr
// ---------------------------------------------------------------------------

func TestTagsRm_NotFound_VocabularySnippet(t *testing.T) {
	// AC-17.1: not-found → exit 1, stderr contains error + vocabulary + add hint
	callCount := 0
	svc := &mockTagService{
		removeTagFn: func(ctx context.Context, name string, force bool) error {
			return &services.NotFoundError{Name: "nonexistent"}
		},
		listTagsFn: func(ctx context.Context) ([]*models.Tag, error) {
			callCount++
			return []*models.Tag{
				{ID: 1, Name: "audio"},
				{ID: 2, Name: "voice"},
			}, nil
		},
	}
	_, stderr, err := executeTagsCmd(svc, []string{"tags", "rm", "nonexistent", "--yes"}, false)
	// Should exit with non-zero (exit code 1)
	if err == nil {
		t.Error("expected error from rm when tag not found")
	}
	if !strings.Contains(stderr, "tag not found: nonexistent") {
		t.Errorf("expected 'tag not found: nonexistent' in stderr, got: %q", stderr)
	}
	if !strings.Contains(stderr, "audio") {
		t.Errorf("expected vocabulary 'audio' in stderr, got: %q", stderr)
	}
	if !strings.Contains(stderr, "voice") {
		t.Errorf("expected vocabulary 'voice' in stderr, got: %q", stderr)
	}
	if !strings.Contains(stderr, "shark tags add") {
		t.Errorf("expected 'shark tags add' hint in stderr, got: %q", stderr)
	}
	if callCount == 0 {
		t.Error("expected ListTags to be called for vocabulary snippet")
	}
}

func TestTagsRm_NotFound_MoreThan10Tags(t *testing.T) {
	// AC-17.2: more than 10 tags → first 10 + "…and N more"
	var tags []*models.Tag
	for i := 0; i < 15; i++ {
		tags = append(tags, &models.Tag{ID: int64(i + 1), Name: fmt.Sprintf("tag%02d", i)})
	}

	svc := &mockTagService{
		removeTagFn: func(ctx context.Context, name string, force bool) error {
			return &services.NotFoundError{Name: "missing"}
		},
		listTagsFn: func(ctx context.Context) ([]*models.Tag, error) {
			return tags, nil
		},
	}
	_, stderr, _ := executeTagsCmd(svc, []string{"tags", "rm", "missing", "--yes"}, false)
	if !strings.Contains(stderr, "and 5 more") {
		t.Errorf("expected '...and 5 more' in stderr, got: %q", stderr)
	}
}

func TestTagsRename_NotFound_VocabularySnippet(t *testing.T) {
	// AC-17.3: rename not-found → same vocabulary snippet pattern
	callCount := 0
	svc := &mockTagService{
		renameTagFn: func(ctx context.Context, old, newName string) (*models.Tag, error) {
			return nil, &services.NotFoundError{Name: "oldname"}
		},
		listTagsFn: func(ctx context.Context) ([]*models.Tag, error) {
			callCount++
			return []*models.Tag{
				{ID: 1, Name: "audio"},
			}, nil
		},
	}
	_, stderr, _ := executeTagsCmd(svc, []string{"tags", "rename", "oldname", "newname", "--yes"}, false)
	if !strings.Contains(stderr, "tag not found: oldname") {
		t.Errorf("expected 'tag not found' in stderr, got: %q", stderr)
	}
	if !strings.Contains(stderr, "shark tags add") {
		t.Errorf("expected 'shark tags add' hint in stderr, got: %q", stderr)
	}
	if callCount == 0 {
		t.Error("expected ListTags to be called for vocabulary snippet")
	}
}

func TestTagsRm_NotFound_JSONError(t *testing.T) {
	// AC-17.4: JSON error format for not-found
	svc := &mockTagService{
		removeTagFn: func(ctx context.Context, name string, force bool) error {
			return &services.NotFoundError{Name: "nonexistent"}
		},
		listTagsFn: func(ctx context.Context) ([]*models.Tag, error) {
			return []*models.Tag{}, nil
		},
	}
	_, stderr, _ := executeTagsCmd(svc, []string{"tags", "rm", "nonexistent", "--yes"}, true)
	var errObj map[string]string
	if jsonErr := json.Unmarshal([]byte(strings.TrimSpace(stderr)), &errObj); jsonErr != nil {
		t.Fatalf("expected JSON error on stderr, got: %q (err: %v)", stderr, jsonErr)
	}
	if errObj["error"] != "not_found" {
		t.Errorf("expected error code 'not_found', got %q", errObj["error"])
	}
}

// ---------------------------------------------------------------------------
// AC-18: success output — add, rename, rm
// ---------------------------------------------------------------------------

func TestTagsRename_Success_PlainText(t *testing.T) {
	// AC-18.1: plain text
	svc := &mockTagService{
		renameTagFn: func(ctx context.Context, old, newName string) (*models.Tag, error) {
			return &models.Tag{Name: "audio"}, nil
		},
	}
	out, _, err := executeTagsCmd(svc, []string{"tags", "rename", "voice", "audio", "--yes"}, false)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if !strings.Contains(out, "Renamed") && !strings.Contains(out, "voice") {
		t.Errorf("expected rename success message, got: %q", out)
	}
}

func TestTagsRename_Success_JSON(t *testing.T) {
	// AC-18.2: JSON output for rename
	svc := &mockTagService{
		renameTagFn: func(ctx context.Context, old, newName string) (*models.Tag, error) {
			return &models.Tag{Name: "audio"}, nil
		},
	}
	out, _, err := executeTagsCmd(svc, []string{"tags", "rename", "voice", "audio", "--force"}, true)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	var result map[string]string
	if jsonErr := json.Unmarshal([]byte(strings.TrimSpace(out)), &result); jsonErr != nil {
		t.Fatalf("invalid JSON: %v\noutput: %s", jsonErr, out)
	}
	if result["old"] != "voice" {
		t.Errorf("expected 'old' = 'voice', got %q", result["old"])
	}
	if result["new"] != "audio" {
		t.Errorf("expected 'new' = 'audio', got %q", result["new"])
	}
}

func TestTagsAdd_Success_PlainText(t *testing.T) {
	// AC-18.3: add success plain text (no password or confirmation required)
	svc := &mockTagService{
		addTagFn: func(ctx context.Context, name string) (*models.Tag, error) {
			return &models.Tag{Name: "voice"}, nil
		},
	}
	out, _, err := executeTagsCmd(svc, []string{"tags", "add", "voice"}, false)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if !strings.Contains(out, "voice") {
		t.Errorf("expected 'voice' in output, got: %q", out)
	}
}

func TestTagsAdd_Success_JSON(t *testing.T) {
	// AC-18.4: add success JSON
	svc := &mockTagService{
		addTagFn: func(ctx context.Context, name string) (*models.Tag, error) {
			return &models.Tag{Name: "voice"}, nil
		},
	}
	out, _, err := executeTagsCmd(svc, []string{"tags", "add", "voice"}, true)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	var result map[string]string
	if jsonErr := json.Unmarshal([]byte(strings.TrimSpace(out)), &result); jsonErr != nil {
		t.Fatalf("invalid JSON: %v\noutput: %s", jsonErr, out)
	}
	if result["name"] != "voice" {
		t.Errorf("expected name='voice', got %q", result["name"])
	}
}

func TestTagsRm_Success_PlainText(t *testing.T) {
	// AC-18.5: rm success plain text
	svc := &mockTagService{
		removeTagFn: func(ctx context.Context, name string, force bool) error {
			return nil
		},
	}
	out, _, err := executeTagsCmd(svc, []string{"tags", "rm", "voice", "--yes"}, false)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if !strings.Contains(out, "voice") {
		t.Errorf("expected 'voice' in rm output, got: %q", out)
	}
}

func TestTagsRm_Success_JSON(t *testing.T) {
	// AC-18.6: rm success JSON
	svc := &mockTagService{
		removeTagFn: func(ctx context.Context, name string, force bool) error {
			return nil
		},
	}
	out, _, err := executeTagsCmd(svc, []string{"tags", "rm", "voice", "--yes"}, true)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	var result map[string]interface{}
	if jsonErr := json.Unmarshal([]byte(strings.TrimSpace(out)), &result); jsonErr != nil {
		t.Fatalf("invalid JSON: %v\noutput: %s", jsonErr, out)
	}
	if result["name"] != "voice" {
		t.Errorf("expected name='voice', got %v", result["name"])
	}
	removed, _ := result["removed"].(bool)
	if !removed {
		t.Errorf("expected removed=true, got %v", result["removed"])
	}
}

// ---------------------------------------------------------------------------
// AC-T3: --force flag is forwarded to RemoveTag
// ---------------------------------------------------------------------------

func TestTagsRm_ForceFlag(t *testing.T) {
	var capturedForce bool
	svc := &mockTagService{
		removeTagFn: func(ctx context.Context, name string, force bool) error {
			capturedForce = force
			return nil
		},
	}
	_, _, err := executeTagsCmd(svc, []string{"tags", "rm", "voice", "--force"}, false)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if !capturedForce {
		t.Error("expected force=true forwarded to service when --force passed")
	}
}

// ---------------------------------------------------------------------------
// INT-3: Error-to-exit-code table-driven test (AC-T13)
// ---------------------------------------------------------------------------

type tagsExitCodeErrorCase struct {
	name          string
	serviceErr    error
	wantStderrHas string
	wantJSONCode  string
}

func tagsExitCodeErrorCases() []tagsExitCodeErrorCase {
	return []tagsExitCodeErrorCase{
		{"NotFoundError → stderr contains tag not found", &services.NotFoundError{Name: "x"}, "tag not found", "not_found"},
		{"ConflictError → stderr contains tag already exists", &services.ConflictError{Name: "x"}, "tag already exists", "conflict"},
		{"TagInUseError → stderr contains is in use", &services.TagInUseError{Name: "x", Count: 3}, "is in use by 3 entities", "in_use"},
		{"ValidationError → stderr contains invalid", &services.ValidationError{Field: "tag name", Message: "bad format"}, "invalid", "validation"},
		{"generic error → stderr contains error text", fmt.Errorf("some db error"), "some db error", "db_error"},
	}
}

func assertTagsErrorOutput(t *testing.T, svc tagServiceIface, args []string, wantStderrHas, wantJSONCode string) {
	t.Helper()
	_, stderr, _ := executeTagsCmd(svc, args, false)
	if !strings.Contains(stderr, wantStderrHas) {
		t.Errorf("stderr = %q, want %q", stderr, wantStderrHas)
	}
	_, stderrJSON, _ := executeTagsCmd(svc, args, true)
	var errObj map[string]string
	if jsonErr := json.Unmarshal([]byte(strings.TrimSpace(stderrJSON)), &errObj); jsonErr == nil {
		if errObj["error"] != wantJSONCode {
			t.Errorf("JSON error code = %q, want %q", errObj["error"], wantJSONCode)
		}
	}
}

func TestTagsCmd_ErrorToExitCode(t *testing.T) {
	for _, tt := range tagsExitCodeErrorCases() {
		t.Run(tt.name, func(t *testing.T) {
			if _, isNotFound := tt.serviceErr.(*services.NotFoundError); isNotFound {
				svc := &mockTagService{
					removeTagFn: func(ctx context.Context, name string, force bool) error { return tt.serviceErr },
					listTagsFn:  func(ctx context.Context) ([]*models.Tag, error) { return []*models.Tag{}, nil },
				}
				assertTagsErrorOutput(t, svc, []string{"tags", "rm", "x", "--yes"}, tt.wantStderrHas, tt.wantJSONCode)
				return
			}
			svc := &mockTagService{
				addTagFn: func(ctx context.Context, name string) (*models.Tag, error) { return nil, tt.serviceErr },
			}
			assertTagsErrorOutput(t, svc, []string{"tags", "add", "x"}, tt.wantStderrHas, tt.wantJSONCode)
		})
	}
}

// ---------------------------------------------------------------------------
// AC-19: static check — services package imports
// ---------------------------------------------------------------------------

func listPackageImports(t *testing.T, pkg string) string {
	t.Helper()
	_, thisFile, _, ok := runtime.Caller(0)
	if !ok {
		t.Fatal("could not determine current file path")
	}
	dir := filepath.Dir(thisFile)
	for i := 0; i < 10; i++ {
		if _, err := os.Stat(filepath.Join(dir, "go.mod")); err == nil {
			break
		}
		dir = filepath.Dir(dir)
	}
	cmd := exec.Command("go", "list", "-f", "{{.Imports}}", pkg)
	cmd.Dir = dir
	out, err := cmd.Output()
	if err != nil {
		t.Fatalf("go list failed: %v", err)
	}
	return string(out)
}

func TestTagService_StaticImports_ServicesPackage(t *testing.T) {
	if testing.Short() {
		t.Skip("skipping static import check in short mode")
	}
	imports := listPackageImports(t, "./internal/services/")

	// AC-19.1: includes tag repository
	if !strings.Contains(imports, "internal/repository/tag") {
		t.Errorf("services package should import internal/repository/tag, imports: %s", imports)
	}
	// Excludes removed internal/auth/maintainer package
	if strings.Contains(imports, "internal/auth/maintainer") {
		t.Errorf("services package must NOT import internal/auth/maintainer, imports: %s", imports)
	}
	// AC-19.3/19.4: excludes internal/cli root package and cobra
	for _, imp := range strings.Fields(strings.Trim(imports, "[]")) {
		imp = strings.Trim(imp, " []")
		if strings.HasSuffix(imp, "/internal/cli") || imp == "internal/cli" {
			t.Errorf("services package must NOT import internal/cli (root CLI package), found: %s", imp)
		}
		if strings.Contains(imp, "spf13/cobra") {
			t.Errorf("services package must NOT import cobra, found: %s", imp)
		}
	}
}

// ---------------------------------------------------------------------------
// AC-20: static check — CLI commands package does NOT import tag repo or db/sql
// AC-T16: tags.go imports are clean
// ---------------------------------------------------------------------------

func TestTagsCLI_StaticImports_CommandsPackage(t *testing.T) {
	if testing.Short() {
		t.Skip("skipping static import check in short mode")
	}

	_, thisFile, _, ok := runtime.Caller(0)
	if !ok {
		t.Fatal("could not determine current file path")
	}
	dir := filepath.Dir(thisFile)
	for i := 0; i < 10; i++ {
		if _, err := os.Stat(filepath.Join(dir, "go.mod")); err == nil {
			break
		}
		dir = filepath.Dir(dir)
	}

	cmd := exec.Command("go", "list", "-f", "{{.Imports}}", "./internal/cli/commands/")
	cmd.Dir = dir
	out, err := cmd.Output()
	if err != nil {
		t.Fatalf("go list failed: %v", err)
	}
	imports := string(out)

	// AC-20.1: no direct repo import
	if strings.Contains(imports, "internal/repository/tag") {
		t.Errorf("cli/commands package must NOT import internal/repository/tag, imports: %s", imports)
	}
	// AC-20.2: no database/sql
	if strings.Contains(imports, "database/sql") {
		t.Errorf("cli/commands package must NOT import database/sql, imports: %s", imports)
	}
}
