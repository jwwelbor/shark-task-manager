package services

import (
	"testing"

	"github.com/jwwelbor/shark-task-manager/internal/models"
	"github.com/stretchr/testify/require"
)

func TestDependencyEpicTriggerKeepsFirstReopenedFeatureInIDOrder(t *testing.T) {
	initial := cascadeTrigger{triggerKey: "root", triggerType: models.EntityTypeTask}
	selected, ok := selectTaskEpicTrigger(initial, false, taskFeatureRefresh{key: "E01-F09", epicID: 1, reopened: true})
	require.True(t, ok)
	selected, ok = selectTaskEpicTrigger(selected, ok, taskFeatureRefresh{key: "E01-F02", epicID: 1, reopened: true})
	require.True(t, ok)
	require.Equal(t, "E01-F09", selected.triggerKey)
	require.Equal(t, models.EntityTypeFeature, selected.triggerType)
	selected, _ = selectTaskEpicTrigger(selected, ok, taskFeatureRefresh{key: "E01-F01", epicID: 1, reopened: false})
	require.Equal(t, "E01-F09", selected.triggerKey)
}
