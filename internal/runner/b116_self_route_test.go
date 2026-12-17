// B116: a hold that routes back to the dispatched step stops the run instead of
// redispatching. Every case drives Run and bounds the loop with a dispatch
// budget, so a missing stop fails the test instead of hanging it.
package runner

import (
	"context"
	"fmt"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/jwwelbor/shark-task-manager/internal/config"
	"github.com/jwwelbor/shark-task-manager/internal/gatepersist"
	"github.com/jwwelbor/shark-task-manager/internal/gateresult"
	"github.com/jwwelbor/shark-task-manager/internal/models"
	"github.com/jwwelbor/shark-task-manager/internal/services"
)

const b116Budget = 3

// b116Dispatcher replays replies and fails the run once the budget is spent.
func b116Dispatcher(count *int, replies ...string) map[string]AgentDispatcher {
	return map[string]AgentDispatcher{"anthropic": &MockDispatcher{
		DispatchFunc: func(context.Context, DispatchInput) (*DispatchResult, error) {
			*count++
			if *count > b116Budget {
				return &DispatchResult{ExitCode: 1, Stderr: "dispatch budget exceeded"}, nil
			}
			reply := replies[len(replies)-1]
			if *count <= len(replies) {
				reply = replies[*count-1]
			}
			return &DispatchResult{ExitCode: 0, Stdout: reply}, nil
		},
	}}
}

// b116Legacy runs a legacy-contract entity whose development step routes the
// given outcomes. The transition lands on the routed target.
func b116Legacy(t *testing.T, entityType, status string, outcomes map[string]string, replies ...string) (*RunResult, *b099Transitioner, int) {
	t.Helper()
	return b116LegacyAction(t, config.ActionSpawnAgent, entityType, status, outcomes, replies...)
}

func b116LegacyAction(t *testing.T, action, entityType, status string, outcomes map[string]string, replies ...string) (*RunResult, *b099Transitioner, int) {
	t.Helper()
	read := b099Step(status, outcomes, "completed")
	transitioner := &b099Transitioner{reads: []b099Read{read}}
	deps := b099Deps(transitioner, b099Actions(map[string]string{status: action}))
	count := 0
	deps.Dispatchers = b116Dispatcher(&count, replies...)
	ctrl, err := NewRunController(deps)
	require.NoError(t, err)
	result, err := ctrl.Run(context.Background(), b099Key, RunOptions{EntityType: entityType, SessionID: "sess-b116", RunID: "run-b116"})
	require.NoError(t, err)
	return result, transitioner, count
}

func TestB116_C1_SelfRoutedHoldPausesWithoutRedispatch(t *testing.T) {
	selfBlocked := map[string]string{"pass": "completed", "blocked": "development"}
	for _, entityType := range []string{"task", "feature", "epic", "change", "tech-debt", "sprint"} {
		for name, reply := range map[string]string{
			"explicit blocked": "RECOMMENDED OUTCOME: blocked",
			"defaulted hold":   "no outcome line",
			"upper case":       "recommended outcome: BLOCKED",
		} {
			t.Run(entityType+"/"+name, func(t *testing.T) {
				result, transitioner, dispatches := b116Legacy(t, entityType, "development", selfBlocked, reply)

				assert.Equal(t, 1, dispatches, "a self-routed hold must not redispatch")
				assert.Equal(t, []string{"development"}, transitioner.targets)
				assert.Equal(t, "blocked", transitioner.options[0].Outcome)
				assert.Equal(t, "paused", result.Outcome, "error: %s", result.Error)
				assert.Equal(t, "development", result.FinalStatus)
			})
		}
	}
}

func TestB116_C3_SharedSelfTargetKeepsFailRetry(t *testing.T) {
	// fail and blocked share the dispatched step as their target: fail retries
	// (existing task behavior) while blocked stops.
	shared := map[string]string{"pass": "completed", "fail": "development", "blocked": "development"}
	t.Run("fail retries then pass completes", func(t *testing.T) {
		read := b099Step("development", shared, "completed")
		transitioner := &b099Transitioner{reads: []b099Read{read}}
		deps := b099Deps(transitioner, b099Actions(map[string]string{"development": config.ActionSpawnAgent}))
		count := 0
		deps.Dispatchers = b116Dispatcher(&count, "RECOMMENDED OUTCOME: fail", "RECOMMENDED OUTCOME: pass")
		ctrl, err := NewRunController(deps)
		require.NoError(t, err)
		result, err := ctrl.Run(context.Background(), b099Key, RunOptions{EntityType: "task", SessionID: "s", RunID: "r"})
		require.NoError(t, err)
		assert.Equal(t, 2, count)
		assert.Equal(t, []string{"development", "completed"}, transitioner.targets)
		assert.Equal(t, "completed", result.Outcome)
	})
	t.Run("blocked stops once", func(t *testing.T) {
		result, transitioner, count := b116Legacy(t, "task", "development", shared, "RECOMMENDED OUTCOME: blocked")
		assert.Equal(t, 1, count)
		assert.Equal(t, []string{"development"}, transitioner.targets)
		assert.Equal(t, "paused", result.Outcome)
	})
}

