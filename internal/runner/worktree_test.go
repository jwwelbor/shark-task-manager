package runner

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// ─── MockWorktreeCreator ──────────────────────────────────────────────────────

// MockWorktreeCreator is a test double for WorktreeCreator that records calls
// and lets tests control return values without executing real git commands.
type MockWorktreeCreator struct {
	CreateFunc func(ctx context.Context, repoRoot, path, branch string) error
	RemoveFunc func(ctx context.Context, path string) error

	// Recorded calls for assertion.
	CreateCalls []createCall
	RemoveCalls []string
}

type createCall struct {
	RepoRoot string
	Path     string
	Branch   string
}

func (m *MockWorktreeCreator) CreateWorktree(ctx context.Context, repoRoot, path, branch string) error {
	m.CreateCalls = append(m.CreateCalls, createCall{RepoRoot: repoRoot, Path: path, Branch: branch})
	if m.CreateFunc != nil {
		return m.CreateFunc(ctx, repoRoot, path, branch)
	}
	return nil
}

func (m *MockWorktreeCreator) RemoveWorktree(ctx context.Context, path string) error {
	m.RemoveCalls = append(m.RemoveCalls, path)
	if m.RemoveFunc != nil {
		return m.RemoveFunc(ctx, path)
	}
	return nil
}

// ─── sanitizeKeyForPath ───────────────────────────────────────────────────────

func TestSanitizeKeyForPath_TaskKey(t *testing.T) {
	got := sanitizeKeyForPath("E22-F06-001")
	if got != "E22-F06-001" {
		t.Errorf("sanitizeKeyForPath(%q) = %q, want %q", "E22-F06-001", got, "E22-F06-001")
	}
}

func TestSanitizeKeyForPath_SpecialChars(t *testing.T) {
	got := sanitizeKeyForPath("E22/F06 001")
	// Slashes and spaces should become hyphens; consecutive hyphens collapsed.
	if strings.Contains(got, "/") || strings.Contains(got, " ") {
		t.Errorf("sanitizeKeyForPath should remove special chars, got %q", got)
	}
}

func TestSanitizeKeyForPath_ConsecutiveHyphens(t *testing.T) {
	got := sanitizeKeyForPath("E22--F06---001")
	if strings.Contains(got, "--") {
		t.Errorf("sanitizeKeyForPath should collapse consecutive hyphens, got %q", got)
	}
}

func TestSanitizeKeyForPath_EmptyString(t *testing.T) {
	got := sanitizeKeyForPath("")
	// Should not panic; returns empty or safe string.
	_ = got
}

// ─── WorktreePaths ───────────────────────────────────────────────────────────

func TestWorktreePaths_Structure(t *testing.T) {
	now := time.Unix(1742500000, 0)
	path, branch := WorktreePaths(".shark-run-worktrees", "E22-F06-001", now)

	ts := "1742500000"
	expectedPathSuffix := "E22-F06-001-" + ts
	if !strings.HasSuffix(path, expectedPathSuffix) {
		t.Errorf("WorktreePaths path %q does not end with %q", path, expectedPathSuffix)
	}

	if !strings.HasPrefix(branch, "shark-run-") {
		t.Errorf("WorktreePaths branch %q does not start with 'shark-run-'", branch)
	}

	if !strings.Contains(branch, ts) {
		t.Errorf("WorktreePaths branch %q does not contain timestamp %q", branch, ts)
	}
}

func TestWorktreePaths_BasePathIncluded(t *testing.T) {
	now := time.Unix(1000, 0)
	path, _ := WorktreePaths(".shark-run-worktrees", "E01-F01", now)
	if !strings.HasPrefix(path, ".shark-run-worktrees/") {
		t.Errorf("worktree path %q should start with base dir", path)
	}
}

func TestWorktreePaths_UniquenessAcrossTimes(t *testing.T) {
	path1, branch1 := WorktreePaths(".shark-run-worktrees", "E22-F06-001", time.Unix(1000, 0))
	path2, branch2 := WorktreePaths(".shark-run-worktrees", "E22-F06-001", time.Unix(2000, 0))

	if path1 == path2 {
		t.Error("WorktreePaths should produce unique paths for different times")
	}
	if branch1 == branch2 {
		t.Error("WorktreePaths should produce unique branches for different times")
	}
}

// ─── WorktreeCreator interface (mock-based) ───────────────────────────────────

