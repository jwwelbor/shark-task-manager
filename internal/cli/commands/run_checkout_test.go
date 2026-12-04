package commands

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/jwwelbor/shark-task-manager/internal/checkout"
	"github.com/jwwelbor/shark-task-manager/internal/gaterun"
	"github.com/jwwelbor/shark-task-manager/internal/runner"
)

func cliGit(t *testing.T, dir string, args ...string) {
	t.Helper()
	out, err := exec.Command("git", append([]string{"-C", dir, "-c", "user.email=t@example.com", "-c", "user.name=t"}, args...)...).CombinedOutput()
	require.NoError(t, err, string(out))
}

// bindWorktree creates a linked checkout and a run identity bound to it.
func bindWorktree(t *testing.T, project, runID string) (wt string) {
	t.Helper()
	base, err := filepath.EvalSymlinks(t.TempDir())
	require.NoError(t, err)
	repo := filepath.Join(base, "repo")
	require.NoError(t, os.MkdirAll(repo, 0o755))
	require.NoError(t, os.WriteFile(filepath.Join(repo, "f"), []byte("x"), 0o600))
	cliGit(t, repo, "init", "-q", "-b", "main")
	cliGit(t, repo, "add", ".")
	cliGit(t, repo, "commit", "-q", "-m", "init")
	wt = filepath.Join(base, "wt")
	cliGit(t, repo, "worktree", "add", "-q", "-b", "w", wt)

	binding, err := checkout.Bind(context.Background(), wt)
	require.NoError(t, err)
	enc, err := binding.Encode()
	require.NoError(t, err)
	dir, err := gaterun.RunDir(project, runID)
	require.NoError(t, err)
	_, err = gaterun.CreateIdentity(dir, gaterun.RunIdentity{RunID: runID, EntityKey: "E01-F01", EntityType: "feature", Gate: "research", OperationDigest: "d", EvidenceRoot: enc})
	require.NoError(t, err)
	return wt
}

func TestB119O4OutstandingResultRetainsCheckoutAndPrintsResume(t *testing.T) {
	project := t.TempDir()
	creator := &recordingCreator{}
	var warn bytes.Buffer
	wt := bindWorktree(t, project, "run1-E01-F01-g1")
	binding, err := checkout.Bind(context.Background(), wt)
	require.NoError(t, err)
	c := &runCheckout{creator: creator, path: wt, entityType: "feature", binding: binding}
	require.NoError(t, c.publishOwner(context.Background(), project))
	res := &runner.RunResult{Outstanding: &runner.OutstandingTransition{EntityKey: "E01-F01", RunID: "run1-E01-F01-g1", CheckoutPath: wt}}

	c.cleanup(&warn, project, res)

	require.Empty(t, creator.removed, "checkout with an outstanding transition must survive")
	for _, want := range []string{"E01-F01", "run1-E01-F01-g1", "shark run E01-F01 --resume-run=run1-E01-F01-g1 --session=<active-session-id>"} {
		require.Contains(t, warn.String(), want)
	}
	journal, err := gaterun.LockCheckoutRuns(context.Background(), project, binding)
	require.NoError(t, err)
	owner, exists, err := journal.Owner()
	require.NoError(t, err)
	require.True(t, exists, "ownership is available so a resume may later reap it")
	require.Equal(t, wt, owner.Path)
	require.NoError(t, journal.Close())

	var clean bytes.Buffer
	c.active = nil // The preceding invocation has already released its lock.
	c.cleanup(&clean, project, &runner.RunResult{Outcome: "completed"})
	require.Equal(t, []string{c.path}, creator.removed, "with nothing outstanding the created checkout is removed")
}

func writeCreatedCheckout(projectRoot, runID, path string) error {
	file, err := createdCheckoutPath(projectRoot, runID)
	if err != nil {
		return err
	}
	data, err := json.Marshal(createdCheckout{Path: path})
	if err != nil {
		return err
	}
	return os.WriteFile(file, data, 0o600)
}

func TestB119O4ReapRemovesOnlyOwnedRegisteredCheckout(t *testing.T) {
	ctx := context.Background()
	t.Run("created checkout is removed once", func(t *testing.T) {
		project := t.TempDir()
		wt := bindWorktree(t, project, "r1")
		require.NoError(t, writeCreatedCheckout(project, "r1", wt))
		creator := &recordingCreator{}
		require.NoError(t, reapCreatedCheckout(ctx, creator, project, "r1"))
		require.Equal(t, []string{wt}, creator.removed)
		require.NoError(t, reapCreatedCheckout(ctx, creator, project, "r1"), "second reap is a no-op")
		require.Len(t, creator.removed, 1)
	})
	t.Run("user-selected checkout has no record and survives", func(t *testing.T) {
		project := t.TempDir()
		bindWorktree(t, project, "r2")
		creator := &recordingCreator{}
		require.NoError(t, reapCreatedCheckout(ctx, creator, project, "r2"))
		require.Empty(t, creator.removed)
	})
	t.Run("replaced checkout at the recorded path survives", func(t *testing.T) {
		project := t.TempDir()
		wt := bindWorktree(t, project, "r3")
		require.NoError(t, writeCreatedCheckout(project, "r3", wt))
		repoGit := filepath.Join(filepath.Dir(wt), "repo")
		cliGit(t, repoGit, "worktree", "remove", "--force", wt)
		cliGit(t, repoGit, "worktree", "add", "-q", "-b", "w2", wt)
		creator := &recordingCreator{}
		err := reapCreatedCheckout(ctx, creator, project, "r3")
		require.Error(t, err)
		require.True(t, strings.Contains(err.Error(), "keeping checkout"), err.Error())
		require.Empty(t, creator.removed)
	})
}

