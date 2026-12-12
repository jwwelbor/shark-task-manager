package contracts

import (
	"os"
	"os/exec"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestTC003ApplyResultRejectsAmbiguousResultMembers(t *testing.T) {
	t.Parallel()
	for name, member := range map[string][2]string{
		"findings case":    {`"schema_version":1`, `"findings":[],"Findings":[],"schema_version":1`},
		"findings escaped": {`"schema_version":1`, `"findings":[],"\u0066indings":[],"schema_version":1`},
		"outer kind":       {`"recommended_outcome"`, `"Kind":"final","recommended_outcome"`},
	} {
		t.Run(name, func(t *testing.T) {
			f := prepareTC001CompleteReview(t)
			writeTC001ReviewResult(t, f, "fail", true)
			data, err := os.ReadFile(f.resultPath)
			require.NoError(t, err)
			changed := strings.Replace(string(data), member[0], member[1], 1)
			require.NotEqual(t, string(data), changed)
			require.NoError(t, os.WriteFile(f.resultPath, []byte(changed), 0600))
			cmd := exec.Command(f.binary, "run", "B001", "--apply-result", f.resultPath, "--run-id", "tc003-ambiguous", "--session", "fixture-session", "--db", f.dbPath, "--json")
			cmd.Dir = f.project
			out, err := cmd.CombinedOutput()
			require.Error(t, err, string(out))
			require.Contains(t, string(out), "more than once")
			require.Contains(t, string(f.shark("get", "B001", "--json")), `"code_review"`)
		})
	}
}
