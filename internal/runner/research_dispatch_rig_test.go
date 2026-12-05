package runner

// B119 O8: the selected checkout changes nothing about the launch itself:
// provider routing, the literal populated model (or its omission) and the
// single submission per stage.

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/jwwelbor/shark-task-manager/internal/config"
	"github.com/jwwelbor/shark-task-manager/internal/test/researchrig"
)

func TestB119O8LaunchPreservesProviderAndModel(t *testing.T) {
	for _, c := range []struct{ name, model string }{
		{"literal_model_passes_through", "claude-test-literal"},
		{"omitted_model_stays_empty", ""},
	} {
		t.Run(c.name, func(t *testing.T) {
			r := researchrig.New(t)
			r.WriteReport(t, r.Linked, researchrig.ValidReport)
			var chosen, other []DispatchInput
			deps := b099Deps(r.EntityTransitioner(), &config.MockActionService{
				GetStatusActionPopulatedFunc: func(_ context.Context, status string, _ map[string]string) (*config.PopulatedAction, error) {
					if status != "research" {
						return nil, nil
					}
					return &config.PopulatedAction{Action: config.ActionSpawnAgent, AgentType: "researcher", Provider: "codex", Model: c.model, Instruction: "do"}, nil
				},
			})
			deps.WorkflowSvc = r.Workflow()
			deps.Dispatchers = map[string]AgentDispatcher{
				"codex": &MockDispatcher{DispatchFunc: func(_ context.Context, in DispatchInput) (*DispatchResult, error) {
					chosen = append(chosen, in)
					return &DispatchResult{ExitCode: 0, Stdout: "RECOMMENDED OUTCOME: pass"}, nil
				}},
				"anthropic": &MockDispatcher{DispatchFunc: func(_ context.Context, in DispatchInput) (*DispatchResult, error) {
					other = append(other, in)
					return &DispatchResult{ExitCode: 0}, nil
				}},
			}
			ctrl, err := NewRunController(deps)
			require.NoError(t, err)
			_, err = ctrl.Run(context.Background(), researchrig.Key, RunOptions{
				EntityType: "feature", SessionID: "s", RunID: "run-o8", ProjectRoot: r.Parent, WorkingDir: r.Linked, Observability: obsEnabled(0),
			})
			require.NoError(t, err)
			require.Len(t, chosen, 1, "the configured provider is submitted to exactly once")
			assert.Empty(t, other, "no other provider is launched")
			assert.Equal(t, c.model, chosen[0].Model)
			assert.Equal(t, r.Linked, chosen[0].WorkingDir)
		})
	}
}
