package runner

import (
	"context"
	"testing"

	"github.com/jwwelbor/shark-task-manager/internal/config"
	"github.com/stretchr/testify/require"
)

func TestB106_A3_CascadeChildUsesDecodedReply(t *testing.T) {
	step := b099Status("in_progress", "completed", "blocked")
	step.info.Outcomes = map[string]string{"pass": "completed", "blocked": "blocked"}
	childTransitions := &b099Transitioner{reads: []b099Read{step}}
	childDeps := b099Deps(childTransitions, b099Actions(map[string]string{"in_progress": config.ActionSpawnAgent}))
	raw := `{"type":"result","subtype":"success","is_error":false,"result":"RECOMMENDED OUTCOME: blocked"}`
	childDeps.Dispatchers = map[string]AgentDispatcher{"anthropic": &ClaudeDispatcher{cmdFactory: helperCommand(t, "stdout", raw), lookPathFunc: successLookPath}}
	child, err := NewRunController(childDeps)
	require.NoError(t, err)
	parentTransitions := &b099Transitioner{reads: []b099Read{b099Parent}}
	parentDeps := b099Deps(parentTransitions, b099Actions(map[string]string{"in_progress": config.ActionCascade}))
	parentDeps.ChildrenSvc = b099Children(b099OneChild)
	parentDeps.RunChild = func(ctx context.Context, entityType, key string, opts RunOptions) (*RunResult, error) {
		opts.EntityType = entityType
		return child.Run(ctx, key, opts)
	}
	parent, err := NewRunController(parentDeps)
	require.NoError(t, err)
	result, err := parent.Run(context.Background(), b099Key, RunOptions{EntityType: "feature"})
	require.NoError(t, err)
	require.NotEqual(t, "failed", result.Outcome, result.Error)
	require.Equal(t, []string{"blocked"}, childTransitions.targets)
	require.Empty(t, parentTransitions.targets)
}
