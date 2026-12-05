// B100: keyed `shark next` never takes the first sorted exit from a parking
// step. Both automatic hops (all-terminal cascade and the agentless
// advance_status placeholder) stop with an actionable error and write nothing.
package commands

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/jwwelbor/shark-task-manager/internal/config/action"
	"github.com/jwwelbor/shark-task-manager/internal/models"
	"github.com/jwwelbor/shark-task-manager/internal/services"
	"github.com/jwwelbor/shark-task-manager/internal/workflow"
)

// b100WriteRecorder records every transition and reports a fixed status graph
// whose sorted-first exit ("alpha") differs from any plausible origin.
type b100WriteRecorder struct {
	status  string
	writes  []string
	reasons []string
	opts    []services.TransitionOptions
}

func (r *b100WriteRecorder) TransitionStatus(_ context.Context, _, target string, opts services.TransitionOptions) (*services.TransitionResult, error) {
	r.writes = append(r.writes, target)
	r.reasons = append(r.reasons, opts.Reason)
	r.opts = append(r.opts, opts)
	r.status = target
	return &services.TransitionResult{ToStatus: target}, nil
}

func (r *b100WriteRecorder) GetNextStatus(_ context.Context, key string) (*services.NextStatusInfo, error) {
	info := &services.NextStatusInfo{EntityKey: key, EntityType: models.EntityTypeFeature, CurrentStatus: r.status}
	if r.status == "parked" || r.status == "active" {
		info.AvailableTransitions = []services.TransitionInfoWithAction{
			{TransitionInfo: workflow.TransitionInfo{TargetStatus: "alpha"}},
			{TransitionInfo: workflow.TransitionInfo{TargetStatus: "working"}},
		}
	}
	return info, nil
}

func b100ParkingCache(t *testing.T, status, internalAction string, parkingStatus string) (*nextAdapterCache, *b100WriteRecorder) {
	t.Helper()
	stubNoEpicIntegrationCapture(t)
	original := nextIsParkingStatus
	t.Cleanup(func() { nextIsParkingStatus = original })
	nextIsParkingStatus = func(_, s string) bool { return s == parkingStatus }

	recorder := &b100WriteRecorder{status: status}
	actionSvc := &action.MockActionService{
		GetStatusActionPopulatedFunc: func(_ context.Context, s string, _ map[string]string) (*action.PopulatedAction, error) {
			if s == status {
				return &action.PopulatedAction{Action: internalAction, Instruction: "go"}, nil
			}
			return &action.PopulatedAction{Action: "pause"}, nil
		},
	}
	cache := &nextAdapterCache{
		entries: map[string]*nextAdapters{"feature": {
			transitioner: recorder,
			generator:    fixedNextPlaceholders{vars: map[string]string{}},
			actionSvc:    actionSvc,
		}},
		actionSvcRoot: actionSvc,
	}
	return cache, recorder
}

func b100AllChildrenTerminal(t *testing.T) {
	t.Helper()
	original := planDescribeDispatchableChildren
	t.Cleanup(func() { planDescribeDispatchableChildren = original })
	planDescribeDispatchableChildren = func(context.Context, string, string) (services.PlanHierarchyChildrenState, error) {
		return services.PlanHierarchyChildrenState{TotalChildren: 1}, nil
	}
}

// TC-B100-C3: an all-terminal cascade from a parking parent fails closed.
func TestB100_KeyedNext_CascadeFromParkingFailsClosed(t *testing.T) {
	cache, recorder := b100ParkingCache(t, "parked", "cascade", "parked")
	b100AllChildrenTerminal(t)

	resp, err := resolveNext(context.Background(), cache, "feature", "E01-F01", 0)

	require.NoError(t, err)
	assert.Empty(t, recorder.writes, "no automatic transition out of a parking step")
	assert.Equal(t, "error", resp.Action)
	assert.Contains(t, resp.Error, "parking")
	assert.Equal(t, "parked", resp.Status)
}

// TC-B100-C3 control: the same cascade from a nonparking parent still advances.
func TestB100_KeyedNext_CascadeFromNonParkingStillAdvances(t *testing.T) {
	cache, recorder := b100ParkingCache(t, "active", "cascade", "parked")
	b100AllChildrenTerminal(t)

	_, err := resolveNext(context.Background(), cache, "feature", "E01-F01", 0)

	require.NoError(t, err)
	assert.Equal(t, []string{"alpha"}, recorder.writes)
	assert.Equal(t, []string{"cascade completion: all child work terminal"}, recorder.reasons)
	require.Len(t, recorder.opts, 1)
	assert.Equal(t, "active", recorder.opts[0].ExpectedSource)
}

// TC-B100-C4: advance_status without an agent on a parking step (validator
// bypassed) fails closed.
func TestB100_KeyedNext_AdvancePlaceholderFromParkingFailsClosed(t *testing.T) {
	cache, recorder := b100ParkingCache(t, "active", "advance_status", "active")

	resp, err := resolveNext(context.Background(), cache, "feature", "E01-F01", 0)

	require.NoError(t, err)
	assert.Empty(t, recorder.writes)
	assert.Equal(t, "error", resp.Action)
	assert.Contains(t, resp.Error, "parking")
}

// TC-B100-C4 control: a nonparking placeholder keeps its pass/scan advance.
func TestB100_KeyedNext_AdvancePlaceholderFromNonParkingStillAdvances(t *testing.T) {
	cache, recorder := b100ParkingCache(t, "active", "advance_status", "parked")

	_, err := resolveNext(context.Background(), cache, "feature", "E01-F01", 0)

	require.NoError(t, err)
	require.NotEmpty(t, recorder.writes, "nonparking placeholder still transitions")
	assert.Empty(t, recorder.reasons[0], "agentless advance keeps empty ordinary options")
	require.NotEmpty(t, recorder.opts)
	assert.Equal(t, "active", recorder.opts[0].ExpectedSource)
}
