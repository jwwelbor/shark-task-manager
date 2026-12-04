package runner

import (
	"context"
	"testing"

	"github.com/jwwelbor/shark-task-manager/internal/config"
	"github.com/stretchr/testify/require"
)

func TestB116_C6_ConfiguredDispatchSurvivesHoldAndRetry(t *testing.T) {
	for _, tc := range []struct {
		name    string
		replies []string
		outcome string
	}{{"hold", []string{"RECOMMENDED OUTCOME: blocked"}, "paused"}, {"retry", []string{"RECOMMENDED OUTCOME: fail", "RECOMMENDED OUTCOME: pass"}, "completed"}} {
		t.Run(tc.name, func(t *testing.T) {
			step := b099Step("development", map[string]string{"blocked": "development", "fail": "development", "pass": "completed"}, "completed")
			transitioner := &b099Transitioner{reads: []b099Read{step}}
			action := &config.PopulatedAction{Action: config.ActionSpawnAgent, AgentType: "developer", Provider: "fixture-provider", Model: "fixture-model", Effort: "high", Skills: []string{"implementation"}, Instruction: "fixture instruction"}
			actions := &MockActionService{GetStatusActionPopulatedFunc: func(context.Context, string, map[string]string) (*config.PopulatedAction, error) { return action, nil }}
			inputs := []DispatchInput{}
			assembleCalls := 0
			dispatcher := &MockDispatcher{DispatchFunc: func(_ context.Context, in DispatchInput) (*DispatchResult, error) {
				inputs = append(inputs, in)
				require.LessOrEqual(t, len(inputs), len(tc.replies))
				return &DispatchResult{Stdout: tc.replies[len(inputs)-1]}, nil
			}}
			deps := b099Deps(transitioner, actions)
			deps.Dispatchers = map[string]AgentDispatcher{"fixture-provider": dispatcher}
			deps.PromptAssembler = PromptAssemblerFunc(func(_ context.Context, in PromptAssemblyInput) (string, error) {
				assembleCalls++
				require.Equal(t, "developer", in.AgentType)
				require.Equal(t, "fixture instruction", in.Instruction)
				return in.Instruction, nil
			})
			controller, err := NewRunController(deps)
			require.NoError(t, err)
			result, err := controller.Run(context.Background(), b099Key, RunOptions{EntityType: "task", SessionID: "session"})
			require.NoError(t, err)
			require.Equal(t, tc.outcome, result.Outcome, result.Error)
			require.Len(t, inputs, len(tc.replies))
			require.Equal(t, len(tc.replies), assembleCalls)
			for _, in := range inputs {
				require.Equal(t, "fixture-model", in.Model)
				require.Equal(t, "developer", in.AgentType)
				require.Equal(t, "fixture instruction", in.Instruction)
				require.Equal(t, "development", in.Status)
			}
		})
	}
}
