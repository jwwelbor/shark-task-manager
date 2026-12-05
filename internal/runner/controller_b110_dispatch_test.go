package runner

import (
	"context"
	"testing"

	"github.com/jwwelbor/shark-task-manager/internal/config"
	"github.com/jwwelbor/shark-task-manager/internal/services"
	"github.com/stretchr/testify/require"
)

func TestB110_ParentAndCascadeChildDispatchInputs(t *testing.T) {
	root := t.TempDir()
	parentStep := b099Step("approved", map[string]string{"pass": "active"}, "active")
	active := b099Step("active", map[string]string{"pass": "completed"}, "completed")
	parent := &b099Transitioner{reads: []b099Read{parentStep, parentStep, active, active}}
	deps := b099Deps(parent, b110DispatchActions("approved", "anthropic", "claude-opus-4"))
	var parentInput, childInput []DispatchInput
	deps.Dispatchers = b110CaptureDispatch("anthropic", &parentInput)
	deps.ChildrenSvc = b099Children(b099OneChild, b099AllTerminal)
	deps.RunChild = b110RunCascadeChild(t, &childInput)
	ctrl, err := NewRunController(deps)
	require.NoError(t, err)
	result, err := ctrl.Run(context.Background(), "E01-F01", RunOptions{
		EntityType: "feature", WorkingDir: root, SessionID: "cascade-session",
	})
	require.NoError(t, err)
	require.Equal(t, "completed", result.Outcome, result.Error)
	require.Equal(t, "completed", result.FinalStatus)
	b110AssertDispatchInput(t, "dispatch.parent", root, "E01-F01", "claude-opus-4", parentInput)
	b110AssertDispatchInput(t, "dispatch.cascade-child", root, "E01-F01-002", "gpt-test-exact", childInput)
	require.Len(t, parent.options, 2)
	b110Witness(t, "dispatch.parent-explicit-pass", services.TransitionOptions{
		SessionID: "cascade-session", FromStatus: "approved", Outcome: "pass", GuardAdvance: true,
		UnboundResearchCheckout: true, SynthesizeBackwardReason: "pass",
	}, parent.options[0])
}

func b110RunCascadeChild(t *testing.T, inputs *[]DispatchInput) CascadeChildRunner {
	t.Helper()
	return func(ctx context.Context, entityType, key string, opts RunOptions) (*RunResult, error) {
		require.Equal(t, "task", entityType)
		step := b099Step("development", map[string]string{"pass": "completed"}, "completed")
		child := &b099Transitioner{reads: []b099Read{step}}
		deps := b099Deps(child, b110DispatchActions("development", "openai", "gpt-test-exact"))
		deps.Dispatchers = b110CaptureDispatch("openai", inputs)
		ctrl, err := NewRunController(deps)
		require.NoError(t, err)
		result, err := ctrl.Run(ctx, key, opts)
		require.NoError(t, err)
		require.Equal(t, "completed", result.FinalStatus, result.Error)
		b110Witness(t, "dispatch.child-explicit-pass", []services.TransitionOptions{{
			SessionID: "cascade-session", FromStatus: "development", Outcome: "pass", GuardAdvance: true,
			UnboundResearchCheckout: true, SynthesizeBackwardReason: "pass",
		}}, child.options)
		return result, nil
	}
}

func b110DispatchActions(spawnStatus, provider, model string) *MockActionService {
	return &MockActionService{GetStatusActionPopulatedFunc: func(_ context.Context, status string, _ map[string]string) (*config.PopulatedAction, error) {
		switch status {
		case spawnStatus:
			return &config.PopulatedAction{Action: config.ActionSpawnAgent, Provider: provider, Model: model, Instruction: "Do the work."}, nil
		case "active":
			return &config.PopulatedAction{Action: config.ActionCascade}, nil
		default:
			return nil, nil
		}
	}}
}

func b110CaptureDispatch(selected string, inputs *[]DispatchInput) map[string]AgentDispatcher {
	return map[string]AgentDispatcher{
		selected: &MockDispatcher{DispatchFunc: func(_ context.Context, input DispatchInput) (*DispatchResult, error) {
			*inputs = append(*inputs, input)
			return &DispatchResult{Stdout: "RECOMMENDED OUTCOME: pass"}, nil
		}},
		"": &MockDispatcher{DispatchFunc: func(context.Context, DispatchInput) (*DispatchResult, error) {
			return nil, errB099
		}},
	}
}

func b110AssertDispatchInput(t *testing.T, clause, root, key, model string, inputs []DispatchInput) {
	t.Helper()
	require.Len(t, inputs, 1, "selected dispatcher must receive exactly one launch")
	input := inputs[0]
	b110Witness(t, clause, [3]string{root, key, model}, [3]string{input.WorkingDir, input.EntityKey, input.Model})
}
