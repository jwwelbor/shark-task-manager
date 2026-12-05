package services

import (
	"context"
	"testing"

	"github.com/jwwelbor/shark-task-manager/internal/config"
	"github.com/jwwelbor/shark-task-manager/internal/models"
	"github.com/jwwelbor/shark-task-manager/internal/workflow"
	"github.com/stretchr/testify/require"
)

func TestB104_ResearchCheckoutDetectionFollowsOutcomeGate(t *testing.T) {
	for _, tc := range []struct {
		name, outcomes string
		want           bool
	}{
		{"custom forward without pass", "simple: spec, fail: alpha, blocked: blocked", true},
		{"all exempt", "fail: alpha, recheck: alpha, blocked: blocked, drop: dropped", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			wf := parseGateWorkflow(t, "research: {phase: research, outcomes: {"+tc.outcomes+"}}\n"+
				"  dropped: {phase: done, terminal: true, exclude_from_progress: true}")
			svc := workflow.NewServiceFromMultiLevel(&config.MultiLevelWorkflow{Change: wf}).ForLevel(workflow.LevelChange)
			require.Equal(t, tc.want, HasResearchGate(svc))
			require.Equal(t, tc.want, CanReadResearchAt(svc, "research"))
			require.Equal(t, tc.want, CanReadResearchAt(svc, "blocked"))
			require.False(t, CanReadResearchAt(svc, "alpha"))
		})
	}
}

func TestB104_CustomForwardUsesBoundResearchCheckout(t *testing.T) {
	for _, status := range []string{"research", "blocked"} {
		for _, validWorker := range []bool{true, false} {
			t.Run(status+map[bool]string{true: "/valid-worker", false: "/invalid-worker"}[validWorker], func(t *testing.T) {
				f := newB119Fixture(t)
				t.Chdir(f.parent)
				worker, parent := b119ValidReport, "invalid report"
				if !validWorker {
					worker, parent = parent, worker
				}
				f.write(t, f.wt, worker)
				f.write(t, f.parent, parent)
				f.feature.Status = models.FeatureStatus(status)
				rig := newPreservationRig(status)
				root := b104Root(t, "  research: {phase: research, outcomes: {simple: spec, fail: assess, blocked: blocked}}\n")
				svc := rig.wire(NewEntityService(root).ForLevel(workflow.LevelFeature))
				if status == "blocked" {
					svc.SetHistoryRepo(&parkedReader{preservationHistory: rig.history, past: parkedPath("research", "blocked")})
				}
				repo := &b119FeatureRepo{preservationRig: rig, feature: f.feature}
				_, err := svc.TransitionStatus(context.Background(), repo, models.EntityTypeFeature, f.feature.Key, "spec", TransitionOptions{ResearchCheckout: &f.binding}, DefaultTransitionFeatures(), nil)
				if validWorker {
					require.NoError(t, err)
					require.NotEmpty(t, rig.updates)
				} else {
					require.Error(t, err)
					var transition *ResearchTransitionError
					var rejection *TransitionRejectedError
					require.ErrorAs(t, err, &transition)
					require.ErrorAs(t, err, &rejection)
					rig.requireNoWrite(t)
				}
			})
		}
	}
}