func TestB119O4ResumeRejectsWorkdirForNonBugBeforeAnyEffect(t *testing.T) {
	old := runWorkDir
	runWorkDir = "/somewhere"
	t.Cleanup(func() { runWorkDir = old })
	err := authorizeResume(context.Background(), "feature", "E01-F01")
	require.ErrorContains(t, err, "--workdir cannot be combined with --resume-run")
}

func TestB119O4ReplacementCannotInheritCreatedOwnership(t *testing.T) {
	ctx := context.Background()
	project := t.TempDir()
	wt := bindWorktree(t, project, "original-run")
	original, err := checkout.Bind(ctx, wt)
	require.NoError(t, err)
	repo := filepath.Join(filepath.Dir(wt), "repo")
	cliGit(t, repo, "worktree", "remove", "--force", wt)
	cliGit(t, repo, "worktree", "add", "--detach", wt, "HEAD")
	replacement, err := checkout.Bind(ctx, wt)
	require.NoError(t, err)
	require.NotEqual(t, original.Marker, replacement.Marker)

	const runID = "replacement-run"
	dir, err := gaterun.RunDir(project, runID)
	require.NoError(t, err)
	encoded, err := replacement.Encode()
	require.NoError(t, err)
	_, err = gaterun.CreateIdentity(dir, gaterun.RunIdentity{
		RunID: runID, EntityKey: "E01-F01", EntityType: "feature",
		Gate: "research", OperationDigest: "test", EvidenceRoot: encoded,
	})
	require.NoError(t, err)

	created := &runCheckout{path: wt, binding: original}
	require.ErrorContains(t, created.publishOwner(ctx, project), "checkout binding mismatch")
	require.NoFileExists(t, filepath.Join(dir, createdCheckoutFile))
	require.DirExists(t, wt)
}

func TestB119ReapWaitsForActiveCreator(t *testing.T) {
	ctx := context.Background()
	project := t.TempDir()
	const runID = "resume-while-creator-is-active"
	wt := bindWorktree(t, project, runID)
	binding, err := checkout.Bind(ctx, wt)
	require.NoError(t, err)
	creator := &recordingCreator{}
	c := &runCheckout{creator: creator, path: wt, entityType: "feature", binding: binding}
	require.NoError(t, c.publishOwner(ctx, project))
	defer func() { _ = c.active.Close() }()
	require.NoError(t, reapCreatedCheckout(ctx, creator, project, runID))
	require.Empty(t, creator.removed)
	require.NoError(t, c.active.Close())
	require.NoError(t, reapCreatedCheckout(ctx, creator, project, runID))
	require.Equal(t, []string{wt}, creator.removed)
}

func TestB119OwnerPublicationRequiresTheRequestedLinkedPath(t *testing.T) {
	ctx := context.Background()
	project := t.TempDir()
	wt := bindWorktree(t, project, "alternate-registration")
	binding, err := checkout.Bind(ctx, wt)
	require.NoError(t, err)
	c := &runCheckout{path: filepath.Join(filepath.Dir(wt), "requested"), binding: binding}
	require.ErrorIs(t, c.publishOwner(ctx, project), checkout.ErrMismatch)

	journal, err := gaterun.LockCheckoutRuns(ctx, project, binding)
	require.NoError(t, err)
	defer func() { _ = journal.Close() }()
	_, found, err := journal.Owner()
	require.NoError(t, err)
	require.False(t, found)
	require.Nil(t, c.active)
	require.DirExists(t, wt)
}

func TestB119R12UncertainHandoffOmitsResumeCommand(t *testing.T) {
	project := t.TempDir()
	creator := &recordingCreator{}
	var warn bytes.Buffer
	wt := bindWorktree(t, project, "r12-uncertain")
	binding, err := checkout.Bind(context.Background(), wt)
	require.NoError(t, err)
	c := &runCheckout{creator: creator, path: wt, entityType: "feature", binding: binding}
	c.cleanup(&warn, project, &runner.RunResult{Outstanding: &runner.OutstandingTransition{
		EntityKey: "E01-F01", RunID: "r12-uncertain", CheckoutPath: wt, RecoveryUncertain: true,
	}})
	require.Contains(t, warn.String(), "recovery state for E01-F01 (run r12-uncertain) is uncertain")
	require.Contains(t, warn.String(), wt)
	require.NotContains(t, warn.String(), "--resume-run")
	require.Empty(t, creator.removed)
}
