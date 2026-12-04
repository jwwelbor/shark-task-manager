package runner

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/jwwelbor/shark-task-manager/internal/config"
	"github.com/jwwelbor/shark-task-manager/internal/gateresult"
)

func TestB092_B116_LegacyBlockedSelfRouteSkipsReworkSnapshot(t *testing.T) {
	read := b099Step("development", map[string]string{"blocked": "development"}, "development")
	read.info.OutcomeRoles = map[string]gateresult.OutcomeRole{"blocked": gateresult.RoleRouteRework}
	transitioner := &b099Transitioner{reads: []b099Read{read}}
	deps := b099Deps(transitioner, b099Actions(map[string]string{"development": config.ActionSpawnAgent}))
	count := 0
	deps.Dispatchers = b116Dispatcher(&count, "RECOMMENDED OUTCOME: blocked")
	ctrl, err := NewRunController(deps)
	require.NoError(t, err)
	snapshots := 0
	ctrl.reworkCandidate = func(context.Context, RunOptions, checkoutPin) (string, error) {
		snapshots++
		return failingCandidate(context.Background(), RunOptions{}, checkoutPin{})
	}
	result, err := ctrl.Run(context.Background(), b099Key, RunOptions{EntityType: "task", SessionID: "s", RunID: "r"})
	require.NoError(t, err)
	assert.Equal(t, "paused", result.Outcome)
	assert.Equal(t, "development", result.FinalStatus)
	assert.Equal(t, 1, count)
	assert.Zero(t, snapshots)
}
