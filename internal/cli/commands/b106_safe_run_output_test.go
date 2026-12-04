package commands

import (
	"encoding/json"
	"testing"

	cli "github.com/jwwelbor/shark-task-manager/internal/cli"
	"github.com/jwwelbor/shark-task-manager/internal/runner"
	"github.com/stretchr/testify/require"
)

func TestB106_O9_RunOutputOmitsFailedDecodedReply(t *testing.T) {
	originalJSON, originalField := cli.GlobalConfig.JSON, cli.GlobalConfig.Field
	defer func() {
		cli.GlobalConfig.JSON = originalJSON
		cli.GlobalConfig.Field = originalField
	}()

	result := &runner.RunResult{
		EntityKey:   "E01-F01-001",
		FinalStatus: "in_progress",
		Outcome:     "failed",
		Error:       "conflicting outcome lines: first pass, second unrecognized outcome",
		Stages: []runner.StageLog{{
			Status: "in_progress", Action: "spawn_agent", Provider: "anthropic",
		}},
	}

	cli.GlobalConfig.JSON = false
	textOutput := capturingOutput(func() { require.NoError(t, outputRunResult(result)) })
	require.Contains(t, textOutput, result.Error)
	require.NotContains(t, textOutput, "private-worker-marker")
	require.NotContains(t, textOutput, "      output:")

	cli.GlobalConfig.JSON = true
	cli.GlobalConfig.Field = ""
	jsonOutput := capturingOutput(func() { require.NoError(t, outputRunResult(result)) })
	var got map[string]any
	require.NoError(t, json.Unmarshal([]byte(jsonOutput), &got))
	require.Equal(t, result.Error, got["error"])
	stages := got["stages"].([]any)
	require.Len(t, stages, 1)
	stage := stages[0].(map[string]any)
	_, hasSummary := stage["output_summary"]
	require.False(t, hasSummary)
	require.NotContains(t, jsonOutput, "private-worker-marker")
}

func TestB106_O8_RunOutputOmitsTransitionlessStructuredSummary(t *testing.T) {
	originalJSON, originalField := cli.GlobalConfig.JSON, cli.GlobalConfig.Field
	defer func() {
		cli.GlobalConfig.JSON = originalJSON
		cli.GlobalConfig.Field = originalField
	}()

	result := &runner.RunResult{
		EntityKey: "E01-F01-001", FinalStatus: "todo", Outcome: "failed",
		Error:  "structured gate status changed to a terminal or transitionless state before result admission",
		Stages: []runner.StageLog{{Status: "todo", Action: "spawn_agent", Provider: "anthropic"}},
	}
	cli.GlobalConfig.JSON = false
	textOutput := capturingOutput(func() { require.NoError(t, outputRunResult(result)) })
	require.Contains(t, textOutput, result.Error)
	require.NotContains(t, textOutput, "output:")
	require.NotContains(t, textOutput, "private-worker-marker")

	cli.GlobalConfig.JSON = true
	cli.GlobalConfig.Field = ""
	jsonOutput := capturingOutput(func() { require.NoError(t, outputRunResult(result)) })
	var got map[string]any
	require.NoError(t, json.Unmarshal([]byte(jsonOutput), &got))
	require.Equal(t, result.Error, got["error"])
	stages := got["stages"].([]any)
	require.Len(t, stages, 1)
	stage := stages[0].(map[string]any)
	_, hasSummary := stage["output_summary"]
	require.False(t, hasSummary)
	require.NotContains(t, jsonOutput, "private-worker-marker")
}