func TestMockWorktreeCreator_CreateRecordsCall(t *testing.T) {
	ctx := context.Background()
	mock := &MockWorktreeCreator{}

	err := mock.CreateWorktree(ctx, "/repo", "/path/to/wt", "shark-run-E22-001")
	if err != nil {
		t.Fatalf("CreateWorktree() unexpected error: %v", err)
	}

	if len(mock.CreateCalls) != 1 {
		t.Fatalf("expected 1 CreateWorktree call, got %d", len(mock.CreateCalls))
	}
	call := mock.CreateCalls[0]
	if call.RepoRoot != "/repo" {
		t.Errorf("RepoRoot = %q, want %q", call.RepoRoot, "/repo")
	}
	if call.Path != "/path/to/wt" {
		t.Errorf("Path = %q, want %q", call.Path, "/path/to/wt")
	}
	if call.Branch != "shark-run-E22-001" {
		t.Errorf("Branch = %q, want %q", call.Branch, "shark-run-E22-001")
	}
}

func TestMockWorktreeCreator_RemoveRecordsCall(t *testing.T) {
	ctx := context.Background()
	mock := &MockWorktreeCreator{}

	err := mock.RemoveWorktree(ctx, "/path/to/wt")
	if err != nil {
		t.Fatalf("RemoveWorktree() unexpected error: %v", err)
	}

	if len(mock.RemoveCalls) != 1 {
		t.Fatalf("expected 1 RemoveWorktree call, got %d", len(mock.RemoveCalls))
	}
	if mock.RemoveCalls[0] != "/path/to/wt" {
		t.Errorf("RemoveCalls[0] = %q, want %q", mock.RemoveCalls[0], "/path/to/wt")
	}
}

func TestMockWorktreeCreator_CreateReturnsError(t *testing.T) {
	ctx := context.Background()
	wantErr := errors.New("git error: not a git repo")
	mock := &MockWorktreeCreator{
		CreateFunc: func(_ context.Context, _, _, _ string) error {
			return wantErr
		},
	}

	err := mock.CreateWorktree(ctx, "", "/path", "branch")
	if !errors.Is(err, wantErr) {
		t.Errorf("CreateWorktree() error = %v, want %v", err, wantErr)
	}
}

func TestMockWorktreeCreator_RemoveReturnsError(t *testing.T) {
	ctx := context.Background()
	wantErr := errors.New("worktree not found")
	mock := &MockWorktreeCreator{
		RemoveFunc: func(_ context.Context, _ string) error {
			return wantErr
		},
	}

	err := mock.RemoveWorktree(ctx, "/path")
	if !errors.Is(err, wantErr) {
		t.Errorf("RemoveWorktree() error = %v, want %v", err, wantErr)
	}
}

func initTestGitRepo(t *testing.T) string {
	t.Helper()
	parent := t.TempDir()
	runGit := func(args ...string) {
		t.Helper()
		cmd := exec.Command("git", append([]string{"-C", parent, "-c", "commit.gpgsign=false", "-c", "core.hooksPath=/dev/null", "-c", "user.name=Test", "-c", "user.email=test@example.invalid"}, args...)...)
		out, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("git %v failed: %v\n%s", args, err, string(out))
		}
	}
	runGit("init", "-b", "main")
	mustWriteFile(t, filepath.Join(parent, "tracked.txt"), "initial")
	runGit("add", "tracked.txt")
	runGit("commit", "-m", "init")
	return parent
}

func mustWriteFile(t *testing.T, path, content string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
}

func TestGitWorktreeCreator_RemovePreservesDirtyWorktree(t *testing.T) {
	ctx := context.Background()
	parent := initTestGitRepo(t)
	creator := NewGitWorktreeCreator()

	dirtyPath := filepath.Join(t.TempDir(), "dirty-wt")
	if err := creator.CreateWorktree(ctx, parent, dirtyPath, "dirty-branch"); err != nil {
		t.Fatalf("CreateWorktree dirty: %v", err)
	}
	mustWriteFile(t, filepath.Join(dirtyPath, ".shark", "runs", "r1", "run.log"), "log")
	mustWriteFile(t, filepath.Join(dirtyPath, "tracked.txt"), "user edit")
	mustWriteFile(t, filepath.Join(dirtyPath, "untracked.txt"), "keep me")

	if err := creator.RemoveWorktree(ctx, dirtyPath); err != nil {
		t.Fatalf("RemoveWorktree dirty worktree must warn and return nil, got: %v", err)
	}
	if _, err := os.Stat(filepath.Join(dirtyPath, ".shark")); !os.IsNotExist(err) {
		t.Fatalf("expected Shark-owned .shark ephemera to be cleaned, got err=%v", err)
	}
	if got, err := os.ReadFile(filepath.Join(dirtyPath, "tracked.txt")); err != nil || string(got) != "user edit" {
		t.Fatalf("dirty tracked edit was lost: %q, %v", string(got), err)
	}
	if got, err := os.ReadFile(filepath.Join(dirtyPath, "untracked.txt")); err != nil || string(got) != "keep me" {
		t.Fatalf("untracked user file was lost: %q, %v", string(got), err)
	}
}

