package runner

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"testing"

	"github.com/jwwelbor/shark-task-manager/internal/config"
	"github.com/jwwelbor/shark-task-manager/internal/gatepersist"
	"github.com/jwwelbor/shark-task-manager/internal/gateresult"
	"github.com/jwwelbor/shark-task-manager/internal/models"
	"github.com/jwwelbor/shark-task-manager/internal/services"
	"github.com/stretchr/testify/require"
)

type b116PayloadRework struct{ keys, outcomes, targets, reasons []string }

func (r *b116PayloadRework) ResolveReworkOutcome(models.EntityType, string, string) (string, error) {
	return "todo", nil
}
func (r *b116PayloadRework) Check(context.Context, models.EntityType, string) (*services.QuestionBlock, error) {
	return nil, nil
}
func (r *b116PayloadRework) SupportsReviewReworkTarget(models.EntityType) bool { return true }
func (r *b116PayloadRework) TransitionReviewRework(_ context.Context, _ models.EntityType, key, outcome, target, reason, _ string, _ services.ParentLeaseAuthority) (string, bool, error) {
	r.keys = append(r.keys, key)
	r.outcomes = append(r.outcomes, outcome)
	r.targets = append(r.targets, target)
	r.reasons = append(r.reasons, reason)
	return "in_review", true, nil
}

type b116IdempotentLease struct {
	calls, releases  int
	outcome, session string
}

func (l *b116IdempotentLease) Release(_ context.Context, _, _, session, outcome string, _ bool) (bool, error) {
	l.calls++
	if l.releases > 0 {
		return false, nil
	}
	l.releases++
	l.outcome = outcome
	l.session = session
	return true, nil
}

func TestB116_C2_HoldPayloadEvidenceAndReplay(t *testing.T) {
	for _, role := range []gateresult.OutcomeRole{gateresult.RoleHold, gateresult.RoleBlocked} {
		for name, fields := range map[string]string{
			"neither":  "",
			"reason":   `"no_kickback_reason":"waiting"`,
			"kickback": `"kickbacks":[{"entity_key":"E01-F01-002","target_status":"todo","reason":"redo"}]`,
			"both":     `"no_kickback_reason":"waiting","kickbacks":[{"entity_key":"E01-F01-002","target_status":"todo","reason":"redo"}]`,
		} {
			t.Run(string(role)+"/"+name, func(t *testing.T) { testB116HoldPayload(t, role, name, fields) })
		}
	}
}

func testB116HoldPayload(t *testing.T, role gateresult.OutcomeRole, name, fields string) {
	t.Helper()
	const key = "E01-F01-001"
	root := t.TempDir()
	suffix := ""
	if fields != "" {
		suffix = "," + fields
	}
	envelope := fmt.Sprintf(`{"kind":"final","recommended_outcome":"park","evidence":[{"kind":"test","pointer":"proof.txt","summary":"proof"}],"gate_result":{"schema_version":1,"summary":"held"%s}}`, suffix)
	base := &e2eGateTransitioner{status: map[string]string{key: "todo", "E01-F01-002": "in_review"}, resultContract: "gate_result_v1", outcomeRoles: map[string]gateresult.OutcomeRole{"park": role}, outcomes: map[string]string{"park": "todo"}}
	store := &b116DistinctTransitioner{e2eGateTransitioner: base}
	// Use the base's self-route status projection, not the distinct-target fixture.
	lease := &b116IdempotentLease{}
	notes := &fakeNoteWriter{}
	rework := &b116PayloadRework{}
	store.beforeTransition = func() {
		if name == "kickback" || name == "both" {
			require.Equal(t, []string{"E01-F01-002"}, rework.keys, "task rework must precede the main transition")
		}
	}
	coordinator := gatepersist.NewCoordinator(notes, fakeNoteReader{}, fakeHistoryReader{}, fakeStatusValidator{valid: map[string]bool{"todo": true}}, store, store, lease, store)
	coordinator.ReworkRoutes, coordinator.QuestionBlocker, coordinator.RoutedRework = rework, rework, rework
	calls := 0
	deps := RunControllerDeps{Transitioner: base, ActionSvc: &MockActionService{GetStatusActionPopulatedFunc: func(context.Context, string, map[string]string) (*config.PopulatedAction, error) {
		return &config.PopulatedAction{Action: config.ActionSpawnAgent, Provider: "anthropic", Instruction: "work"}, nil
	}}, WorkflowSvc: defaultWorkflowSvc(), Dispatchers: map[string]AgentDispatcher{"anthropic": &MockDispatcher{DispatchFunc: func(context.Context, DispatchInput) (*DispatchResult, error) {
		calls++
		require.Equal(t, 1, calls, "hold must not redispatch")
		return &DispatchResult{Stdout: envelope}, nil
	}}}, GateIngest: &GateIngestDeps{Coordinator: coordinator}}
	controller, err := NewRunController(deps)
	require.NoError(t, err)
	result, err := controller.Run(context.Background(), key, RunOptions{ProjectRoot: root, RunID: "b116-payload", SessionID: "lease", EntityType: "task"})
	require.NoError(t, err)
	b116PayloadResult{result: result, calls: calls, root: root, envelope: envelope, role: role, coordinator: coordinator, store: store, lease: lease, notes: notes, rework: rework}.verify(t, name)
}

