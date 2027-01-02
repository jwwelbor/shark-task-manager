package runner

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/jwwelbor/shark-task-manager/internal/config/action"
	"github.com/jwwelbor/shark-task-manager/internal/models"
)

// Every way a finished worker's reply can be refused must keep the reply; a
// Question handoff must not be written to disk.
func TestB153_EachRefusalPathKeepsTheReply(t *testing.T) {
	const reply = "RECOMMENDED OUTCOME: nonsense"
	withOutcomes := b099Status("working", "done")
	withOutcomes.info.Outcomes = map[string]string{"pass": "done"}
	for _, tc := range []struct {
		name, entity string
		reads        []b099Read
		transition   error
		dispatchErr  error
		reply        string
		kept         bool
	}{
		{name: "unknown outcome", entity: "task", reads: []b099Read{withOutcomes}, kept: true},
		{name: "rejected transition", entity: "task", reads: []b099Read{withOutcomes}, transition: errB099, reply: "RECOMMENDED OUTCOME: pass", kept: true},
		{name: "failed status re-read", entity: "task", reads: []b099Read{withOutcomes, {err: errB099}}, kept: true},
		{name: "invalid provider envelope", entity: "task", reads: []b099Read{withOutcomes}, dispatchErr: &InvalidProviderEnvelopeError{}, kept: true},
		{name: "question envelope", entity: "question", reads: []b099Read{withOutcomes}, dispatchErr: &InvalidProviderEnvelopeError{}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			root := t.TempDir()
			if tc.reply == "" {
				tc.reply = reply
			}
			done := &DispatchResult{Command: "mock-cmd", Stdout: tc.reply}
			transitioner := &b099Transitioner{reads: tc.reads, transitionErr: tc.transition}
			deps := b099Deps(transitioner, b099Actions(map[string]string{"working": action.ActionSpawnAgent}))
			deps.Dispatchers = b099Dispatch(done, tc.dispatchErr)
			ctrl, err := NewRunController(deps)
			require.NoError(t, err)
			result, err := ctrl.Run(context.Background(), b099Key, RunOptions{EntityType: tc.entity, ProjectRoot: root, RunID: "b153"})
			require.NoError(t, err)
			require.Equal(t, "failed", result.Outcome)
			if !tc.kept {
				assert.Empty(t, result.RefusedReplyPath)
				return
			}
			require.NotEmpty(t, result.RefusedReplyPath, result.Error)
			kept, err := os.ReadFile(filepath.Join(root, result.RefusedReplyPath))
			require.NoError(t, err)
			assert.Equal(t, tc.reply, string(kept))
		})
	}
}

// A cascade run must name the file its failed child's reply was kept in.
func TestB153_CascadeReportsTheChildsKeptReply(t *testing.T) {
	deps := b099Deps(&b099Transitioner{reads: []b099Read{b099Parent}}, b099Actions(map[string]string{"in_progress": action.ActionCascade}))
	deps.ChildrenSvc = b099Children(b099OneChild)
	deps.RunChild = b099ChildRunner(&RunResult{Outcome: "failed", RefusedReplyPath: "kept.txt"}, nil)
	ctrl, err := NewRunController(deps)
	require.NoError(t, err)
	result, err := ctrl.Run(context.Background(), b099Key, RunOptions{EntityType: string(models.EntityTypeFeature)})
	require.NoError(t, err)
	assert.Equal(t, "kept.txt", result.RefusedReplyPath)
}
