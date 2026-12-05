package runner

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/jwwelbor/shark-task-manager/internal/checkout"
)

func TestB119RemovesBoundWorktreeWithInitializedSubmodule(t *testing.T) {
	parent, linked := b119Repo(t)
	repo := filepath.Dir(filepath.Dir(parent))
	path := filepath.Dir(filepath.Dir(linked))
	b119InitWorktreeSubmodule(t, path)
	ctx := context.Background()
	binding, err := checkout.Bind(ctx, linked)
	require.NoError(t, err)

	require.NoError(t, NewGitWorktreeCreator().RemoveBoundWorktree(ctx, parent, path, binding))
	require.NoDirExists(t, path)
	require.NoDirExists(t, binding.GitDir)
	require.DirExists(t, repo)
}

func TestB119RecoversInterruptedSubmoduleRelocation(t *testing.T) {
	parent, linked := b119Repo(t)
	path := filepath.Dir(filepath.Dir(linked))
	b119InitWorktreeSubmodule(t, path)
	ctx := context.Background()
	binding, err := checkout.Bind(ctx, linked)
	require.NoError(t, err)
	private := worktreeQuarantine(path, binding)
	require.NoError(t, os.Mkdir(filepath.Dir(private), 0o700))
	require.NoError(t, os.Rename(path, private))
	replacement := path + "-replacement"
	b119Git(t, parent, "worktree", "add", "--detach", replacement, "HEAD")
	require.NoError(t, os.Rename(replacement, path))
	b119Git(t, parent, "worktree", "repair", path)
	require.NoError(t, os.WriteFile(filepath.Join(path, "replacement"), []byte("keep"), 0o600))

	require.NoError(t, NewGitWorktreeCreator().RemoveBoundWorktree(ctx, parent, path, binding))
	require.NoDirExists(t, private)
	require.NoDirExists(t, binding.GitDir)
	require.FileExists(t, filepath.Join(path, "replacement"))
	b119Git(t, path, "rev-parse", "--show-toplevel")
}

func TestB119SubmoduleCleanupRespectsGitWorktreeLock(t *testing.T) {
	parent, linked := b119Repo(t)
	path := filepath.Dir(filepath.Dir(linked))
	b119InitWorktreeSubmodule(t, path)
	ctx := context.Background()
	binding, err := checkout.Bind(ctx, linked)
	require.NoError(t, err)
	b119Git(t, parent, "worktree", "lock", "--reason", "fixture retained", path)

	require.Error(t, NewGitWorktreeCreator().RemoveBoundWorktree(ctx, parent, path, binding))
	require.FileExists(t, filepath.Join(path, "module", "fixture"))
	lock, err := os.ReadFile(filepath.Join(binding.GitDir, "locked"))
	require.NoError(t, err)
	require.Contains(t, string(lock), "fixture retained")
	handle, err := binding.Open(ctx)
	require.NoError(t, err)
	require.NoError(t, handle.Close())
}

func TestB119PrimaryCheckoutIsNotEligibleForPhysicalMove(t *testing.T) {
	parent, _ := b119Repo(t)
	repo := filepath.Dir(filepath.Dir(parent))
	b119InitWorktreeSubmodule(t, repo)
	ctx := context.Background()
	binding, err := checkout.Bind(ctx, parent)
	require.NoError(t, err)

	eligible, err := binding.HasMovableSubmoduleRegistration(ctx)
	require.False(t, eligible, "a primary checkout must never be physically relocated")
	require.ErrorIs(t, err, checkout.ErrMismatch)
}

func TestB119RemovesWorktreeWithEmbeddedSubmoduleGitDir(t *testing.T) {
	parent, linked := b119Repo(t)
	path := filepath.Dir(filepath.Dir(linked))
	module := b119InitWorktreeSubmodule(t, path)
	ctx := context.Background()
	binding, err := checkout.Bind(ctx, linked)
	require.NoError(t, err)
	require.NoError(t, os.RemoveAll(filepath.Join(path, "module")))
	b119Git(t, path, "-c", "protocol.file.allow=always", "clone", "--", module, "module")
	require.NoError(t, os.Rename(filepath.Join(binding.GitDir, "modules"), filepath.Join(t.TempDir(), "old-modules")))

	require.NoError(t, NewGitWorktreeCreator().RemoveBoundWorktree(ctx, parent, path, binding))
	require.NoDirExists(t, path)
	require.NoDirExists(t, binding.GitDir)
}

func b119InitWorktreeSubmodule(t *testing.T, worktree string) string {
	t.Helper()
	module := t.TempDir()
	b119Git(t, module, "init", "-q")
	require.NoError(t, os.WriteFile(filepath.Join(module, "fixture"), []byte("submodule content"), 0o600))
	b119Git(t, module, "add", "fixture")
	b119Git(t, module, "commit", "-qm", "fixture")
	b119Git(t, worktree, "-c", "protocol.file.allow=always", "submodule", "add", "--", module, "module")
	require.FileExists(t, filepath.Join(worktree, "module", "fixture"))
	return module
}
