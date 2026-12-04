package runner

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	"github.com/jwwelbor/shark-task-manager/internal/config"
	"github.com/jwwelbor/shark-task-manager/internal/services"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestB111_O1_CascadeChildFailureUsesInheritedIdentity(t *testing.T) {
	buf := captureSlog(t)
	root := t.TempDir()
	childKey := "E01-F01-001"
	childTrans := &b099Transitioner{reads: []b099Read{b099Dev(), b099Dev()}}
	childDeps := b099Deps(childTrans, b099Actions(map[string]string{"development": config.ActionSpawnAgent}))
	childDeps.Dispatchers = b099Dispatch(&DispatchResult{Command: "child command", Stdout: `{"outcome":"blocked"`}, nil)
	child, err := NewRunController(childDeps)
	require.NoError(t, err)
	parentDeps := b099Deps(&b099Transitioner{reads: []b099Read{b099Status("active")}}, b099Actions(map[string]string{"active": config.ActionCascade}))
	parentDeps.ChildrenSvc = &MockCascadeChildrenService{DescribeDispatchableChildrenFunc: func(context.Context, string, string) (services.CascadeChildrenState, error) {
		return services.CascadeChildrenState{Children: []services.CascadeChild{{Key: childKey, EntityType: "task"}}, TotalChildren: 1, NonTerminalChildren: 1}, nil
	}}
	parentDeps.RunChild = func(ctx context.Context, kind, key string, opts RunOptions) (*RunResult, error) {
		opts.EntityType = kind
		return child.Run(ctx, key, opts)
	}
	parent, err := NewRunController(parentDeps)
	require.NoError(t, err)
	result, err := parent.Run(context.Background(), "E01-F01", RunOptions{EntityType: "feature", RunID: "cascade-b111", ProjectRoot: root, Observability: obsWithTranscripts(0, true)})
	require.NoError(t, err)
	assert.Equal(t, "failed", result.Outcome)
	assert.Empty(t, childTrans.targets)
	rel := relPathFor("cascade-b111", childKey, 1, "development", "anthropic")
	content, err := os.ReadFile(filepath.Join(root, rel))
	require.NoError(t, err)
	assert.Equal(t, expectedTranscript("child command", 0, 0, `{"outcome":"blocked"`, ""), string(content))
	failures := eventsByMsg(parseEvents(t, buf), "run.stage.error")
	require.Len(t, failures, 2)
	assert.Equal(t, "outcome", failures[0]["phase"])
	assert.Equal(t, childKey, failures[0]["entity_key"])
	assert.Equal(t, rel, failures[0]["transcript_path"])
	assert.Equal(t, "cascade_child", failures[1]["phase"])
	assert.Equal(t, "E01-F01", failures[1]["entity_key"])
}
