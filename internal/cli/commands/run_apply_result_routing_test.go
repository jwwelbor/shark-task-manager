package commands

import (
	"context"
	"fmt"
	"testing"

	"github.com/stretchr/testify/require"

	cli "github.com/jwwelbor/shark-task-manager/internal/cli"
	"github.com/jwwelbor/shark-task-manager/internal/config"
	"github.com/jwwelbor/shark-task-manager/internal/gatepersist"
	"github.com/jwwelbor/shark-task-manager/internal/gateresult"
	"github.com/jwwelbor/shark-task-manager/internal/models"
	"github.com/jwwelbor/shark-task-manager/internal/services"
	"github.com/jwwelbor/shark-task-manager/internal/workflow"
)

// TestApplyResultIngest_NonTaskEntityTerminalStatusReleasesLease is the
// code-review round-8 regression guard for run_apply_result.go's half of the
// task-level-vs-entity-level IsTerminalStatus gap: runApplyResult (the
// production `shark run --apply-result` command handler) previously wired
// applyResultDeps.WorkflowSvc from the UNSCOPED cli.GetWorkflowService()
// instead of scoping it to the dispatched entity's own type via
// .ForLevel(entityType).
func TestApplyResultIngest_NonTaskEntityTerminalStatusReleasesLease(t *testing.T) {
	entityKey := "TD-001"
	outcomeRoles := map[string]gateresult.OutcomeRole{"pass": gateresult.RoleSuccess}
	outcomes := map[string]string{"pass": "resolved"}

	transition := &fakeParityTransition{status: map[string]string{entityKey: "in_progress"}}
	releaser := &trackingLeaseReleaser{}
	notes := &fakeParityNoteWriter{}
	coordinator := gatepersist.NewCoordinator(notes, notes, fakeParityHistoryReader{}, fakeParityStatusValidator{}, transition, transition, releaser, transition)

	result, err := applyResultIngest(context.Background(), applyResultDeps{
		Transitioner: &fakeParityTransitioner{status: map[string]string{entityKey: "in_progress"}, outcomes: outcomes},
		Coordinator:  coordinator,
		ProjectRoot:  t.TempDir(),
		RunID:        "run-techdebt1234567890abcdef1234567892",
		EntityType:   "tech_debt",
		EntityKey:    entityKey,
		SessionID:    "sess-rider",
		OutcomeRoles: outcomeRoles,
		WorkflowSvc:  workflow.NewService(t.TempDir()).ForLevel("tech_debt"),
	}, []byte(parityEnvelope))
	if err != nil {
		t.Fatalf("expected ingestion to succeed: %v", err)
	}
	if result.ToStatus != "resolved" {
		t.Fatalf("expected ToStatus=resolved, got %q", result.ToStatus)
	}
	if !releaser.released {
		t.Fatal("expected --apply-result to release the lease once the tech_debt-scoped terminal status (resolved) is reached, but it was not — WorkflowSvc must be scoped via .ForLevel(entityType), not the unscoped task-level default")
	}
}

// TestResolveApplyResultWorkflowService_ScopesToEntityLevel closes the
// code-review round-9 Finding 2 gap by calling resolveApplyResultWorkflowService
// directly.
func TestResolveApplyResultWorkflowService_ScopesToEntityLevel(t *testing.T) {
	defer cli.ResetWorkflowService()

	techDebtSvc := resolveApplyResultWorkflowService("tech_debt")
	if !techDebtSvc.IsTerminalStatus("resolved") {
		t.Fatal("expected resolveApplyResultWorkflowService(\"tech_debt\").IsTerminalStatus(\"resolved\") to be true — tech-debt's own workflow marks resolved terminal: true")
	}

	taskSvc := resolveApplyResultWorkflowService("task")
	if taskSvc.IsTerminalStatus("resolved") {
		t.Fatal("expected resolveApplyResultWorkflowService(\"task\").IsTerminalStatus(\"resolved\") to be false — task's workflow has no \"resolved\" status at all; a true result here means .ForLevel(entityType) scoping regressed to an unscoped/shared resolver")
	}
}

// The configured default bug routes must survive the same dispatch metadata and
// structured ingestion used by the parent, with the lease retained for rework.
func TestBugReworkOutcomesUseDispatchedRoutesAndKeepParentLease(t *testing.T) {
	cases := []struct{ stage, outcome, target string }{
		{"development", "needs_research", "research"},
		{"code_review", "needs_research", "research"},
		{"code_review", "fail", "development"},
		{"qa", "needs_research", "research"},
		{"qa", "fail", "development"},
		{"qa", "review_code", "code_review"},
	}
	for _, tc := range cases {
		t.Run(tc.stage+"/"+tc.outcome, func(t *testing.T) {
			key := "B001"
			wf := workflow.NewServiceFromMultiLevel(&config.MultiLevelWorkflow{Bug: config.DefaultBugWorkflow()}).ForLevel(workflow.LevelBug)
			entitySvc := services.NewEntityService(wf).ForLevel(workflow.LevelBug)
			bug := &models.Bug{BaseEntity: models.BaseEntity{ID: 1, Key: key}, Status: models.BugStatus(tc.stage)}
			info := entitySvc.GetNextStatusForEntity(models.EntityTypeBug, key, bug, nil)
			if info.ResultContract != "gate_result_v1" || info.Outcomes[tc.outcome] != tc.target || info.OutcomeRoles[tc.outcome] != gateresult.RoleRouteRework {
				require.FailNowf(t, "assertion failed", "unexpected dispatch contract: %+v", info)
			}
			transition := &fakeParityTransition{status: map[string]string{key: tc.stage}}
			lease := &trackingLeaseReleaser{}
			notes := &fakeParityNoteWriter{}
			coord := gatepersist.NewCoordinator(notes, notes, fakeParityHistoryReader{}, fakeParityStatusValidator{}, transition, transition, lease, transition)
			envelope := []byte(fmt.Sprintf(`{"kind":"final","recommended_outcome":%q,"evidence":[],"gate_result":{"schema_version":1,"summary":"rework required"}}`, tc.outcome))
			res, err := applyResultIngest(context.Background(), applyResultDeps{
				Transitioner: &fakeParityTransitioner{status: map[string]string{key: tc.stage}, outcomes: info.Outcomes, resultContract: info.ResultContract, outcomeRoles: info.OutcomeRoles},
				Coordinator:  coord, ProjectRoot: t.TempDir(), RunID: "cc044-" + tc.stage + "-" + tc.outcome,
				EntityType: "bug", EntityKey: key, SessionID: "parent-session", WorkflowSvc: fakeTerminalStatusChecker{},
			}, envelope)
			if err != nil || res.ToStatus != tc.target || lease.released {
				require.FailNowf(t, "assertion failed", "result=%+v err=%v lease released=%v", res, err, lease.released)
			}
		})
	}
}
