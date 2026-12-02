// B100: keyed `shark plan` is read-only. Its automatic hops are virtual: they
// never reach the writer, never leave a parking step by the sorted-first exit,
// and stop on a repeated virtual state.
package commands

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func b100PlanCache(t *testing.T, status, internalAction, parkingStatus string) (*planAdapterCache, *b100WriteRecorder) {
	t.Helper()
	cache, recorder := b100ParkingCache(t, status, internalAction, parkingStatus)
	return &planAdapterCache{nextAdapterCache: cache, maxParallelItems: 1}, recorder
}

// TC-B100-C3 plan: an all-terminal cascade from a parking parent writes nothing
// and never takes the sorted-first exit.
func TestB100_KeyedPlan_CascadeFromParkingWritesNothing(t *testing.T) {
	cache, recorder := b100PlanCache(t, "parked", "cascade", "parked")
	b100AllChildrenTerminal(t)

	resp, err := resolvePlanDispatch(context.Background(), cache, "feature", "E01-F01", 0)

	require.NoError(t, err)
	assert.Empty(t, recorder.writes, "keyed plan never writes status")
	assert.NotEqual(t, "alpha", resp.Status, "no sorted-first exit from a parking step")
	assert.Contains(t, resp.Error, "parking")
}

// TC-B100-C4 plan: the advance_status placeholder on a parking step writes nothing.
func TestB100_KeyedPlan_AdvancePlaceholderFromParkingWritesNothing(t *testing.T) {
	cache, recorder := b100PlanCache(t, "active", "advance_status", "active")

	resp, err := resolvePlanDispatch(context.Background(), cache, "feature", "E01-F01", 0)

	require.NoError(t, err)
	assert.Empty(t, recorder.writes)
	assert.Contains(t, resp.Error, "parking")
}

// TC-B100-C3/C4 plan control: a nonparking automatic hop is virtual, so it
// still advances the preview but performs no write.
func TestB100_KeyedPlan_NonParkingHopIsVirtual(t *testing.T) {
	cache, recorder := b100PlanCache(t, "active", "advance_status", "parked")

	resp, err := resolvePlanDispatch(context.Background(), cache, "feature", "E01-F01", 0)

	require.NoError(t, err)
	assert.Empty(t, recorder.writes, "keyed plan never writes status")
	assert.NotEqual(t, "active", resp.Status, "the preview follows the virtual hop")
	assert.NotEmpty(t, resp.Status)
}
