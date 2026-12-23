package runner

import (
	"context"
	"strings"
	"testing"

	"github.com/jwwelbor/shark-task-manager/internal/config"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

type preflightSpyDispatcher struct {
	name          string
	lookPath      func(string) (string, error)
	buildCmd      func(DispatchInput) (string, error)
	dispatchCalls int
}

func (s *preflightSpyDispatcher) Name() string { return s.name }
func (s *preflightSpyDispatcher) BuildCommand(input DispatchInput) (string, error) {
	return s.buildCmd(input)
}
func (s *preflightSpyDispatcher) Preflight(input DispatchInput) error {
	return preflightDispatchInput(s.name, s.lookPath, input, s.buildCmd)
}
func (s *preflightSpyDispatcher) Dispatch(context.Context, DispatchInput) (*DispatchResult, error) {
	s.dispatchCalls++
	return &DispatchResult{ExitCode: 0}, nil
}

// TestControllerSpawn_PreflightBeforeEmit verifies R2-02: dispatchAgent runs
// DispatchPreflighter.Preflight before BuildCommand and emitStageDispatch so
// invalid effort, missing CLI, and NUL-byte failures emit run.stage.error with
// the expected phase and never call Dispatch, emit run.stage.dispatch, or log
// raw credential-bearing effort values.
func TestControllerSpawn_PreflightBeforeEmit(t *testing.T) {
	const secret = "r2_02_secret_777"
	found := func(string) (string, error) { return "/bin/fake", nil }
	missing := func(string) (string, error) { return "", assert.AnError }
	claudeBuild := (&ClaudeDispatcher{}).BuildCommand
	codexBuild := (&CodexDispatcher{}).BuildCommand

	cases := []struct {
		name      string
		tool      string
		lookPath  func(string) (string, error)
		buildCmd  func(DispatchInput) (string, error)
		model     string
		effort    string
		wantPhase string
		wantErr   string
	}{
		{name: "invalid credential effort", tool: "claude", lookPath: found, buildCmd: claudeBuild, model: "m", effort: "password=" + secret, wantPhase: "dispatch", wantErr: "invalid effort"},
		{name: "missing CLI", tool: "claude", lookPath: missing, buildCmd: claudeBuild, model: "m", effort: "high", wantPhase: "dispatch", wantErr: "claude"},
		{name: "NUL in model", tool: "claude", lookPath: found, buildCmd: claudeBuild, model: "bad\x00m", effort: "low", wantPhase: "shell_quote", wantErr: "NUL"},
		{name: "NUL in effort with codex", tool: "codex", lookPath: found, buildCmd: codexBuild, model: "m", effort: "low\x00", wantPhase: "shell_quote", wantErr: "NUL"},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			assertControllerPreflightCase(t, tc.tool, tc.lookPath, tc.buildCmd, tc.model, tc.effort, tc.wantPhase, tc.wantErr, secret)
		})
	}
}

func assertControllerPreflightCase(
	t *testing.T,
	tool string,
	lookPath func(string) (string, error),
	buildCmd func(DispatchInput) (string, error),
	model, effort, wantPhase, wantErr, secret string,
) {
	t.Helper()
	buf := captureSlog(t)
	spy := &preflightSpyDispatcher{name: tool, lookPath: lookPath, buildCmd: buildCmd}
	actions := &MockActionService{
		GetStatusActionPopulatedFunc: func(_ context.Context, status string, _ map[string]string) (*config.PopulatedAction, error) {
			if status != "in_progress" {
				return nil, nil
			}
			return &config.PopulatedAction{
				Action:      config.ActionSpawnAgent,
				AgentType:   "developer",
				Provider:    "anthropic",
				Model:       model,
				Effort:      effort,
				Instruction: "do work",
			}, nil
		},
	}

	transitioner := &b099Transitioner{reads: []b099Read{b099Status("in_progress", "completed")}}
	deps := b099Deps(transitioner, actions)
	deps.Dispatchers = map[string]AgentDispatcher{"anthropic": spy}
	ctrl, err := NewRunController(deps)
	require.NoError(t, err)
	result, err := ctrl.Run(context.Background(), b099Key, RunOptions{
		EntityType:    "task",
		Observability: obsEnabled(0),
	})
	require.NoError(t, err)
	assert.Equal(t, "failed", result.Outcome)
	assert.Contains(t, result.Error, wantErr)
	assert.Zero(t, spy.dispatchCalls, "Dispatch must not be called when Preflight fails")

	logs := buf.String()
	assert.NotContains(t, logs, "run.stage.dispatch")
	assert.Equal(t, 1, strings.Count(logs, `"msg":"run.stage.error"`), "logs=%s", logs)
	assert.Contains(t, logs, `"phase":"`+wantPhase+`"`, "logs=%s", logs)
	assert.NotContains(t, logs, secret)
}
