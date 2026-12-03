package checkout

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/require"
)

func git(t *testing.T, dir string, args ...string) {
	t.Helper()
	cmd := exec.Command("git", append([]string{"-C", dir, "-c", "user.email=t@example.com", "-c", "user.name=t"}, args...)...)
	out, err := cmd.CombinedOutput()
	require.NoError(t, err, string(out))
}

func repoWithWorktree(t *testing.T) (repo, wt string) {
	t.Helper()
	base, err := filepath.EvalSymlinks(t.TempDir())
	require.NoError(t, err)
	repo = filepath.Join(base, "repo")
	require.NoError(t, os.MkdirAll(repo, 0o755))
	git(t, repo, "init", "-q", "-b", "main")
	require.NoError(t, os.WriteFile(filepath.Join(repo, "a"), []byte("a"), 0o600))
	git(t, repo, "add", ".")
	git(t, repo, "commit", "-q", "-m", "init")
	wt = filepath.Join(base, "wt")
	git(t, repo, "worktree", "add", "-q", "-b", "w", wt)
	return repo, wt
}

// A registration is verified by marker, so removing and re-creating a
// checkout at the same path with the same Git directory name and commit fails.
func TestBindingRejectsRecreatedCheckoutAtSamePath(t *testing.T) {
	repo, wt := repoWithWorktree(t)
	ctx := context.Background()
	binding, err := Bind(ctx, wt)
	require.NoError(t, err)
	again, err := Bind(ctx, wt)
	require.NoError(t, err)
	require.Equal(t, binding, again, "marker is created once per registration")
	handle, err := binding.Open(ctx)
	require.NoError(t, err)
	require.NoError(t, handle.Close())

	git(t, repo, "worktree", "remove", "--force", wt)
	git(t, repo, "branch", "-D", "w")
	git(t, repo, "worktree", "add", "-q", "-b", "w", wt)
	_, err = binding.Open(ctx)
	require.ErrorIs(t, err, ErrMismatch)
}

func TestBindingRejectsMissingCheckout(t *testing.T) {
	repo, wt := repoWithWorktree(t)
	binding, err := Bind(context.Background(), wt)
	require.NoError(t, err)
	git(t, repo, "worktree", "remove", "--force", wt)
	_, err = binding.Open(context.Background())
	require.Error(t, err)
}

func TestB119R01BindRejectsIncompleteExistingMarker(t *testing.T) {
	_, wt := repoWithWorktree(t)
	_, admin, err := locate(context.Background(), wt)
	require.NoError(t, err)
	path := filepath.Join(admin, markerName)
	require.NoError(t, os.WriteFile(path, nil, 0o600))
	_, err = Bind(context.Background(), wt)
	require.Error(t, err)
	data, err := os.ReadFile(path)
	require.NoError(t, err)
	require.Empty(t, data, "invalid existing marker must remain untouched")
}

func TestB119R01CompetingBindersUseOneCompleteMarker(t *testing.T) {
	_, worktree := repoWithWorktree(t)
	type observation struct {
		binding Binding
		err     error
	}
	const attempts = 12
	results := make(chan observation, attempts)
	start := make(chan struct{})
	for range attempts {
		go func() {
			<-start
			bound, err := Bind(context.Background(), worktree)
			results <- observation{bound, err}
		}()
	}
	close(start)
	first := <-results
	require.NoError(t, first.err)
	require.Len(t, first.binding.Marker, markerBytes*2)
	for i := 1; i < attempts; i++ {
		got := <-results
		require.NoError(t, got.err)
		require.Equal(t, first.binding, got.binding)
		handle, err := got.binding.Open(context.Background())
		require.NoError(t, err)
		require.NoError(t, handle.Close())
	}
}

func TestB119R01FailedMarkerPublicationKeepsWinner(t *testing.T) {
	admin, err := os.OpenRoot(t.TempDir())
	require.NoError(t, err)
	defer func() { require.NoError(t, admin.Close()) }()
	const winner = "0123456789abcdef0123456789abcdef"
	const loser = "fedcba9876543210fedcba9876543210"
	require.NoError(t, publishMarker(admin, winner))
	require.ErrorIs(t, publishMarker(admin, loser), os.ErrExist)
	current, err := readMarker(admin)
	require.NoError(t, err)
	require.Equal(t, winner, current)
	files, err := os.ReadDir(admin.Name())
	require.NoError(t, err)
	require.Len(t, files, 1, "the loser leaves no partially published or staged file")
}
