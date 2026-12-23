package commands

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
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
				assertB115AggregationProjection(t, stage, jsonMode)
			})
		}
	}
}

func assertB115AggregationProjection(t *testing.T, stage string, jsonMode bool) {
	t.Helper()
	// Run inside an isolated temp project configured for Turso so
	// prepareFeatureCompletionBackup skips local file backup and never depends
	// on (or copies) a repository-root shark-tasks.db (Q4).
	tmpDir := t.TempDir()
	require.NoError(t, os.WriteFile(
		filepath.Join(tmpDir, ".sharkconfig.json"),
		[]byte(`{"database":{"backend":"turso","url":"libsql://fixture.invalid"}}`),
		0o600,
	))
	t.Chdir(tmpDir)
	cli.GlobalConfig.JSON, cli.GlobalConfig.NoColor = jsonMode, true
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
	text := captureFD(t, stream, func() { runErr = runFeatureComplete(cmd, []string{"E01-F01"}) })
	var exitErr *cli.ExitError
	require.ErrorAs(t, runErr, &exitErr)
	require.Equal(t, 2, exitErr.Code)
	require.True(t, exitErr.Silent)
	require.Contains(t, text, "internal workflow configuration error")
	for _, forbidden := range []string{"does not exist", "shark feature list", "secret_a", "secret_b", "primary: true"} {
		require.NotContains(t, text, forbidden)
	}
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
}
