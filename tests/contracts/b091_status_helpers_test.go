package contracts

// Built-binary harness for the B091 status command characterization tests
// (plan assertion A15). Every test runs the real shark binary in a disposable
// project and asserts exit codes, output and database rows.

import (
	"bytes"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/stretchr/testify/require"
)

// b091Build holds the one shark binary the B091 tests share. TestMain removes
// its directory after the package's tests have run.
var b091Build struct {
	once        sync.Once
	dir, binary string
	err         error
}

func TestMain(m *testing.M) {
	unsetAmbientReviewContractEnv()
	cleanupProviderPath, err := setupContractProviderPATH()
	if err != nil {
		fmt.Fprintf(os.Stderr, "set up contract provider PATH: %v\n", err)
		os.Exit(1)
	}

	code := m.Run()
	if err := cleanupProviderPath(); err != nil {
		fmt.Fprintf(os.Stderr, "clean up contract provider PATH: %v\n", err)
		if code == 0 {
			code = 1
		}
	}
	if b091Build.dir != "" {
		if err := os.RemoveAll(b091Build.dir); err != nil {
			fmt.Fprintf(os.Stderr, "remove B091 build directory: %v\n", err)
			if code == 0 {
				code = 1
			}
		}
	}
	os.Exit(code)
}

func unsetAmbientReviewContractEnv() {
	for _, entry := range os.Environ() {
		name, _, _ := strings.Cut(entry, "=")
		if strings.HasPrefix(name, "REVIEW_") || strings.HasPrefix(name, "DEEP_REVIEW_") {
			_ = os.Unsetenv(name)
		}
	}
}

func cleanReviewContractEnv(extra ...string) []string {
	var env []string
	for _, entry := range os.Environ() {
		name, _, _ := strings.Cut(entry, "=")
		if strings.HasPrefix(name, "REVIEW_") || strings.HasPrefix(name, "DEEP_REVIEW_") {
			continue
		}
		env = append(env, entry)
	}
	return append(env, extra...)
}

func setupContractProviderPATH() (func() error, error) {
	originalPath, hadPath := os.LookupEnv("PATH")
	providerDir, err := os.MkdirTemp("", "contracts-provider-preflight-")
	if err != nil {
		return nil, fmt.Errorf("create contract provider shims: %w", err)
	}
	if err := writeResearchPreflightProviders(providerDir); err != nil {
		_ = os.RemoveAll(providerDir)
		return nil, fmt.Errorf("write contract provider shims: %w", err)
	}
	path := providerDir
	if hadPath && originalPath != "" {
		path += string(os.PathListSeparator) + originalPath
	}
	if err := os.Setenv("PATH", path); err != nil {
		_ = os.RemoveAll(providerDir)
		return nil, fmt.Errorf("set contract provider PATH: %w", err)
	}
	return func() error {
		var pathErr error
		if hadPath {
			pathErr = os.Setenv("PATH", originalPath)
		} else {
			pathErr = os.Unsetenv("PATH")
		}
		return errors.Join(pathErr, os.RemoveAll(providerDir))
	}, nil
}

// b091Binary returns the shark binary, building it on the first call. The
// binary outlives the calling test, so it is not placed in t.TempDir().
func b091Binary(t *testing.T) string {
	t.Helper()
	b091Build.once.Do(func() { b091Build.binary, b091Build.err = b091BuildShark() })
	require.NoError(t, b091Build.err)
	return b091Build.binary
}

func b091BuildShark() (string, error) {
	root, err := filepath.Abs(filepath.Join("..", ".."))
	if err != nil {
		return "", fmt.Errorf("locate module root: %w", err)
	}
	if b091Build.dir, err = os.MkdirTemp("", "b091-shark-"); err != nil {
		return "", fmt.Errorf("create build directory: %w", err)
	}
	binary := filepath.Join(b091Build.dir, "shark")
	build := exec.Command("go", "build", "-buildvcs=false", "-o", binary, "./cmd/shark")
	build.Dir = root
	if out, err := build.CombinedOutput(); err != nil {
		return "", fmt.Errorf("build shark: %w: %s", err, out)
	}
	return binary, nil
}

type b091Project struct {
	t      *testing.T
	binary string
	dir    string
	db     string
}

type b091Result struct {
	out  string // stdout and stderr combined
	json string // stdout only
	code int
}

// newB091Project initializes a disposable project holding epic E01 and feature
// E01-F01.
func newB091Project(t *testing.T, binary string) *b091Project {
	t.Helper()
	dir := t.TempDir()
	p := &b091Project{t: t, binary: binary, dir: dir, db: filepath.Join(dir, "shark-tasks.db")}
	p.ok("admin", "init", "--non-interactive")
	p.ok("epic", "create", "B091 epic")
	p.ok("feature", "create", "E01", "B091 feature")
	return p
}

