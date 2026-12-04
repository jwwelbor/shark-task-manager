package runner

import (
	"context"
	"errors"
	"path/filepath"
	"testing"

	"github.com/jwwelbor/shark-task-manager/internal/config"
	"github.com/jwwelbor/shark-task-manager/internal/gatepersist"
	"github.com/jwwelbor/shark-task-manager/internal/gateresult"
	"github.com/jwwelbor/shark-task-manager/internal/models"
	"github.com/stretchr/testify/require"
)

type b116FailMainTransition struct {
	*e2eGateTransitioner
	attempts int
}

func (s *b116FailMainTransition) Transition(context.Context, models.EntityType, string, string, string, string, gatepersist.TransitionGuard) (string, bool, error) {
	s.attempts++
	return "todo", false, errors.New("injected transition failure")
}

// Invalid structured output must never fall back to the legacy route. An
// admitted hold whose guarded transition fails must not confirm retirement.
func TestB116_C2_GateFailuresNeverRetireOrFallBack(t *testing.T) {
	for _, tc := range []struct {
		name, reply string
		admitted    bool
	}{
		{"legacy-looking malformed", "RECOMMENDED OUTCOME: blocked", false},
		{"transition failure", b116Envelope("park"), true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			const key = "E01-F01-001"
			base := &e2eGateTransitioner{status: map[string]string{key: "todo"}, resultContract: "gate_result_v1", outcomeRoles: map[string]gateresult.OutcomeRole{"park": gateresult.RoleHold}, outcomes: map[string]string{"park": "todo"}}
			store := &b116FailMainTransition{e2eGateTransitioner: base}
			lease := &b116IdempotentLease{}
			notes := &fakeNoteWriter{}
			coordinator := gatepersist.NewCoordinator(notes, fakeNoteReader{}, fakeHistoryReader{}, fakeStatusValidator{valid: map[string]bool{"todo": true}}, store, store, lease, store)
			calls := 0
			controller, err := NewRunController(RunControllerDeps{Transitioner: base, ActionSvc: &MockActionService{GetStatusActionPopulatedFunc: func(context.Context, string, map[string]string) (*config.PopulatedAction, error) {
				return &config.PopulatedAction{Action: config.ActionSpawnAgent, Provider: "anthropic", Instruction: "work"}, nil
			}}, WorkflowSvc: defaultWorkflowSvc(), Dispatchers: b116Dispatcher(&calls, tc.reply), GateIngest: &GateIngestDeps{Coordinator: coordinator}})
			require.NoError(t, err)
			root := t.TempDir()
			result, err := controller.Run(context.Background(), key, RunOptions{ProjectRoot: root, RunID: "b116-failure", SessionID: "lease", EntityType: "task"})
			require.NoError(t, err)
			require.Equal(t, "failed", result.Outcome)
			require.Equal(t, 1, calls)
			require.Equal(t, "todo", base.status[key])
			require.Zero(t, lease.releases)
			resultPath := filepath.Join(root, ".shark", "runs", gateStageRunID("b116-failure", key, 1), "result.json")
			if tc.admitted {
				require.Equal(t, 1, store.attempts)
				require.FileExists(t, resultPath)
				require.Equal(t, "GateResult v1 ingestion failed", result.Error)
				require.NotContains(t, result.Error, "injected transition failure")
			} else {
				require.Zero(t, store.attempts)
				require.Empty(t, notes.notes)
				require.NoFileExists(t, resultPath)
			}
		})
	}
}
