//go:build sqld

package contracts

import (
	"context"
	"testing"

	"github.com/jwwelbor/shark-task-manager/internal/dbinit"
	"github.com/stretchr/testify/require"
)

// TestSQLD_X15_F03_TaskCreationAndAggregateOverSQLD verifies the E43 -> E44-F03
// X-15 service-consumer contract against a live local sqld 0.24.32 instance,
// running the shared taskcreation.Creator, AggregateMutationCoordinator, and
// PlanHierarchyService.DescribeDispatchableChildren assertions over Schema v37.
func TestSQLD_X15_F03_TaskCreationAndAggregateOverSQLD(t *testing.T) {
	ctx := context.Background()
	_, libsqlURL := startContractSQLD(t)
	root := writeSQLDSharkConfig(t, libsqlURL, false)

	repoDB, err := dbinit.Init(ctx, dbinit.Options{ProjectRoot: root})
	require.NoError(t, err)
	t.Cleanup(func() { _ = repoDB.Close() })

	assertE44F03X15Contract(t, ctx, repoDB, root)
}
