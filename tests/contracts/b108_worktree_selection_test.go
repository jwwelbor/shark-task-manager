package contracts

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/jwwelbor/shark-task-manager/internal/runner"
	"github.com/stretchr/testify/require"
)

const b108NestedProject = "nested/project"

func TestB108R14_01NativeBugWorktreeSelection(t *testing.T) {
	binary := b119RecordingCLI(t)
	for _, tc := range []struct {
		name     string
		existing int
	}{
		{"create", 0},
		{"reuse", 1},
		{"ambiguous", 2},
	} {
		t.Run(tc.name, func(t *testing.T) { verifyB108BugWorktree(t, binary, tc.existing) })
	}
}

func verifyB108BugWorktree(t *testing.T, binary string, existing int) {
	t.Helper()
	root, err := filepath.EvalSymlinks(t.TempDir())
	require.NoError(t, err)
	c := newB119CLIAt(t, binary, b108CascadeWorkflow, root, b108NestedProject, "active")
	c.success(t, "bug", "create", "B108 bug worktree fixture")
	c.success(t, "status", "set", "B001", "research", "--force", "--reason=isolated fixture")
	c.recordWorkers(t, "", "", "37")
	retained := b108SeedRetainedWorktrees(t, c, root, existing)
	b108RecordWorktreeAdds(t, c)

	out, stderr, err := c.command(t, "run", "B001", "--worktree")
	if existing == 2 {
		require.Error(t, err)
		message := string(out) + stderr
		require.Contains(t, message, "multiple retained worktrees")
		require.Contains(t, message, "--workdir")
		for _, path := range retained {
			require.Contains(t, message, path)
		}
		require.Empty(t, c.launches(t))
		require.NoFileExists(t, filepath.Join(c.recorder, "adds"))
		return
	}

	require.NoError(t, err, "%s\n%s", out, stderr)
	require.Equal(t, "failed", b108DecodeRunResult(t, out).Outcome)
	require.Equal(t, []string{"claude"}, c.launches(t))
	worker := c.launchCWD(t)
	require.DirExists(t, worker)
	require.True(t, strings.HasSuffix(worker, filepath.FromSlash(b108NestedProject)), "worker should launch in the nested project")
	assertB108WorktreeAddCount(t, c, worker, retained)
}

func b108SeedRetainedWorktrees(t *testing.T, c b119CLI, root string, count int) []string {
	t.Helper()
	var paths []string
	for _, label := range []string{"first", "second"}[:count] {
		path := filepath.Join(c.dir, runner.DefaultWorktreeBaseDir, label)
		cmd := exec.Command("git", "worktree", "add", "-b", "shark-run-B001-"+label, path)
		cmd.Dir = root
		out, err := cmd.CombinedOutput()
		require.NoError(t, err, "%s", out)
		paths = append(paths, path)
	}
	return paths
}

func b108RecordWorktreeAdds(t *testing.T, c b119CLI) {
	t.Helper()
	git, err := exec.LookPath("git")
	require.NoError(t, err)
	t.Setenv("B108_REAL_GIT", git)
	const script = `#!/bin/sh
set -eu
if [ "${1:-}" = worktree ] && [ "${2:-}" = add ]; then
    printf '%s\n' "$*" >> "$B119_LAUNCH_DIR/adds"
fi
exec "$B108_REAL_GIT" "$@"
`
	require.NoError(t, os.WriteFile(filepath.Join(c.recorder, "git"), []byte(script), 0o700))
}

func assertB108WorktreeAddCount(t *testing.T, c b119CLI, worker string, retained []string) {
	t.Helper()
	addLog := filepath.Join(c.recorder, "adds")
	if len(retained) == 1 {
		require.Equal(t, filepath.Join(retained[0], b108NestedProject), worker)
		require.NoFileExists(t, addLog)
		return
	}
	entries := strings.Split(strings.TrimSpace(readB119Artifact(t, c.recorder, "adds")), "\n")
	require.Len(t, entries, 1)
	require.Contains(t, entries[0], "B001")
	require.Contains(t, worker, filepath.Join(c.dir, runner.DefaultWorktreeBaseDir))
}
