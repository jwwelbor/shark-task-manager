// B100: keyed `shark plan` is read-only. Its automatic hops are virtual: they
// never reach the writer, never leave a parking step by the sorted-first exit,
// and stop on a repeated virtual state.
package commands

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/jwwelbor/shark-task-manager/internal/config/action"
	"github.com/jwwelbor/shark-task-manager/internal/services"
)

func b100PlanCache(t *testing.T, status, internalAction, parkingStatus string) (*planAdapterCache, *b100WriteRecorder) {
	t.Helper()
	cache, recorder := b100ParkingCache(t, status, internalAction, parkingStatus)
	return &planAdapterCache{nextAdapterCache: cache, maxParallelItems: 1}, recorder
}

type b100OriginResolver struct {
	origin string
	err    error
}

func (r b100OriginResolver) DefaultAdvanceTarget(context.Context, *services.NextStatusInfo) (string, error) {
	return r.origin, r.err
}

// b100StubOrigin makes "active" a parking step whose history-derived origin is
// the given status (or error).
func b100StubOrigin(t *testing.T, origin string, err error) {
	t.Helper()
	oldPark, oldNew := isParkingStatus, newAdvanceTargetResolver
	t.Cleanup(func() { isParkingStatus, newAdvanceTargetResolver = oldPark, oldNew })
	isParkingStatus = func(_, s string) bool { return s == "active" }
	newAdvanceTargetResolver = func() advanceTargetResolver { return b100OriginResolver{origin: origin, err: err} }
}

// TC-B100-C3 plan: an all-terminal cascade from a real parked start resumes
// virtually to the history origin (not the sorted-first exit) and writes nothing.
func TestB100_KeyedPlan_CascadeFromParkingResumesVirtuallyToOrigin(t *testing.T) {
	cache, recorder := b100PlanCache(t, "active", "cascade", "active")
	b100AllChildrenTerminal(t)
	b100StubOrigin(t, "code_review", nil)

	resp, err := resolvePlanDispatch(context.Background(), cache, "feature", "E01-F01", 0)

	require.NoError(t, err)
	assert.Empty(t, recorder.writes, "keyed plan never writes status")
	assert.Equal(t, "code_review", resp.Status, "virtual resume to the history origin, not the sorted-first exit")
	assert.Empty(t, resp.Error)
}

// TC-B100-C3 plan: unusable history stops the preview with the resolver's
// actionable error and writes nothing.
func TestB100_KeyedPlan_CascadeFromParkingUnresolvedOriginStops(t *testing.T) {
	cache, recorder := b100PlanCache(t, "active", "cascade", "active")
	b100AllChildrenTerminal(t)
	b100StubOrigin(t, "", errors.New("resume target unresolved: history holds no earlier step"))

	resp, err := resolvePlanDispatch(context.Background(), cache, "feature", "E01-F01", 0)

	require.NoError(t, err)
	assert.Empty(t, recorder.writes)
	assert.Equal(t, "error", resp.Action)
	assert.Contains(t, resp.Error, "resume target unresolved")
}

