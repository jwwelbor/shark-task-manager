package contracts

import (
	"os"
	"os/exec"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestTC007_EmptyAndConflictingOperationFlagsNeverDispatch(t *testing.T) {
	f := prepareBugPlanApprovalFixture(t)
	shim := t.TempDir()
	marker := filepath.Join(shim, "launched")
	for _, name := range []string{"claude", "codex"} {
		script := "#!/bin/sh\nprintf launched > \"" + marker + "\"\nexit 91\n"
		require.NoError(t, os.WriteFile(filepath.Join(shim, name), []byte(script), 0700))
	}
	before := [][]byte{f.shark("history", "B001"), f.shark("bug", "notes", "B001"), f.shark("claims")}
	for _, flags := range [][]string{{"--validate-result="}, {"--resume-run="}, {"--apply-result="}, {"--validate-result=x", "--resume-run=y"}, {"--resume-run=x", "--apply-result=y"}, {"--tracker-ledger-env", "--validate-result=x"}} {
		cmd := exec.Command(f.binary, append(append([]string{"run", "B001"}, flags...), "--db", f.dbPath, "--json")...)
		cmd.Dir = f.project
		cmd.Env = append(os.Environ(), "PATH="+shim+string(os.PathListSeparator)+os.Getenv("PATH"))
		output, err := cmd.CombinedOutput()
		require.Error(t, err, string(output))
		require.NotContains(t, string(output), "run.log:")
		if len(flags) > 1 {
			require.Contains(t, string(output), "conflicting")
		} else {
			require.Contains(t, string(output), "requires a nonempty")
		}
		require.NoFileExists(t, marker)
	}
	after := [][]byte{f.shark("history", "B001"), f.shark("bug", "notes", "B001"), f.shark("claims")}
	require.Equal(t, before, after)
}
