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

func TestFeatureBatchEpicRegressionRecognizesTerminalStatusCase(t *testing.T) {
	feature := &models.Feature{BaseEntity: models.BaseEntity{Key: "E01-F01"}, EpicID: 1}
	root := cascadeTrigger{triggerKey: feature.Key, triggerType: models.EntityTypeFeature}
	policy := models.TaskDependencyStatusPolicy{TerminalStatuses: []string{"shipped", "legacy_done"}}
	transitions := []models.TaskStatusTransition{{TaskKey: "T-E01-F01-001", From: "LEGACY_DONE", To: "completed"}}
	got := completionEpicTrigger(root, feature, transitions, policy)
	require.Equal(t, models.EntityTypeTask, got.triggerType)
	require.Equal(t, "T-E01-F01-001", got.triggerKey)
	require.Equal(t, "regression", got.triggerKind)
}
