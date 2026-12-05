package commands

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/jwwelbor/shark-task-manager/internal/cli"
	workflowconfig "github.com/jwwelbor/shark-task-manager/internal/config/workflow"
	"github.com/jwwelbor/shark-task-manager/internal/services"
	"github.com/spf13/cobra"
	"github.com/stretchr/testify/require"
)

func TestFeatureCompleteKeepsFeatureAggregationErrorProjection(t *testing.T) {
	if stage := os.Getenv("B115_FEATURE_ERROR_STAGE"); stage != "" {
		runB115FeatureErrorHelper(stage)
		return
	}
	for _, stage := range []string{"preliminary", "admitted"} {
		for _, jsonMode := range []bool{false, true} {
			t.Run(fmt.Sprintf("%s/json=%v", stage, jsonMode), func(t *testing.T) {
				root := t.TempDir()
				countPath := filepath.Join(root, "calls")
				require.NoError(t, os.WriteFile(filepath.Join(root, ".sharkconfig.json"), []byte(`{"database":{"backend":"turso","url":"libsql://example.invalid"}}`), 0o600))
				cmd := exec.Command(os.Args[0], "-test.run=^TestFeatureCompleteKeepsFeatureAggregationErrorProjection$")
				cmd.Dir = root
				cmd.Env = append(os.Environ(), "B115_FEATURE_ERROR_STAGE="+stage, "B115_FEATURE_ERROR_CALLS="+countPath, fmt.Sprintf("B115_FEATURE_ERROR_JSON=%v", jsonMode))
				out, err := cmd.CombinedOutput()
				var exit *exec.ExitError
				require.ErrorAs(t, err, &exit)
				require.Equal(t, 1, exit.ExitCode())
				text := string(out)
				require.Contains(t, text, "Feature E01-F01 does not exist")
				require.Contains(t, text, "shark feature list")
				require.NotContains(t, text, "secret_a")
				require.NotContains(t, text, "primary: true")
				if jsonMode {
					require.Contains(t, text, "COMMAND_ERROR")
				}
				calls, err := os.ReadFile(countPath)
				require.NoError(t, err)
				expected := 1
				if stage == "admitted" {
					expected = 2
				}
				require.Equal(t, expected, strings.Count(string(calls), "call\n"))
			})
		}
	}
}

func runB115FeatureErrorHelper(stage string) {
	cli.GlobalConfig.JSON = os.Getenv("B115_FEATURE_ERROR_JSON") == "true"
	cli.GlobalConfig.NoColor = true
	calls := 0
	featureCompletionCall = func(context.Context, string, bool) (*services.FeatureCompleteResult, error) {
		calls++
		f, err := os.OpenFile(os.Getenv("B115_FEATURE_ERROR_CALLS"), os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o600)
		if err != nil {
			panic(err)
		}
		_, _ = f.WriteString("call\n")
		_ = f.Close()
		if stage == "admitted" && calls == 1 {
			return &services.FeatureCompleteResult{RequiresForce: true}, nil
		}
		return nil, fmt.Errorf("aggregate failure: %w", &workflowconfig.AmbiguousSelectionError{Selection: "feature reopen", Candidates: []string{"secret_a", "secret_b"}})
	}
	cmd := &cobra.Command{}
	cmd.Flags().Bool("force", true, "")
	_ = runFeatureComplete(cmd, []string{"E01-F01"})
}