func TestB116_C4_DistinctBlockedTargetFollowsItsRoute(t *testing.T) {
	outcomes := map[string]string{"pass": "completed", "blocked": "blocked"}
	read := b099Step("development", outcomes, "completed", "blocked")
	transitioner := &b099Transitioner{reads: []b099Read{read, read, b099Status("blocked")}}
	deps := b099Deps(transitioner, b099Actions(map[string]string{"development": config.ActionSpawnAgent, "blocked": config.ActionPause}))
	count := 0
	deps.Dispatchers = b116Dispatcher(&count, "RECOMMENDED OUTCOME: blocked")
	ctrl, err := NewRunController(deps)
	require.NoError(t, err)
	result, err := ctrl.Run(context.Background(), b099Key, RunOptions{EntityType: "task", SessionID: "s", RunID: "r"})
	require.NoError(t, err)
	assert.Equal(t, []string{"blocked"}, transitioner.targets)
	assert.Equal(t, "blocked", result.FinalStatus)
}

// b116Gate is a gate_result_v1 fixture over the shared status map.
type b116Gate struct {
	*e2eGateTransitioner
	releases int
}

func (g *b116Gate) Release(context.Context, string, string, string, string, bool) (bool, error) {
	g.releases++
	return true, nil
}

func b116Envelope(outcome string) string {
	return fmt.Sprintf(`{"kind":"final","recommended_outcome":%q,"evidence":[],`+
		`"gate_result":{"schema_version":1,"summary":"held","no_kickback_reason":"waiting on owner"}}`, outcome)
}

func b116Structured(t *testing.T, _, outcome string, role gateresult.OutcomeRole, replies ...string) (*RunResult, *b116Gate, int) {
	t.Helper()
	return b116StructuredWith(t, nil, outcome, role, replies...)
}

func b116StructuredWith(t *testing.T, rework *b116Rework, outcome string, role gateresult.OutcomeRole, replies ...string) (*RunResult, *b116Gate, int) {
	t.Helper()
	key := "E01-F01-001"
	shared := &e2eGateTransitioner{
		status:         map[string]string{key: "todo"},
		resultContract: "gate_result_v1",
		outcomeRoles:   map[string]gateresult.OutcomeRole{"pass": gateresult.RoleSuccess, outcome: role},
		outcomes:       map[string]string{"pass": "completed", outcome: "todo"},
	}
	gate := &b116Gate{e2eGateTransitioner: shared}
	notes := &fakeNoteWriter{}
	coordinator := gatepersist.NewCoordinator(
		notes, notes, fakeHistoryReader{},
		fakeStatusValidator{valid: map[string]bool{"todo": true, "completed": true}},
		shared, shared, gate, shared,
	)
	if rework != nil {
		coordinator.ReworkRoutes, coordinator.QuestionBlocker, coordinator.RoutedRework = rework, rework, rework
		shared.status["E01-F01-002"] = "in_review"
	}
	count := 0
	ctrl, err := NewRunController(RunControllerDeps{
		Transitioner: shared,
		ActionSvc: &MockActionService{GetStatusActionPopulatedFunc: func(context.Context, string, map[string]string) (*config.PopulatedAction, error) {
			return &config.PopulatedAction{Action: config.ActionSpawnAgent, AgentType: "developer", Provider: "anthropic", Instruction: "do work"}, nil
		}},
		WorkflowSvc: reworkPhaseWorkflowSvc(),
		Dispatchers: b116Dispatcher(&count, replies...),
		GateIngest:  &GateIngestDeps{Coordinator: coordinator},
	})
	require.NoError(t, err)
	result, err := ctrl.Run(context.Background(), key, RunOptions{ProjectRoot: t.TempDir(), RunID: "run-b116-gate", SessionID: "sess-b116", EntityType: "task"})
	require.NoError(t, err)
	return result, gate, count
}