// TC-B100-C4 plan: the advance_status placeholder on a real parked start
// resumes virtually to the history origin and writes nothing.
func TestB100_KeyedPlan_AdvancePlaceholderFromParkingResumesToOrigin(t *testing.T) {
	cache, recorder := b100PlanCache(t, "active", "advance_status", "active")
	b100StubOrigin(t, "code_review", nil)

	resp, err := resolvePlanDispatch(context.Background(), cache, "feature", "E01-F01", 0)

	require.NoError(t, err)
	assert.Empty(t, recorder.writes)
	assert.Equal(t, "code_review", resp.Status)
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

// TC-B100-C3/C4 plan: a synthetic A -> P -> A route takes its origin from the
// preview's own hop chain (zero history reads) and the revisit of A stops with
// the repeated-state diagnostic; nothing is written.
func TestB100_KeyedPlan_SyntheticParkingChainStopsOnRepeatedState(t *testing.T) {
	original := nextIsParkingStatus
	t.Cleanup(func() { nextIsParkingStatus = original })
	nextIsParkingStatus = func(_, s string) bool { return s == "on_hold" }
	oldNew := newAdvanceTargetResolver
	t.Cleanup(func() { newAdvanceTargetResolver = oldNew })
	newAdvanceTargetResolver = func() advanceTargetResolver {
		t.Fatal("a synthetic parking arrival must not read persisted history")
		return nil
	}
	recorder := &b100WriteRecorder{status: "active"}
	overlay := newPlanOverlay()
	virtual := overlay.adapters("feature", &nextAdapters{transitioner: recorder}).transitioner
	ctx := context.Background()

	_, err := virtual.GetNextStatus(ctx, "E01-F01")
	require.NoError(t, err)
	_, err = virtual.TransitionStatus(ctx, "E01-F01", "on_hold", services.TransitionOptions{})
	require.NoError(t, err)

	origin, err := overlay.parkingOrigin(ctx, "feature", "E01-F01", "on_hold", virtual)
	require.NoError(t, err)
	assert.Equal(t, "active", origin, "origin is the status the preview left")

	_, err = virtual.TransitionStatus(ctx, "E01-F01", origin, services.TransitionOptions{})
	require.Error(t, err)
	assert.Contains(t, err.Error(), "repeated virtual state")
	assert.Empty(t, recorder.writes)
}

// TC-B100-C3/C4/C8 plan: the prompt placeholders of the final worker leaf carry
// the virtual status, not the persisted one, and the persisted map is untouched.
func TestB100_KeyedPlan_PromptPlaceholdersCarryVirtualStatus(t *testing.T) {
	cache, recorder := b100PlanCache(t, "active", "advance_status", "parked")
	var seen []string
	cache.entries["feature"].actionSvc = &action.MockActionService{
		GetStatusActionPopulatedFunc: func(_ context.Context, s string, vars map[string]string) (*action.PopulatedAction, error) {
			seen = append(seen, s+"="+vars["status"])
			if s == "active" {
				return &action.PopulatedAction{Action: "advance_status", Instruction: "go"}, nil
			}
			return &action.PopulatedAction{Action: "spawn_agent", AgentType: "dev", Instruction: "Work the " + vars["status"] + " step"}, nil
		},
	}
	cache.entries["feature"].generator = fixedNextPlaceholders{vars: map[string]string{"status": "active"}}

	resp, err := resolvePlanDispatch(context.Background(), cache, "feature", "E01-F01", 0)

	require.NoError(t, err)
	assert.Empty(t, recorder.writes)
	assert.True(t, strings.HasSuffix(resp.Prompt, "Work the code_review step"), "virtual status rendered into the prompt")
	assert.Contains(t, seen, "code_review=code_review")
	sum := sha256.Sum256([]byte(resp.Prompt))
	assert.Equal(t, hex.EncodeToString(sum[:]), resp.PromptSHA256)
	assert.Equal(t, len([]byte(resp.Prompt)), resp.PromptBytes)
}

func TestB100KeyedPlanUsesPreviewValidator(t *testing.T) {
	for _, deny := range []bool{true, false} {
		t.Run(fmt.Sprintf("deny=%t", deny), func(t *testing.T) {
			cache, recorder := b100PlanCache(t, "active", "advance_status", "parked")
			calls := 0
			sentinel := errors.New("evidence denied")
			cache.previewValidator = func(_ context.Context, entityType, key, source, target string, _ services.TransitionOptions) error {
				calls++
				require.Equal(t, "feature", entityType)
				require.Equal(t, "E01-F01", key)
				require.Equal(t, "active", source)
				require.Equal(t, "code_review", target)
				if deny {
					return sentinel
				}
				return nil
			}
			resp, err := resolvePlanDispatch(context.Background(), cache, "feature", "E01-F01", 0)
			require.Equal(t, 1, calls)
			require.Empty(t, recorder.writes)
			if deny {
				require.ErrorContains(t, err, sentinel.Error())
				return
			}
			require.NoError(t, err)
			require.Equal(t, "code_review", resp.Status)
		})
	}
}
