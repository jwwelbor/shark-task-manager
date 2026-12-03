package runner

// B119 O2/O7: a selected non-bug working directory is bound to its checkout
// registration before launch, and every advance carries that binding.

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/jwwelbor/shark-task-manager/internal/config"
	"github.com/jwwelbor/shark-task-manager/internal/services"
)

func b119Git(t *testing.T, dir string, args ...string) {
	t.Helper()
	out, err := exec.Command("git", append([]string{"-C", dir, "-c", "user.email=t@example.com", "-c", "user.name=t"}, args...)...).CombinedOutput()
	require.NoError(t, err, string(out))
}

// b119Repo returns a parent repository that holds a nested Shark project
// (sub/proj) and a linked checkout of it.
func b119Repo(t *testing.T) (parentProject, linkedProject string) {
	t.Helper()
	base, err := filepath.EvalSymlinks(t.TempDir())
	require.NoError(t, err)
	repo := filepath.Join(base, "repo")
	parentProject = filepath.Join(repo, "sub", "proj")
	require.NoError(t, os.MkdirAll(parentProject, 0o755))
	require.NoError(t, os.WriteFile(filepath.Join(parentProject, "f"), []byte("x"), 0o600))
	b119Git(t, repo, "init", "-q", "-b", "main")
	b119Git(t, repo, "add", ".")
	b119Git(t, repo, "commit", "-q", "-m", "init")
	wt := filepath.Join(base, "wt")
	b119Git(t, repo, "worktree", "add", "-q", "-b", "w", wt)
	return parentProject, filepath.Join(wt, "sub", "proj")
}

type b119Launch struct {
	runs []string
	dirs []string
}

// b119Drive runs one research stage with a recording launcher.
func b119Drive(t *testing.T, entityType, status string, outcomes map[string]string, project, workdir string) (*b099Transitioner, *b119Launch, error) {
	t.Helper()
	launch := &b119Launch{}
	transitioner := &b099Transitioner{reads: []b099Read{b099Step(status, outcomes, "specification"), b099Step(status, outcomes, "specification")}}
	deps := b099Deps(transitioner, b099Actions(map[string]string{status: config.ActionSpawnAgent}))
	deps.Dispatchers = map[string]AgentDispatcher{"anthropic": &MockDispatcher{
		DispatchFunc: func(_ context.Context, in DispatchInput) (*DispatchResult, error) {
			launch.runs = append(launch.runs, "launch")
			launch.dirs = append(launch.dirs, in.WorkingDir)
			return &DispatchResult{ExitCode: 0, Stdout: "RECOMMENDED OUTCOME: pass"}, nil
		},
	}}
	ctrl, err := NewRunController(deps)
	require.NoError(t, err)
	_, err = ctrl.Run(context.Background(), b099Key, RunOptions{
		EntityType: entityType, SessionID: "s", RunID: "r", ProjectRoot: project, WorkingDir: workdir,
		Observability: obsEnabled(0),
	})
	return transitioner, launch, err
}

var b119ResearchOutcomes = map[string]string{"pass": "specification", "fail": "research", "blocked": "blocked"}

func TestB119O2BindsSelectedCheckoutBeforeLaunch(t *testing.T) {
	parent, linked := b119Repo(t)
	repoOf := func(p string) string { return filepath.Dir(filepath.Dir(p)) }

	t.Run("nested_project_binds_and_every_advance_carries_it", func(t *testing.T) {
		// Selecting the linked checkout's repository root maps to the nested project.
		tr, launch, err := b119Drive(t, "feature", "research", b119ResearchOutcomes, parent, repoOf(linked))
		require.Error(t, err, "the repository root is not the Shark project root, so the cwd is rejected")
		assert.Empty(t, launch.runs)
		assert.Empty(t, tr.targets)

		tr, launch, err = b119Drive(t, "feature", "research", b119ResearchOutcomes, parent, linked)
		require.NoError(t, err)
		require.Equal(t, []string{linked}, launch.dirs, "worker cwd is the selected project root")
		require.Len(t, tr.options, 1)
		require.NotNil(t, tr.options[0].ResearchCheckout, "automatic advance must carry the binding")
		assert.Equal(t, linked, tr.options[0].ResearchCheckout.Root)
		handle, err := tr.options[0].ResearchCheckout.Open(context.Background())
		require.NoError(t, err)
		require.NoError(t, handle.Close())
	})
	t.Run("foreign_repository_is_rejected_with_zero_launches", func(t *testing.T) {
		foreign := t.TempDir()
		b119Git(t, foreign, "init", "-q")
		tr, launch, err := b119Drive(t, "feature", "research", b119ResearchOutcomes, parent, foreign)
		require.ErrorContains(t, err, "research working directory")
		assert.Empty(t, launch.runs)
		assert.Empty(t, tr.targets)
	})
	t.Run("missing_path_is_rejected_with_zero_launches", func(t *testing.T) {
		_, launch, err := b119Drive(t, "feature", "research", b119ResearchOutcomes, parent, filepath.Join(t.TempDir(), "absent"))
		require.Error(t, err)
		assert.Empty(t, launch.runs)
	})
	t.Run("parent_as_workdir_stays_unbound", func(t *testing.T) {
		tr, _, err := b119Drive(t, "feature", "research", b119ResearchOutcomes, parent, parent)
		require.NoError(t, err)
		assert.Nil(t, tr.options[0].ResearchCheckout)
	})
}

// O7: a run whose workflow has no research gate keeps working in any directory.
func TestB119O7UngatedWorkdirLaunchesInUnrelatedDirectory(t *testing.T) {
	parent, _ := b119Repo(t)
	elsewhere := t.TempDir() // not a Git directory
	tr, launch, err := b119Drive(t, "task", "development", map[string]string{"pass": "completed", "fail": "development", "blocked": "blocked"}, parent, elsewhere)
	require.NoError(t, err)
	assert.Equal(t, []string{elsewhere}, launch.dirs)
	require.Len(t, tr.options, 1)
	assert.Nil(t, tr.options[0].ResearchCheckout)
}

func TestB119R14UnrelatedStageCanLaunchOutsideGit(t *testing.T) {
	parent, _ := b119Repo(t)
	unrelated := t.TempDir()
	tr, launch, err := b119Drive(t, "feature", "specification", map[string]string{"pass": "design"}, parent, unrelated)
	require.NoError(t, err)
	require.Equal(t, []string{unrelated}, launch.dirs)
	require.Len(t, tr.options, 1)
	require.Nil(t, tr.options[0].ResearchCheckout)
}

func TestB119R14TerminalStageDoesNotBindWorkdir(t *testing.T) {
	parent, _ := b119Repo(t)
	tr := &b099Transitioner{reads: []b099Read{{info: &services.NextStatusInfo{CurrentStatus: "completed", IsTerminal: true}}}}
	ctrl, err := NewRunController(b099Deps(tr, b099Actions(nil)))
	require.NoError(t, err)
	result, err := ctrl.Run(context.Background(), b099Key, RunOptions{
		EntityType: "feature", SessionID: "s", RunID: "terminal", ProjectRoot: parent, WorkingDir: t.TempDir(),
	})
	require.NoError(t, err)
	require.Equal(t, "already_terminal", result.Outcome)
	require.Empty(t, tr.targets)
}
