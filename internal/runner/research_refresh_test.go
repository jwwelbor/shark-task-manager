package runner

import (
	"context"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/jwwelbor/shark-task-manager/internal/gatepersist"
	"github.com/jwwelbor/shark-task-manager/internal/models"
	"github.com/jwwelbor/shark-task-manager/internal/test/researchrig"
)

const b119ResearchRefreshWorkflow = `version: "1.0"
start: before_research
steps:
  before_research:
    phase: planning
    action: spawn_agent
    outcomes:
      pass: research
  research:
    phase: research
    action: spawn_agent
    outcomes:
      pass: specification
  specification:
    phase: specification
    action: pause
`

func TestB119ResearchRefreshNeverUsesAnUnboundSelection(t *testing.T) {
	for _, tc := range []struct {
		name, parent, worker string
	}{
		{"parent_valid_worker_invalid", researchrig.ValidReport, researchrig.InvalidReport},
		{"parent_invalid_worker_valid", researchrig.InvalidReport, researchrig.ValidReport},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r := b119ResearchRefreshRig(t)
			r.WriteReport(t, r.Parent, tc.parent)
			r.WriteReport(t, r.Linked, tc.worker)
			d := driveLegacy(t, r, "before_research", r.Linked, func() { r.SetStatus("research") })
			require.Len(t, d.inputs, 1)
			require.Equal(t, r.Linked, d.inputs[0].WorkingDir)
			require.Equal(t, "before_research", d.inputs[0].Status)
			require.Equal(t, "failed", d.result.Outcome)
			require.Contains(t, d.result.Error, "research checkout was not bound before advancing")
			require.Equal(t, "research", r.Status())
			r.RequireNoWrites(t)
		})
	}
}

func TestB119ResearchRefreshWithoutSelectionUsesParent(t *testing.T) {
	r := b119ResearchRefreshRig(t)
	r.WriteReport(t, r.Parent, researchrig.ValidReport)
	r.WriteReport(t, r.Linked, researchrig.InvalidReport)
	d := driveLegacy(t, r, "before_research", "", func() { r.SetStatus("research") })
	require.Len(t, d.inputs, 1)
	requireAdvanced(t, r)
}

func TestB119GateTransitionChecksSourceAtResearchRead(t *testing.T) {
	r := b119ResearchRefreshRig(t)
	r.WriteReport(t, r.Parent, researchrig.ValidReport)
	r.WriteReport(t, r.Linked, researchrig.InvalidReport)
	// A structured result is already pinned to the source recorded by its
	// coordinator. Simulate moving the entity after that source was read,
	// immediately before the coordinator's real transition adapter runs.
	r.SetStatus("research")
	_, transitioned, err := r.Transitioner.Transition(context.Background(), models.EntityTypeFeature,
		researchrig.Key, "specification", "accepted fixture", "reviewer",
		gatepersist.TransitionGuard{FromStatus: "before_research", SessionID: "s", Outcome: "pass"})
	require.ErrorContains(t, err, "research evidence source changed")
	require.False(t, transitioned)
	require.Equal(t, "research", r.Status())
	r.RequireNoWrites(t)
}

func b119ResearchRefreshRig(t *testing.T) *researchrig.Rig {
	t.Helper()
	// No advance-guard configuration. Only the report gate may prevent writes.
	return researchrig.NewWith(t, researchrig.Options{FeatureWorkflow: b119ResearchRefreshWorkflow, Status: "before_research"})
}