// exec runs shark with extra environment entries and stdin text. Inherited
// SHARK_* variables are removed so the fixture never reaches a real database.
func (p *b091Project) exec(env []string, stdin string, args ...string) b091Result {
	p.t.Helper()
	cmd := exec.Command(p.binary, append(args, "--db", p.db, "--no-color")...)
	cmd.Dir = p.dir
	for _, entry := range os.Environ() {
		if !strings.HasPrefix(entry, "SHARK_") {
			cmd.Env = append(cmd.Env, entry)
		}
	}
	cmd.Env = append(cmd.Env, env...)
	cmd.Stdin = strings.NewReader(stdin)
	var stdout, combined bytes.Buffer
	locked := &b091LockedWriter{buffer: &combined}
	cmd.Stdout = &b091Tee{first: &stdout, second: locked}
	cmd.Stderr = locked
	err := cmd.Run()
	result := b091Result{out: combined.String(), json: stdout.String()}
	var exit *exec.ExitError
	if errors.As(err, &exit) {
		result.code = exit.ExitCode()
	} else {
		require.NoError(p.t, err)
	}
	return result
}

func (p *b091Project) run(args ...string) b091Result {
	p.t.Helper()
	return p.exec(nil, "", args...)
}

func (p *b091Project) ok(args ...string) b091Result {
	p.t.Helper()
	result := p.run(args...)
	require.Equal(p.t, 0, result.code, "shark %v: %s", args, result.out)
	return result
}

// fails asserts the exit code and every expected output fragment.
func (p *b091Project) fails(code int, fragments []string, args ...string) b091Result {
	p.t.Helper()
	result := p.run(args...)
	require.Equal(p.t, code, result.code, "shark %v: %s", args, result.out)
	for _, fragment := range fragments {
		require.Contains(p.t, result.out, fragment, "shark %v", args)
	}
	return result
}

func (p *b091Project) decode(result b091Result) map[string]any {
	p.t.Helper()
	var decoded map[string]any
	require.NoError(p.t, json.Unmarshal([]byte(result.json), &decoded), result.out)
	return decoded
}

// create runs a create command and returns the new entity key.
func (p *b091Project) create(args ...string) string {
	p.t.Helper()
	key, ok := p.decode(p.ok(append(args, "--json")...))["key"].(string)
	require.True(p.t, ok, "create %v returned no key", args)
	return key
}

func (p *b091Project) task() string {
	p.t.Helper()
	return p.create("task", "create", "E01", "F01", "B091 task")
}

// place positions a fixture entity; force is used only for positioning.
func (p *b091Project) place(key, status string) {
	p.t.Helper()
	p.ok("status", "set", key, status, "--force", "--reason", "fixture setup")
}

func (p *b091Project) status(key string) string {
	p.t.Helper()
	status, ok := p.decode(p.ok("get", key, "--json"))["status"].(string)
	require.True(p.t, ok, "get %s returned no status", key)
	return status
}

// config merges top-level entries into the project's .sharkconfig.json.
func (p *b091Project) config(entries map[string]any) {
	p.t.Helper()
	path := filepath.Join(p.dir, ".sharkconfig.json")
	data, err := os.ReadFile(path)
	require.NoError(p.t, err)
	var current map[string]any
	require.NoError(p.t, json.Unmarshal(data, &current))
	for key, value := range entries {
		current[key] = value
	}
	data, err = json.Marshal(current)
	require.NoError(p.t, err)
	require.NoError(p.t, os.WriteFile(path, data, 0o600))
}

// inlineTaskWorkflow replaces the task workflow with one holding a
// non-terminal status that has no transitions, and a terminal status that
// still lists one.
func (p *b091Project) inlineTaskWorkflow() {
	p.t.Helper()
	meta := map[string]any{"color": "gray", "phase": "development"}
	p.config(map[string]any{
		"status_flow": map[string]any{
			"draft": []string{"code_review"}, "code_review": []string{}, "completed": []string{"draft"},
		},
		"status_metadata":  map[string]any{"draft": meta, "code_review": meta, "completed": meta},
		"special_statuses": map[string]any{"_start_": []string{"draft"}, "_complete_": []string{"completed"}},
	})
}

func (p *b091Project) database() *sql.DB {
	p.t.Helper()
	database, err := sql.Open("sqlite", p.db)
	require.NoError(p.t, err)
	p.t.Cleanup(func() { _ = database.Close() })
	return database
}

// b091History is one entity_history row with NULL columns rendered as "".
type b091History struct {
	From, To, By, Notes, Rejection string
}

var b091Tables = map[string]string{"task": "tasks", "bug": "bugs", "feature": "features", "epic": "epics"}

// history returns an entity's rows in insertion order.
func (p *b091Project) history(entityType, key string) []b091History {
	p.t.Helper()
	query := `SELECT COALESCE(from_status,''), to_status, COALESCE(changed_by,''), COALESCE(notes,''),
		COALESCE(rejection_reason,'') FROM entity_history WHERE entity_type = ? AND entity_id =
		(SELECT id FROM ` + b091Tables[entityType] + ` WHERE key = ?) ORDER BY id`
	rows, err := p.database().Query(query, entityType, key)
	require.NoError(p.t, err)
	defer rows.Close()
	var history []b091History
	for rows.Next() {
		var row b091History
		require.NoError(p.t, rows.Scan(&row.From, &row.To, &row.By, &row.Notes, &row.Rejection))
		history = append(history, row)
	}
	require.NoError(p.t, rows.Err())
	return history
}

func (p *b091Project) lastHistory(entityType, key string) b091History {
	p.t.Helper()
	history := p.history(entityType, key)
	require.NotEmpty(p.t, history)
	return history[len(history)-1]
}

// in rebinds the project to a subtest so failures are reported against it.
func (p *b091Project) in(t *testing.T) *b091Project {
	clone := *p
	clone.t = t
	return &clone
}
