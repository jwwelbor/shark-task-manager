package runner

// TC-C22: the observation of structured results, and the fail-safe stops.

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/jwwelbor/shark-task-manager/internal/config"
	"github.com/jwwelbor/shark-task-manager/internal/gatepersist"
	"github.com/jwwelbor/shark-task-manager/internal/gateresult"
)

// Only the role check separates these results: everything else about the stage
// is observable, as the route_rework control shows. The route is a development
// self-route so a goal-phase pause (E42-F02) cannot decide the result.
func TestB092_C08_C22_OnlyRouteReworkResultsAreObserved(t *testing.T) {
	rig := newReworkRig(t, "task", "development")
	rig.sameCandidate()
	keys := rig.record()
	opts := RunOptions{EntityType: "task", ProjectRoot: rig.repo}
	opts.rework = newReworkGuard(opts)
	observe := rig.ctrl.gateReworkObserver(t.Context(), stageRun{key: rig.key, status: "development", opts: opts},
		&config.PopulatedAction{}, GateIngestRequest{EnvelopeBytes: []byte(reworkEnvelope("fail", "finding")), Outcomes: map[string]string{"fail": "development"}})
	result := func(role gateresult.OutcomeRole) *GateIngestResult {
		return &GateIngestResult{Result: &gatepersist.Result{ToStatus: "development"}, Role: role, OutcomeKey: "fail"}
	}

	for _, role := range []gateresult.OutcomeRole{
		gateresult.RoleSuccess, gateresult.RoleHold, gateresult.RoleBlocked, gateresult.RoleCancelled,
	} {
		assert.False(t, observe(result(role)), string(role))
		assert.False(t, observe(result(role)), "repeated "+string(role))
	}
	assert.Empty(t, *keys)

	assert.False(t, observe(result(gateresult.RoleKickbackRework)))
	assert.True(t, observe(result(gateresult.RoleKickbackRework)))
	assert.False(t, observe(result(gateresult.RoleRouteRework)))
	assert.True(t, observe(result(gateresult.RoleRouteRework)))
	assert.Len(t, *keys, 4)
}

type countingLease struct {
	gatepersist.LeaseReleaser
	releases int
}

func (l *countingLease) Release(ctx context.Context, entityType, key, session, outcome string, force bool) (bool, error) {
	l.releases++
	return l.LeaseReleaser.Release(ctx, entityType, key, session, outcome, force)
}

// A structured result is already persisted and applied when the progress check
// fails, so it keeps that target and is retired.
func TestB092_C17_C22_StructuredIdentityFailureRetiresAndStops(t *testing.T) {
	for _, tc := range []struct {
		name, source, want string
		arrange            func(rig *reworkRig)
	}{
		{"candidate", "code_review", "injected identity failure", func(rig *reworkRig) {
			rig.ctrl.reworkCandidate = failingCandidate
			rig.script("code_review", "fail")
		}},
		{"evidence", "qa", "content digest", func(rig *reworkRig) {
			rig.coordinator.Admission = func(context.Context, gatepersist.Request) error { return nil }
			rig.reply = func(string, int) string {
				return reworkEnvelope("fail", "finding", `{"kind":"bug_parent_triage_observation","pointer":"p","summary":"sha256:00"}`)
			}
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			rig := newReworkRig(t, "bug", tc.source)
			tc.arrange(rig)
			lease := &countingLease{LeaseReleaser: rig.lease}
			rig.coordinator.Lease = lease

			result := rig.run()

			assert.Equal(t, "failed", result.Outcome)
			assert.Contains(t, result.Error, tc.want)
			assert.Equal(t, "development", result.FinalStatus)
			assert.Equal(t, "development", rig.items.status[rig.key])
			assert.Equal(t, []string{tc.source}, rig.statuses())
			assert.Equal(t, 1, rig.gateMoves)
			assert.Len(t, rig.notes.notes, 1)
			assert.Equal(t, 1, lease.releases)
		})
	}
}

func TestB092_C22_CheckoutChangingDuringSnapshotIsRejected(t *testing.T) {
	for _, tc := range []struct {
		name, command, want string
		listing             int
	}{
		{"between the two snapshots", "config --file late.txt a.b c", "changed while it was being identified", 2},
		{"HEAD during one snapshot", "commit -q --allow-empty -m moved", "identity of", 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			isolateGit(t)
			root := reworkRepo(t)
			hookListing(t, tc.listing, root, tc.command)

			_, err := limitedDigest(t, root, root, defaultCandidateLimits)

			require.ErrorContains(t, err, tc.want)
			assert.ErrorContains(t, err, "changed")
		})
	}
}
