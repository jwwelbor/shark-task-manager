package contracts

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestTC009FailurePersistsCompleteChangedPathInventory(t *testing.T) {
	f := prepareBugPlanApprovalFixture(t)
	attachPlanApprovalEvidence(t, f)
	f.write("approved")
	f.shark("run", "B001", "--apply-result", f.resultPath, "--run-id", "inventory-approval", "--session", "fixture-session")
	f.shark("status", "advance", "B001", "--outcome", "pass", "--session", "fixture-session")
	f.write("pass")
	worker := filepath.Join(t.TempDir(), "worker")
	tc009Git(t, f.project, nil, "worktree", "add", "--detach", worker, "HEAD")
	require.NoError(t, os.WriteFile(filepath.Join(worker, "a-oversized.go"), []byte(strings.Repeat("package p\n", 501)), 0600))
	require.NoError(t, os.WriteFile(filepath.Join(worker, "z-small.go"), []byte("package p\n"), 0600))
	f.shark("run", "B001", "--apply-result", f.resultPath, "--run-id", "inventory-development", "--session", "fixture-session", "--workdir", worker)
	summary := tc009ReadSelectedCheck(t, f, "inventory-development")
	require.Contains(t, summary, "changed_files=2")
	for _, name := range []string{"a-oversized.go", "z-small.go"} {
		require.Contains(t, summary, fmt.Sprintf("changed_path_hex=%x", name))
	}
}
