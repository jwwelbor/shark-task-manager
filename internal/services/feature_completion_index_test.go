package services

import (
	"context"
	"errors"
	"testing"

	"github.com/jwwelbor/shark-task-manager/internal/models"
	"github.com/stretchr/testify/require"
)

func TestFeatureCompletionIndexChangesAreDeduplicatedOrderedAndBestEffort(t *testing.T) {
	indexer := &mockSearchIndexer{indexErr: errors.New("index unavailable")}
	svc := &FeatureService{searchIndexer: indexer}
	svc.indexCompletionChanges(context.Background(), []models.TaskStatusTransition{{TaskID: 9}, {TaskID: 2}}, []models.TaskDependencyChange{{TaskID: 5}, {TaskID: 2}}, []taskAggregateIndexChange{{models.EntityTypeFeature, 7}, {models.EntityTypeEpic, 3}, {models.EntityTypeFeature, 7}})
	require.Equal(t, []searchIndexCall{{models.EntityTypeEpic, 3}, {models.EntityTypeFeature, 7}, {models.EntityTypeTask, 2}, {models.EntityTypeTask, 5}, {models.EntityTypeTask, 9}}, indexer.indexCalls)
}