func TestB116_C2_StructuredHoldRolesPauseAndRelease(t *testing.T) {
	for _, role := range []gateresult.OutcomeRole{gateresult.RoleBlocked, gateresult.RoleHold} {
		t.Run(string(role), func(t *testing.T) {
			result, gate, count := b116Structured(t, "", "park", role, b116Envelope("park"))

			assert.Equal(t, 1, count, "a structured self-routed hold must not redispatch")
			assert.Equal(t, "paused", result.Outcome, "error: %s", result.Error)
			assert.Equal(t, "todo", result.FinalStatus)
			assert.Equal(t, 1, gate.releases, "the paused run releases its lease once")
		})
	}
}

func TestB116_C3_StructuredNonHoldRolesKeepRetrying(t *testing.T) {
	pass := `{"kind":"final","recommended_outcome":"pass","evidence":[],"gate_result":{"schema_version":1,"summary":"ok"}}`
	rework := `{"kind":"final","recommended_outcome":"blocked","evidence":[],"gate_result":{"schema_version":1,"summary":"retry"}}`
	t.Run("route_rework spelled blocked", func(t *testing.T) {
		result, gate, count := b116Structured(t, "", "blocked", gateresult.RoleRouteRework, rework, pass)

		assert.Equal(t, 2, count, "a route_rework outcome retries even when spelled blocked")
		assert.Equal(t, "completed", result.Outcome, "error: %s", result.Error)
		assert.Equal(t, "completed", result.FinalStatus)
		assert.Equal(t, 1, gate.releases, "only the final stage releases")
	})
	t.Run("cancelled", func(t *testing.T) {
		cancelled := `{"kind":"final","recommended_outcome":"abandon","evidence":[],"gate_result":{"schema_version":1,"summary":"no","no_kickback_reason":"dropped"}}`
		result, gate, count := b116Structured(t, "", "abandon", gateresult.RoleCancelled, cancelled, pass)

		assert.Equal(t, 2, count)
		assert.Equal(t, "completed", result.Outcome, "error: %s", result.Error)
		assert.Equal(t, 1, gate.releases)
	})
}

var _ = services.TransitionOptions{}

// b116Rework is a routed-rework fixture: it resolves every kickback to the
// "todo" step and records the child operations.
type b116Rework struct{ applied []string }

func (r *b116Rework) ResolveReworkOutcome(models.EntityType, string, string) (string, error) {
	return "todo", nil
}
func (r *b116Rework) Check(context.Context, models.EntityType, string) (*services.QuestionBlock, error) {
	return nil, nil
}
func (r *b116Rework) SupportsReviewReworkTarget(models.EntityType) bool { return true }
func (r *b116Rework) TransitionReviewRework(_ context.Context, _ models.EntityType, key, _, _, _, _ string, _ services.ParentLeaseAuthority) (string, bool, error) {
	r.applied = append(r.applied, key)
	return "in_review", true, nil
}

// TestB116_C2_StructuredHoldPayloadFormsPause proves the stop decision follows
// the admitted role, not which optional payload fields happen to be present.
func TestB116_C2_StructuredHoldPayloadFormsPause(t *testing.T) {
	kick := `"kickbacks":[{"entity_key":"E01-F01-002","target_status":"todo","reason":"redo"}]`
	forms := map[string]string{
		"reason only":     `"no_kickback_reason":"waiting"`,
		"kickback only":   kick,
		"reason+kickback": kick + `,"no_kickback_reason":"waiting"`,
	}
	for _, role := range []gateresult.OutcomeRole{gateresult.RoleBlocked, gateresult.RoleHold} {
		for name, fields := range forms {
			t.Run(string(role)+"/"+name, func(t *testing.T) {
				envelope := fmt.Sprintf(`{"kind":"final","recommended_outcome":"park","evidence":[],`+
					`"gate_result":{"schema_version":1,"summary":"held",%s}}`, fields)
				rework := &b116Rework{}
				result, gate, count := b116StructuredWith(t, rework, "park", role, envelope)

				assert.Equal(t, 1, count, "payload form must not change the stop decision")
				assert.Equal(t, "paused", result.Outcome, "error: %s", result.Error)
				assert.Equal(t, "todo", result.FinalStatus)
				assert.Equal(t, 1, gate.releases)
				if strings.Contains(fields, "kickbacks") {
					assert.Equal(t, []string{"E01-F01-002"}, rework.applied, "kickback applied exactly once")
				} else {
					assert.Empty(t, rework.applied)
				}
			})
		}
	}
}

