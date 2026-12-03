package runner

import (
	"context"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/jwwelbor/shark-task-manager/internal/services"
	"github.com/jwwelbor/shark-task-manager/internal/test/researchrig"
)

// B104 decision 5788 distinguishes pass and other configured forward outcomes
// from fail targets, parking, and abandonment terminals. Exercise the legal
// direct routes separately from B119's parked-route fixtures. The expected
// results here pin the delivered pass-only predicate.
const b119B104Workflow = `version: "1.0"
start: discovery
steps:
  discovery:
    phase: research
    outcomes: {pass: design, simple: tasks, quick: tasks, ship: done, fail: assess, recheck: assess, blocked: shelved, drop: dropped}
  design:
    phase: planning
    outcomes: {pass: done, fail: assess, blocked: shelved}
  tasks:
    phase: planning
    outcomes: {pass: done, fail: assess, blocked: shelved}
  assess:
    phase: assessment
    outcomes: {pass: discovery, fail: assess, blocked: shelved}
  shelved:
    phase: paused
    parking: true
  done:
    phase: done
    terminal: true
    primary: true
  dropped:
    phase: done
    terminal: true
    exclude_from_progress: true
`

func TestB119O5B104ConfiguredTargets(t *testing.T) {
	for _, tc := range []struct {
		outcome, target string
		requiresReport  bool
	}{
		{"pass", "design", true},
		{"simple", "tasks", false},
		{"quick", "tasks", false},
		{"ship", "done", false},
		{"fail", "assess", false},
		{"recheck", "assess", false},
		{"blocked", "shelved", false},
		{"drop", "dropped", false},
	} {
		t.Run(tc.outcome, func(t *testing.T) {
			r := researchrig.NewWith(t, researchrig.Options{FeatureWorkflow: b119B104Workflow, Status: "discovery"})
			transitioner := r.EntityTransitioner()
			_, err := transitioner.TransitionStatus(context.Background(), researchrig.Key, tc.target, services.TransitionOptions{Outcome: tc.outcome})
			if tc.requiresReport {
				require.ErrorContains(t, err, "cannot advance feature "+researchrig.Key+" from research")
				require.Equal(t, "discovery", r.Status())
				r.RequireNoWrites(t)
				r.WriteReport(t, r.Parent, researchrig.ValidReport)
				_, err = transitioner.TransitionStatus(context.Background(), researchrig.Key, tc.target, services.TransitionOptions{Outcome: tc.outcome})
			}
			require.NoError(t, err)
			requireB119RouteWrite(t, r, "discovery", tc.target)
		})
	}
}
