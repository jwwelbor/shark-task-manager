package runner

import (
	"os"
	"os/exec"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/jwwelbor/shark-task-manager/internal/config"
)

// P7: a dispatcher error fails the dispatch phase whether or not it returned a
// result.
func TestB099_P7_DispatchErrors(t *testing.T) {
	for name, result := range map[string]*DispatchResult{
		"with result":    {ExitCode: 7, Stderr: "boom", Command: "real-cmd"},
		"without result": nil,
	} {
		t.Run(name, func(t *testing.T) {
			transitioner := &b099Transitioner{reads: []b099Read{b099Status("in_progress", "completed")}}
			deps := b099Deps(transitioner, b099Actions(map[string]string{"in_progress": config.ActionSpawnAgent}))
			deps.Dispatchers = b099Dispatch(result, errB099)
			b099Run(t, deps, RunOptions{EntityType: "task"}, b099Want{
				outcome: "failed", final: "in_progress", phase: "dispatch", errText: errB099.Error(),
			})
		})
	}
}

// P7: an unknown result contract fails before either transition path.
func TestB099_P7_UnknownResultContract(t *testing.T) {
	step := b099Status("in_progress", "completed")
	step.info.ResultContract = "bogus"
	transitioner := &b099Transitioner{reads: []b099Read{step}}
	deps := b099Deps(transitioner, b099Actions(map[string]string{"in_progress": config.ActionSpawnAgent}))

	b099Run(t, deps, RunOptions{EntityType: "task"}, b099Want{
		outcome: "failed", final: "in_progress", phase: "result_contract",
		errText: `unknown result_contract "bogus"`, completed: 1, stages: 1,
	})
}

// b099Repository returns a committed repository and a linked worktree of it.
func b099Repository(t *testing.T) (string, string) {
	t.Helper()
	parent := t.TempDir()
	git := func(args ...string) {
		t.Helper()
		cmd := exec.Command("git", append([]string{"-c", "commit.gpgsign=false", "-c", "core.hooksPath=/dev/null", "-C", parent}, args...)...)
		out, err := cmd.CombinedOutput()
		require.NoError(t, err, string(out))
	}
	git("init", "-b", "main")
	git("config", "user.name", "Test")
	git("config", "user.email", "test@example.invalid")
	require.NoError(t, os.WriteFile(filepath.Join(parent, "file"), []byte("base"), 0o600))
	git("add", "file")
	git("commit", "-m", "base")
	worker := filepath.Join(t.TempDir(), "worker")
	git("worktree", "add", "--detach", worker, "HEAD")
	resolved, err := filepath.EvalSymlinks(worker)
	require.NoError(t, err)
	return parent, resolved
}

// P7: bug research evidence is read from the worker's checkout.
func TestB099_P7_ResearchEvidenceRoot(t *testing.T) {
	parent, worker := b099Repository(t)
	transitioner := &b099Transitioner{reads: []b099Read{b099Status("research", "completed")}}
	deps := b099Deps(transitioner, b099Actions(map[string]string{"research": config.ActionSpawnAgent}))

	b099Run(t, deps, RunOptions{EntityType: "bug", ProjectRoot: parent, WorkingDir: worker}, b099Want{
		outcome: "completed", final: "completed", completed: 1, stages: 1, targets: []string{"completed"},
	})

	require.Len(t, transitioner.options, 1)
	assert.Equal(t, worker, transitioner.options[0].ResearchArtifactRoot)
}

// P7: an unresolvable evidence root fails without a transition.
func TestB099_P7_ResearchEvidenceRootFailure(t *testing.T) {
	transitioner := &b099Transitioner{reads: []b099Read{b099Status("research", "completed")}}
	deps := b099Deps(transitioner, b099Actions(map[string]string{"research": config.ActionSpawnAgent}))
	opts := RunOptions{EntityType: "bug", ProjectRoot: t.TempDir(), WorkingDir: t.TempDir()}

	b099Run(t, deps, opts, b099Want{
		outcome: "failed", final: "research", phase: "research_evidence_root",
		errText: "repository", completed: 1, stages: 1,
	})
}
