package runner

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/jwwelbor/shark-task-manager/internal/config"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestB111_O1_RoutingFailuresCaptureTranscript(t *testing.T) {
	for _, tc := range []struct{ action, stdout, errorText string }{
		{config.ActionSpawnAgent, `{"outcome":"blocked"`, "invalid JSON outcome in worker stdout: unexpected end of JSON input"},
		{config.ActionCheckOrResume, "RECOMMENDED OUTCOME: pass\nRECOMMENDED OUTCOME: blocked", "conflicting"},
	} {
		t.Run(tc.action, func(t *testing.T) {
			buf := captureSlog(t)
			root := t.TempDir()
			trans := &b099Transitioner{reads: []b099Read{b099Dev(), b099Dev()}}
			deps := b099Deps(trans, b099Actions(map[string]string{"development": tc.action}))
			calls := 0
			deps.Dispatchers = map[string]AgentDispatcher{"anthropic": &MockDispatcher{DispatchFunc: func(context.Context, DispatchInput) (*DispatchResult, error) {
				calls++
				return &DispatchResult{Command: "worker secret", Stdout: tc.stdout, Stderr: "diagnostic", Duration: 42 * time.Millisecond}, nil
			}}}
			ctrl, err := NewRunController(deps)
			require.NoError(t, err)
			result, err := ctrl.Run(context.Background(), b099Key, RunOptions{EntityType: "task", RunID: "b111", ProjectRoot: root, Observability: obsWithTranscripts(0, true)})
			require.NoError(t, err)
			require.Equal(t, "failed", result.Outcome)
			require.Empty(t, trans.targets)
			require.Equal(t, 1, calls)
			rel := relPathFor("b111", b099Key, 1, "development", "anthropic")
			data, err := os.ReadFile(filepath.Join(root, rel))
			require.NoError(t, err)
			assert.Equal(t, expectedTranscript("worker secret", 0, 42, tc.stdout, "diagnostic"), string(data))
			events := parseEvents(t, buf)
			failures := eventsByMsg(events, "run.stage.error")
			require.Len(t, failures, 1)
			b111AssertFailure(t, result, failures[0], rel, tc.action, tc.stdout, tc.errorText)
			require.Len(t, eventsByMsg(events, "run.stage.dispatch"), 1)
			var dispatchIndex, failureIndex int
			for i, event := range events {
				if event["msg"] == "run.stage.dispatch" {
					dispatchIndex = i
				}
				if event["msg"] == "run.stage.error" {
					failureIndex = i
				}
			}
			assert.Less(t, dispatchIndex, failureIndex)

			assert.Empty(t, eventsByMsg(events, "run.stage.complete"))
			assert.Empty(t, eventsByMsg(events, "run.stage.transition"))
		})
	}
}

func b111AssertFailure(t *testing.T, result *RunResult, failure map[string]any, rel, action, stdout, errorText string) {
	t.Helper()
	assert.Contains(t, result.Error, errorText)
	assert.Equal(t, rel, failure["transcript_path"])
	assert.Equal(t, "outcome", failure["phase"])
	assert.Equal(t, result.Error, failure["error"])
	assert.Equal(t, b099Key, failure["entity_key"])
	assert.Equal(t, "development", failure["status"])
	assert.Equal(t, "b111", failure["run_id"])
	assert.Equal(t, float64(0), failure["exit_code"])
	for _, key := range []string{"command", "stdout_tail", "stderr"} {
		assert.Equal(t, "", failure[key])
	}
	assert.NotContains(t, failure, "truncated")
	assert.Equal(t, "development", result.FinalStatus)
	assert.Equal(t, 1, result.StagesCompleted)
	require.Len(t, result.Stages, 1)
	stage := result.Stages[0]
	assert.Equal(t, b099Key, stage.EntityKey)
	assert.Equal(t, "development", stage.Status)
	assert.Equal(t, action, stage.Action)
	assert.Equal(t, "developer", stage.AgentType)
	assert.Equal(t, "anthropic", stage.Provider)
	assert.Equal(t, 42*time.Millisecond, stage.Duration)
	require.NotNil(t, stage.ExitCode)
	assert.Equal(t, 0, *stage.ExitCode)
	assert.Equal(t, stdout, stage.OutputSummary)
}