func TestGitWorktreeCreator_RemoveCleansCleanWorktreeWithSharkEphemera(t *testing.T) {
	ctx := context.Background()
	parent := initTestGitRepo(t)
	creator := NewGitWorktreeCreator()

	cleanPath := filepath.Join(t.TempDir(), "clean-wt")
	if err := creator.CreateWorktree(ctx, parent, cleanPath, "clean-branch"); err != nil {
		t.Fatalf("CreateWorktree clean: %v", err)
	}
	mustWriteFile(t, filepath.Join(cleanPath, ".shark", "runs", "r2", "run.log"), "log")
	if err := creator.RemoveWorktree(ctx, cleanPath); err != nil {
		t.Fatalf("RemoveWorktree clean worktree failed: %v", err)
	}
	if _, err := os.Stat(cleanPath); !os.IsNotExist(err) {
		t.Fatalf("expected clean worktree to be removed, stat err=%v", err)
	}
}

func TestGitWorktreeCreator_RemoveRelativePathAndPreserveUserFiles(t *testing.T) {
	ctx := context.Background()
	parent := initTestGitRepo(t)
	creator := NewGitWorktreeCreator()

	base := t.TempDir()
	relName := "rel-wt"
	wtAbs := filepath.Join(base, relName)
	if err := creator.CreateWorktree(ctx, parent, wtAbs, "rel-branch"); err != nil {
		t.Fatalf("CreateWorktree rel: %v", err)
	}
	mustWriteFile(t, filepath.Join(wtAbs, ".shark", "runs", "r3", "run.log"), "log")

	origWd, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Chdir(base); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chdir(origWd) })

	if err := creator.RemoveWorktree(ctx, relName); err != nil {
		t.Fatalf("RemoveWorktree relative path failed: %v", err)
	}
	if _, err := os.Stat(wtAbs); !os.IsNotExist(err) {
		t.Fatalf("expected relative worktree to be removed, stat err=%v", err)
	}
}

func TestGitWorktreeCreator_PreservesUserSharkFileAndPropagatesNonDirtyError(t *testing.T) {
	ctx := context.Background()
	parent := initTestGitRepo(t)
	creator := NewGitWorktreeCreator()

	wtPath := filepath.Join(t.TempDir(), "user-wt")
	if err := creator.CreateWorktree(ctx, parent, wtPath, "user-branch"); err != nil {
		t.Fatalf("CreateWorktree: %v", err)
	}
	mustWriteFile(t, filepath.Join(wtPath, ".shark", "runs", "r4", "run.log"), "log")
	mustWriteFile(t, filepath.Join(wtPath, ".shark", "user.txt"), "keep user note")

	// Untracked .shark/user.txt triggers dirty-worktree preservation while runs/ is cleaned.
	if err := creator.RemoveWorktree(ctx, wtPath); err != nil {
		t.Fatalf("RemoveWorktree with user file failed: %v", err)
	}
	if _, err := os.Stat(filepath.Join(wtPath, ".shark", "runs")); !os.IsNotExist(err) {
		t.Fatalf("expected .shark/runs to be removed, err=%v", err)
	}
	if got, err := os.ReadFile(filepath.Join(wtPath, ".shark", "user.txt")); err != nil || string(got) != "keep user note" {
		t.Fatalf("expected .shark/user.txt preserved, got=%q err=%v", string(got), err)
	}

	// Non-dirty removal error (non-worktree path) must propagate.
	notWorktree := filepath.Join(t.TempDir(), "does-not-exist")
	if err := creator.RemoveWorktree(ctx, notWorktree); err == nil {
		t.Fatal("expected error removing nonexistent non-worktree path")
	}
}

// ─── DefaultWorktreeBaseDir constant ─────────────────────────────────────────

func TestDefaultWorktreeBaseDir_Value(t *testing.T) {
	if DefaultWorktreeBaseDir != ".shark-run-worktrees" {
		t.Errorf("DefaultWorktreeBaseDir = %q, want %q", DefaultWorktreeBaseDir, ".shark-run-worktrees")
	}
}
