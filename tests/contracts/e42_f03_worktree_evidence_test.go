package contracts

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/jwwelbor/shark-task-manager/internal/gaterun"
	"github.com/stretchr/testify/require"
)

func TestFailedReviewUsesParentSelectedWorktreeEvidence(t *testing.T) {
	t.Parallel()
	for _, complete := range []bool{true, false} {
		name := "sparse"
		if complete {
			name = "complete"
		}
		t.Run(name, func(t *testing.T) {
			f := prepareTC001CompleteReview(t)
			worker := filepath.Join(t.TempDir(), "worker")
			tc009Git(t, f.project, nil, "worktree", "add", "--detach", worker, "HEAD")
			require.NoError(t, os.MkdirAll(filepath.Join(worker, ".shark"), 0700))
			wf := *f
			wf.project = worker
			if complete {
				writeTC001ReviewResult(t, &wf, "fail", true)
			} else {
				require.NoError(t, os.WriteFile(f.resultPath, []byte(`{"kind":"final","recommended_outcome":"fail","gate_result":{"schema_version":1,"summary":"incomplete review"}}`), 0600))
			}
			f.shark("run", "B001", "--apply-result", f.resultPath, "--run-id", "worktree-review", "--session", "fixture-session", "--workdir", worker)
			dir, err := gaterun.RunDir(f.project, "worktree-review")
			require.NoError(t, err)
			identity, exists, err := gaterun.ReadIdentity(dir)
			require.NoError(t, err)
			require.True(t, exists)
			require.Equal(t, worker, identity.EvidenceRoot)
			_, exists, err = gaterun.ReadReviewCoverage(dir)
			require.NoError(t, err)
			// Direct uncaptured applies retain the evidence root but cannot mint new credit.
			require.False(t, exists)
		})
	}
}