func b111Run(t *testing.T, root string, obs config.ObservabilityConfig) (*RunResult, *b099Transitioner, []map[string]any) {
	t.Helper()
	buf := captureSlog(t)
	trans := &b099Transitioner{reads: []b099Read{b099Dev(), b099Dev()}}
	deps := b099Deps(trans, b099Actions(map[string]string{"development": config.ActionSpawnAgent}))
	deps.Dispatchers = b099Dispatch(&DispatchResult{Command: "secret", Stdout: `{"outcome":"blocked"`, Stderr: "private"}, nil)
	ctrl, err := NewRunController(deps)
	require.NoError(t, err)
	result, err := ctrl.Run(context.Background(), b099Key, RunOptions{EntityType: "task", RunID: "b111", ProjectRoot: root, Observability: obs})
	require.NoError(t, err)
	return result, trans, parseEvents(t, buf)
}

func TestB111_O2_CaptureControls(t *testing.T) {
	for _, tc := range []struct {
		name                             string
		capture, events, root, writeFail bool
	}{
		{"disabled", false, true, true, false}, {"missing root", true, true, false, false},
		{"write failure", true, true, true, true}, {"events disabled", true, false, true, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			root := t.TempDir()
			if tc.writeFail {
				require.NoError(t, os.WriteFile(filepath.Join(root, ".shark"), []byte("x"), 0600))
			}
			useRoot := root
			if !tc.root {
				useRoot = ""
			}
			obs := obsWithTranscripts(0, tc.capture)
			obs.Enabled = tc.events
			result, trans, events := b111Run(t, useRoot, obs)
			assert.Equal(t, "failed", result.Outcome)
			assert.Contains(t, result.Error, "invalid JSON outcome")
			assert.Empty(t, trans.targets)
			path := filepath.Join(root, relPathFor("b111", b099Key, 1, "development", "anthropic"))
			_, err := os.Stat(path)
			if tc.events == false {
				require.NoError(t, err)
				assert.Empty(t, eventsByMsg(events, "run.stage.error"))
				return
			}
			assert.Error(t, err)
			failures := eventsByMsg(events, "run.stage.error")
			require.Len(t, failures, 1)
			assert.NotContains(t, failures[0], "transcript_path")
			if tc.writeFail {
				assert.Len(t, eventsByMsg(events, "run.transcript.warning"), 1)
			} else {
				assert.Empty(t, eventsByMsg(events, "run.transcript.warning"))
			}
		})
	}
}

func TestB111_O2_LatchSurvivesFilesystemRecovery(t *testing.T) {
	buf := captureSlog(t)
	root := t.TempDir()
	block := filepath.Join(root, ".shark")
	require.NoError(t, os.WriteFile(block, []byte("x"), 0600))
	calls := 0
	trans := &b099Transitioner{reads: []b099Read{b099Step("development", nil, "code_review"), b099Step("development", nil, "code_review"), b099Step("code_review", b099DevOutcomes, "completed", "blocked")}}
	deps := b099Deps(trans, b099Actions(map[string]string{"development": config.ActionSpawnAgent, "code_review": config.ActionSpawnAgent}))
	deps.Dispatchers = map[string]AgentDispatcher{"anthropic": &MockDispatcher{DispatchFunc: func(context.Context, DispatchInput) (*DispatchResult, error) {
		calls++
		if calls == 2 {
			require.NoError(t, os.Remove(block))
			return &DispatchResult{Stdout: `{"outcome":"blocked"`}, nil
		}
		return &DispatchResult{Stdout: "ok"}, nil
	}}}
	ctrl, err := NewRunController(deps)
	require.NoError(t, err)
	result, err := ctrl.Run(context.Background(), "E07-F01-001", RunOptions{RunID: "b111-latch", ProjectRoot: root, Observability: obsWithTranscripts(0, true)})
	require.NoError(t, err)
	assert.Equal(t, 2, calls)
	assert.Equal(t, "failed", result.Outcome)
	assert.Contains(t, result.Error, "invalid JSON outcome")
	events := parseEvents(t, buf)
	assert.Len(t, eventsByMsg(events, "run.transcript.warning"), 1)
	failures := eventsByMsg(events, "run.stage.error")
	require.Len(t, failures, 1)
	assert.NotContains(t, failures[0], "transcript_path")
	assert.Len(t, eventsByMsg(events, "run.stage.transition"), 1)
	_, err = os.Stat(filepath.Join(root, relPathFor("b111-latch", "E07-F01-001", 2, "code_review", "anthropic")))
	assert.True(t, os.IsNotExist(err))
}
