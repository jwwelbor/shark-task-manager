package runner

// B119 O2/O5/O7/O8: legacy dispatch and automatic advances against the real
// transition service, with opposing report copies.

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/jwwelbor/shark-task-manager/internal/config"
	"github.com/jwwelbor/shark-task-manager/internal/test/researchrig"
)

// legacyDrive runs one legacy research stage; during runs inside the worker
// dispatch, after launch and before the transition is applied.
type legacyDrive struct {
	result *RunResult
	inputs []DispatchInput
	err    error
}

func driveLegacy(t *testing.T, r *researchrig.Rig, status, workdir string, during func()) *legacyDrive {
	t.Helper()
	d := driveLegacyRaw(t, r, status, workdir, during)
	require.NoError(t, d.err)
	return d
}

func driveLegacyRaw(t *testing.T, r *researchrig.Rig, status, workdir string, during func()) *legacyDrive {
	t.Helper()
	d := &legacyDrive{}
	deps := b099Deps(r.EntityTransitioner(), b099Actions(map[string]string{status: config.ActionSpawnAgent}))
	deps.WorkflowSvc = r.Workflow()
	deps.Dispatchers = map[string]AgentDispatcher{"anthropic": &MockDispatcher{
		DispatchFunc: func(_ context.Context, in DispatchInput) (*DispatchResult, error) {
			d.inputs = append(d.inputs, in)
			if during != nil {
				during()
			}
			return &DispatchResult{ExitCode: 0, Stdout: "RECOMMENDED OUTCOME: pass"}, nil
		},
	}}
	ctrl, err := NewRunController(deps)
	require.NoError(t, err)
	d.result, d.err = ctrl.Run(context.Background(), researchrig.Key, RunOptions{
		EntityType: "feature", SessionID: "s", RunID: "run-legacy", ProjectRoot: r.Parent, WorkingDir: workdir,
		Observability: obsEnabled(0),
	})
	return d
}

// TC-O2-legacy: the selected checkout decides a legacy research transition.
func TestB119O2LegacySelectedCheckoutDecides(t *testing.T) {
	t.Run("worker_valid_parent_absent_advances", func(t *testing.T) {
		r := researchrig.New(t)
		r.WriteReport(t, r.Linked, researchrig.ValidReport)
		d := driveLegacy(t, r, "research", r.Linked, nil)
		require.Len(t, d.inputs, 1)
		assert.Equal(t, r.Linked, d.inputs[0].WorkingDir, "the worker ran in the selected project")
		requireAdvanced(t, r)
	})
	t.Run("worker_invalid_parent_valid_does_not_advance", func(t *testing.T) {
		r := researchrig.New(t)
		r.WriteReport(t, r.Parent, researchrig.ValidReport)
		r.WriteReport(t, r.Linked, researchrig.InvalidReport)
		d := driveLegacy(t, r, "research", r.Linked, nil)
		assert.Equal(t, "research", r.Status())
		r.RequireNoWrites(t)
		assert.Len(t, d.inputs, 1)
	})
}

// TC-O2-alias: retargeting the supplied alias after launch cannot redirect the read.
func TestB119O2AliasRetargetAfterLaunchUsesOriginalCheckout(t *testing.T) {
	for _, original := range []struct {
		name         string
		report, rest string
		advances     bool
	}{
		{"original_valid_other_invalid", researchrig.ValidReport, researchrig.InvalidReport, true},
		{"original_invalid_other_valid", researchrig.InvalidReport, researchrig.ValidReport, false},
	} {
		t.Run(original.name, func(t *testing.T) {
			r := researchrig.New(t)
			other := filepath.Join(r.Base, "other")
			researchrig.Git(t, r.Repo, "worktree", "add", "-q", "-b", "other", other)
			otherProject := filepath.Join(other, "sub", "proj")
			alias := filepath.Join(r.Base, "alias")
			require.NoError(t, os.Symlink(r.Linked, alias))
			r.WriteReport(t, r.Linked, original.report)
			r.WriteReport(t, otherProject, original.rest)
			driveLegacy(t, r, "research", alias, func() {
				require.NoError(t, os.Remove(alias))
				require.NoError(t, os.Symlink(otherProject, alias))
			})
			if original.advances {
				requireAdvanced(t, r)
				return
			}
			assert.Equal(t, "research", r.Status())
			r.RequireNoWrites(t)
		})
	}
}

// TC-O2-replaced: a checkout replaced at the same canonical path after the
// launch is rejected before the report is read, despite valid reports.
func TestB119O2ReplacementBeforeLegacyApplicationIsRejected(t *testing.T) {
	r := researchrig.New(t)
	r.WriteReport(t, r.Parent, researchrig.ValidReport)
	r.WriteReport(t, r.Linked, researchrig.ValidReport)
	wt := filepath.Dir(filepath.Dir(r.Linked))
	d := driveLegacy(t, r, "research", r.Linked, func() {
		researchrig.Git(t, r.Repo, "worktree", "remove", "--force", wt)
		researchrig.Git(t, r.Repo, "branch", "-D", "w")
		researchrig.Git(t, r.Repo, "worktree", "add", "-q", "-b", "w", wt)
		r.WriteReport(t, r.Linked, researchrig.ValidReport)
	})
	require.Len(t, d.inputs, 1)
	require.Equal(t, "failed", d.result.Outcome)
	require.Contains(t, d.result.Error, "checkout binding mismatch")
	require.Equal(t, "research", r.Status())
	r.RequireNoWrites(t)
}

// TC-O2-rejections: foreign, wrong-project and missing selections never launch.
func TestB119O2RejectedSelectionsNeverLaunch(t *testing.T) {
	r := researchrig.New(t)
	foreign := t.TempDir()
	researchrig.Git(t, foreign, "init", "-q")
	for name, tc := range map[string]struct{ dir, detail string }{
		"foreign_repository":          {foreign, "snapshot repository mismatch"},
		"repository_root_not_project": {filepath.Dir(filepath.Dir(r.Linked)), r.Linked},
		"missing_path":                {filepath.Join(r.Base, "absent"), "find candidate repository"},
		"file_not_directory":          {filepath.Join(r.Linked, "f"), "find candidate repository"},
	} {
		t.Run(name, func(t *testing.T) {
			d := driveLegacyRaw(t, r, "research", tc.dir, nil)
			require.ErrorContains(t, d.err, "research working directory")
			require.ErrorContains(t, d.err, tc.dir)
			require.ErrorContains(t, d.err, tc.detail)
			assert.Empty(t, d.inputs, "no launch")
			r.RequireNoWrites(t)
		})
	}
}