type b116PayloadResult struct {
	result         *RunResult
	calls          int
	root, envelope string
	role           gateresult.OutcomeRole
	coordinator    *gatepersist.Coordinator
	store          *b116DistinctTransitioner
	lease          *b116IdempotentLease
	notes          *fakeNoteWriter
	rework         *b116PayloadRework
}

func (r b116PayloadResult) verify(t *testing.T, name string) {
	t.Helper()
	const key = "E01-F01-001"
	if name == "neither" {
		r.verifyRejected(t)
		return
	}
	require.Equal(t, "paused", r.result.Outcome, r.result.Error)
	require.Equal(t, "todo", r.result.FinalStatus)
	require.Equal(t, 1, r.calls)
	require.Len(t, r.store.guards, 1)
	require.Equal(t, "park", r.store.guards[0].Outcome)
	require.Equal(t, "lease", r.store.guards[0].SessionID)
	require.Equal(t, 1, r.lease.releases)
	require.Equal(t, "park", r.lease.outcome)
	require.Equal(t, "lease", r.lease.session)
	if name == "reason" {
		require.Empty(t, r.rework.keys)
	} else {
		require.Equal(t, []string{"E01-F01-002"}, r.rework.keys)
		require.Equal(t, []string{"park"}, r.rework.outcomes)
		require.Equal(t, []string{"todo"}, r.rework.targets)
		require.Len(t, r.rework.reasons, 1)
		require.Regexp(t, `^redo \[gatepersist:sub=[0-9a-f]{64}:digest=[0-9a-f]{64}:run=b116-payload-E01-F01-001-g1\]$`, r.rework.reasons[0])
	}
	r.verifySummary(t)
	if name == "kickback" {
		require.Len(t, r.notes.notes, 1)
	} else {
		require.Len(t, r.notes.notes, 2)
		require.Equal(t, "[no_kickback_reason] waiting", r.notes.notes[1].content)
	}
	runID := gateStageRunID("b116-payload", key, 1)
	saved, err := os.ReadFile(filepath.Join(r.root, ".shark", "runs", runID, "result.json"))
	require.NoError(t, err)
	require.Equal(t, r.envelope, string(saved))
	req := GateIngestRequest{EnvelopeBytes: []byte(r.envelope), Coordinator: r.coordinator, ProjectRoot: r.root, RunID: runID, EntityKey: key, EntityType: models.EntityTypeTask, SourceStatus: "todo", Gate: "todo", Session: gatepersist.Session{ID: "lease"}, OutcomeRoles: map[string]gateresult.OutcomeRole{"park": r.role}, Outcomes: map[string]string{"park": "todo"}, RetirementConfirmed: true, RunConcluded: true}
	_, err = IngestGateResult(context.Background(), req)
	require.NoError(t, err)
	require.Len(t, r.store.guards, 1, "replay must not apply the main transition again")
	require.Equal(t, 1, r.lease.releases, "replay must not release twice")
	if name != "reason" {
		require.Len(t, r.rework.keys, 1, "replay must not duplicate kickback")
	}
	if name == "kickback" {
		require.Len(t, r.notes.notes, 1)
	} else {
		require.Len(t, r.notes.notes, 2)
	}
}

func (r b116PayloadResult) verifyRejected(t *testing.T) {
	t.Helper()
	require.NotEqual(t, "paused", r.result.Outcome)
	require.NotEqual(t, "completed", r.result.Outcome)
	require.Equal(t, 1, r.calls)
	require.Empty(t, r.store.guards)
	require.Empty(t, r.notes.notes)
	require.Empty(t, r.rework.keys)
	require.Zero(t, r.lease.releases)
	path := filepath.Join(r.root, ".shark", "runs", gateStageRunID("b116-payload", "E01-F01-001", 1), "result.json")
	require.NoFileExists(t, path)
}

func (r b116PayloadResult) verifySummary(t *testing.T) {
	t.Helper()
	require.Equal(t, "[todo] held", r.notes.notes[0].content)
	require.Contains(t, r.notes.notes[0].metadata, `"role":"`+string(r.role)+`"`)
	require.Contains(t, r.notes.notes[0].metadata, `"outcome_key":"park"`)
	require.Contains(t, r.notes.notes[0].metadata, `"evidence":[{"kind":"test","pointer":"proof.txt","summary":"proof"}]`)
}
