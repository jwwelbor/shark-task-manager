package task

import (
	"context"
	"fmt"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestMetadataEditPreservesLegacyExecutionOrderBehavior(t *testing.T) {
	for _, variant := range []string{"normal", "parallel", "clear"} {
		t.Run(variant, func(t *testing.T) {
			legacy := b115MetadataOrderResult(t, variant, false)
			candidate := b115MetadataOrderResult(t, variant, true)
			require.Equal(t, legacy, candidate)
			want := map[string]int{"T-E91-F01-001": 2, "T-E91-F01-002": 3, "T-E91-F01-003": 1}
			if variant == "parallel" {
				want["T-E91-F01-001"], want["T-E91-F01-002"] = 1, 2
			}
			require.Equal(t, want, candidate)
		})
	}
}

func b115MetadataOrderResult(t *testing.T, variant string, candidate bool) map[string]int {
	t.Helper()
	ctx := context.Background()
	f := newSplitFixture(t, nil)
	var targetID int64
	for i := 1; i <= 3; i++ {
		created := f.task(t, fmt.Sprintf("T-E91-F01-%03d", i), "ordered", "active", 5, nil)
		_, err := f.db.ExecContext(ctx, "UPDATE tasks SET execution_order=? WHERE id=?", i, created.ID)
		require.NoError(t, err)
		if i == 3 {
			targetID = created.ID
		}
	}
	target, err := f.repo.GetByID(ctx, targetID)
	require.NoError(t, err)
	order := 1
	target.ExecutionOrder = &order
	target.Title = "reordered"
	if candidate {
		_, err = f.repo.UpdateTaskMetadata(ctx, target, variant == "parallel", variant == "clear")
	} else {
		switch variant {
		case "parallel":
			err = f.repo.UpdateNoResequence(ctx, target)
		case "clear":
			err = f.repo.UpdateClearingDependencies(ctx, target, false)
		default:
			err = f.repo.Update(ctx, target)
		}
	}
	require.NoError(t, err)
	rows, err := f.db.QueryContext(ctx, "SELECT key, execution_order FROM tasks WHERE feature_id=?", target.FeatureID)
	require.NoError(t, err)
	defer rows.Close()
	orders := map[string]int{}
	for rows.Next() {
		var key string
		var value int
		require.NoError(t, rows.Scan(&key, &value))
		orders[key] = value
	}
	require.NoError(t, rows.Err())
	require.Len(t, orders, 3)
	return orders
}
