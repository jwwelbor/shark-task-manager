package commands

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"testing"

	"github.com/jwwelbor/shark-task-manager/internal/cli"
	workflowconfig "github.com/jwwelbor/shark-task-manager/internal/config/workflow"
	"github.com/jwwelbor/shark-task-manager/internal/services"
	"github.com/spf13/cobra"
	"github.com/stretchr/testify/require"
)

// TestFeatureCompleteKeepsFeatureAggregationErrorProjection verifies the
// E44-F01 B115 R10 §F23 design divergence: AmbiguousSelectionError returns
// exit 2 with a redacted configuration error, never leaking candidate names
// or primary: true text, and emits a single JSON object with zero hints in --json mode.
func TestFeatureCompleteKeepsFeatureAggregationErrorProjection(t *testing.T) {
	origCall := featureCompletionCall
	origJSON := cli.GlobalConfig.JSON
	origNoColor := cli.GlobalConfig.NoColor
	t.Cleanup(func() {
		featureCompletionCall = origCall
		cli.GlobalConfig.JSON = origJSON
		cli.GlobalConfig.NoColor = origNoColor
	})

	for _, stage := range []string{"preliminary", "admitted"} {
		for _, jsonMode := range []bool{false, true} {
			t.Run(fmt.Sprintf("%s/json=%v", stage, jsonMode), func(t *testing.T) {
				cli.GlobalConfig.JSON = jsonMode
				cli.GlobalConfig.NoColor = true
				calls := 0
				featureCompletionCall = func(context.Context, string, bool) (*services.FeatureCompleteResult, error) {
					calls++
					if stage == "admitted" && calls == 1 {
						return &services.FeatureCompleteResult{RequiresForce: true}, nil
					}
					return nil, fmt.Errorf("aggregate failure: %w", &workflowconfig.AmbiguousSelectionError{
						Selection:  "feature reopen",
						Candidates: []string{"secret_a", "secret_b"},
					})
				}
				cmd := &cobra.Command{}
				cmd.Flags().Bool("force", true, "")
				var runErr error
				stream := &os.Stderr
				if jsonMode {
					stream = &os.Stdout
				}
				text := captureFD(t, stream, func() {
					runErr = runFeatureComplete(cmd, []string{"E01-F01"})
				})
				var exitErr *cli.ExitError
				require.ErrorAs(t, runErr, &exitErr)
				require.Equal(t, 2, exitErr.Code)
				require.True(t, exitErr.Silent)
				require.Contains(t, text, "internal workflow configuration error")
				require.NotContains(t, text, "does not exist")
				require.NotContains(t, text, "shark feature list")
				require.NotContains(t, text, "secret_a")
				require.NotContains(t, text, "secret_b")
				require.NotContains(t, text, "primary: true")
				if jsonMode {
					var parsed cli.CLIError
					require.NoError(t, json.Unmarshal([]byte(text), &parsed), "expected single JSON object, got: %s", text)
					require.Equal(t, cli.ErrCodeCommandError, parsed.Code)
				}
				expected := 1
				if stage == "admitted" {
					expected = 2
				}
				require.Equal(t, expected, calls)
			})
		}
	}
}