// TestB116_C1_CheckOrResumeAndStatusVariantsPause covers the second worker
// action and a status spelled differently from the route target.
func TestB116_C1_CheckOrResumeAndStatusVariantsPause(t *testing.T) {
	t.Run("check_or_resume", func(t *testing.T) {
		result, transitioner, count := b116LegacyAction(t, config.ActionCheckOrResume, "task", "development",
			map[string]string{"pass": "completed", "blocked": "development"}, "RECOMMENDED OUTCOME: blocked")
		assert.Equal(t, 1, count)
		assert.Equal(t, []string{"development"}, transitioner.targets)
		assert.Equal(t, "paused", result.Outcome, "error: %s", result.Error)
	})
	t.Run("case variant target", func(t *testing.T) {
		result, _, count := b116Legacy(t, "task", "development",
			map[string]string{"pass": "completed", "blocked": "DEVELOPMENT"}, "RECOMMENDED OUTCOME: blocked")
		assert.Equal(t, 1, count, "a differently cased self-target is still the dispatched step")
		assert.Equal(t, "paused", result.Outcome, "error: %s", result.Error)
	})
}

// TestB116_C3_KickbackReworkSelfRouteKeepsRetrying holds the payload constant
// (one child kickback, no parent reason) and changes only the admitted role:
// kickback_rework must keep its retry semantics, unlike blocked and hold.
func TestB116_C3_KickbackReworkSelfRouteKeepsRetrying(t *testing.T) {
	kick := `{"kind":"final","recommended_outcome":"redo","evidence":[],"gate_result":{"schema_version":1,"summary":"redo",` +
		`"kickbacks":[{"entity_key":"E01-F01-002","target_status":"todo","reason":"redo"}]}}`
	pass := `{"kind":"final","recommended_outcome":"pass","evidence":[],"gate_result":{"schema_version":1,"summary":"ok"}}`
	rework := &b116Rework{}
	result, gate, count := b116StructuredWith(t, rework, "redo", gateresult.RoleKickbackRework, kick, pass)

	assert.Equal(t, 2, count, "kickback_rework self-route redispatches the same step")
	assert.Equal(t, []string{"E01-F01-002"}, rework.applied, "first-result kickback applied once")
	assert.Equal(t, "completed", result.Outcome, "error: %s", result.Error)
	assert.Equal(t, 1, gate.releases, "only the final stage releases")
}

// TestB116_C2_StructuredHoldWithoutReasonOrKickbackFails proves the fourth
// payload form is rejected at admission: no pause, no release.
func TestB116_C2_StructuredHoldWithoutReasonOrKickbackFails(t *testing.T) {
	neither := `{"kind":"final","recommended_outcome":"park","evidence":[],"gate_result":{"schema_version":1,"summary":"held"}}`
	for _, role := range []gateresult.OutcomeRole{gateresult.RoleBlocked, gateresult.RoleHold} {
		t.Run(string(role), func(t *testing.T) {
			result, gate, count := b116Structured(t, "", "park", role, neither)
			assert.Equal(t, 1, count)
			assert.NotEqual(t, "paused", result.Outcome)
			assert.NotEqual(t, "completed", result.Outcome)
			assert.Zero(t, gate.releases, "a rejected result never retires the session")
		})
	}
}

// TestB116_C5_DryRunSelfRouteDoesNotDispatchOrTransition: a dry run simulates
// the stage and never dispatches a worker or transitions, so the new hold stop
// cannot create a loop there.
func TestB116_C5_DryRunSelfRouteDoesNotDispatchOrTransition(t *testing.T) {
	read := b099Step("development", map[string]string{"pass": "completed", "blocked": "development"}, "completed")
	transitioner := &b099Transitioner{reads: []b099Read{read}}
	deps := b099Deps(transitioner, b099Actions(map[string]string{"development": config.ActionSpawnAgent, "completed": config.ActionArchive}))
	count := 0
	deps.Dispatchers = b116Dispatcher(&count, "RECOMMENDED OUTCOME: blocked")
	ctrl, err := NewRunController(deps)
	require.NoError(t, err)
	result, err := ctrl.Run(context.Background(), b099Key, RunOptions{EntityType: "task", DryRun: true, SessionID: "s", RunID: "r"})
	require.NoError(t, err)
	assert.Equal(t, "completed", result.Outcome, result.Error)
	assert.Equal(t, "completed", result.FinalStatus)
	assert.Zero(t, count, "dry run never dispatches")
	assert.Empty(t, transitioner.targets, "dry run never transitions")
}

// TestB116_C5_BugSelfRoutePausesOnAnyOutcome: the existing bug same-status
// pause is preserved, including for a non-hold outcome.
func TestB116_C5_BugSelfRoutePausesOnAnyOutcome(t *testing.T) {
	result, _, count := b116Legacy(t, "bug", "development",
		map[string]string{"pass": "development", "blocked": "development"}, "RECOMMENDED OUTCOME: pass")
	assert.Equal(t, 1, count)
	assert.Equal(t, "paused", result.Outcome)
}
