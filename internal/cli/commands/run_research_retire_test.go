package commands

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/jwwelbor/shark-task-manager/internal/gatepersist"
	"github.com/jwwelbor/shark-task-manager/internal/models"
	"github.com/jwwelbor/shark-task-manager/internal/test/researchrig"
)

const r04TerminalResearch = `version: "1.0"
start: research
steps:
  research:
    phase: research
    result_contract: gate_result_v1
    outcome_roles: {pass: success}
    outcomes: {pass: complete}
  complete:
    phase: done
    terminal: true
`

type r04Transition struct {
	gatepersist.Transitioner
	onApplied func()
}

func (r r04Transition) Transition(ctx context.Context, typ models.EntityType, key, target, reason, agent string, guard gatepersist.TransitionGuard) (string, bool, error) {
	from, applied, err := r.Transitioner.Transition(ctx, typ, key, target, reason, agent, guard)
	if applied {
		r.onApplied()
	}
	return from, applied, err
}

func TestB119R04TerminalApplyRetiresWhenOriginalAliasDisappears(t *testing.T) {
	r := researchrig.NewWith(t, researchrig.Options{FeatureWorkflow: r04TerminalResearch})
	r.WriteReport(t, r.Linked, researchrig.ValidReport)
	alias := filepath.Join(r.Base, "selected")
	require.NoError(t, os.Symlink(r.Linked, alias))
	r.Coordinator.Transition = r04Transition{r.Transitioner, func() {
		require.NoError(t, os.Remove(alias))
	}}
	deps := applyResultDeps{
		Transitioner: r.EntityTransitioner(), Coordinator: r.Coordinator, ProjectRoot: r.Parent,
		WorkingDir: alias, RunID: "r04-terminal", EntityType: "feature", EntityKey: researchrig.Key,
		SessionID: "s", WorkflowSvc: r.Workflow().ForLevel("feature"),
	}
	out, err := applyResultIngest(context.Background(), deps, []byte(b119ResumeEnvelope))
	require.NoError(t, err)
	require.Equal(t, "complete", out.ToStatus)
	require.True(t, out.TransitionApplied)
	require.True(t, out.LeaseReleased)
	require.Equal(t, 1, r.Released())
	require.Len(t, r.History, 1)
}
