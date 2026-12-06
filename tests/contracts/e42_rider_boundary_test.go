package contracts

import (
	"os/exec"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestTC007_RiderBoundedPathRecords(t *testing.T) {
	script := filepath.Join("..", "..", "skills", "shark-rider", "scripts", "test_bug_file_preapply.py")
	output, err := exec.Command("python3", script).CombinedOutput()
	require.NoError(t, err, string(output))
}

func TestTC007_ValidateProposalDoesNotWrite(t *testing.T) {
	f := prepareBugPlanApprovalFixture(t)
	attachPlanApprovalEvidence(t, f)
	f.write("approved")
	f.shark("run", "B001", "--apply-result", f.resultPath, "--run-id", "validation-approval", "--session", "fixture-session")
	f.shark("status", "advance", "B001", "--outcome", "pass", "--session", "fixture-session")
	f.write("pass")
	before := [][]byte{f.shark("get", "B001"), f.shark("history", "B001"), f.shark("bug", "notes", "B001"), f.shark("claims")}
	f.shark("run", "B001", "--validate-result", f.resultPath, "--session", "fixture-session")
	after := [][]byte{f.shark("get", "B001"), f.shark("history", "B001"), f.shark("bug", "notes", "B001"), f.shark("claims")}
	require.Equal(t, before, after)
}
