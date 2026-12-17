package runner

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/jwwelbor/shark-task-manager/internal/config"
	"github.com/jwwelbor/shark-task-manager/internal/gatepersist"
	"github.com/jwwelbor/shark-task-manager/internal/gateresult"
	"github.com/jwwelbor/shark-task-manager/internal/models"
	"github.com/jwwelbor/shark-task-manager/internal/repository"
	claimrepo "github.com/jwwelbor/shark-task-manager/internal/repository/claim"
	"github.com/jwwelbor/shark-task-manager/internal/services"
	"github.com/jwwelbor/shark-task-manager/internal/sharkdata"
	"github.com/jwwelbor/shark-task-manager/internal/test"
	"github.com/jwwelbor/shark-task-manager/internal/workflow"
	"github.com/stretchr/testify/require"
)

type severityRoundtripRig struct {
	root      string
	coord     *gatepersist.Coordinator
	evaluator ReworkStopEvaluator
	claimSvc  *services.ClaimService
	bugRepo   *repository.BugRepository
	bugID     int64
	bugKey    string
	sessionID string
}

func newSeverityRoundtripRig(t *testing.T) *severityRoundtripRig {
	t.Helper()
	root := stopWorkflowRoot(t, "    rework_limit: 5\n")
	wf := workflow.NewService(root)
	rawDB := test.NewIsolatedTestDB(t)
	rawDB.SetMaxOpenConns(1)
	db := repository.NewDB(rawDB)
	return wireSeverityRoundtripRig(t, root, db, wf)
}

func wireSeverityRoundtripRig(t *testing.T, root string, db *repository.DB, wf *workflow.Service) *severityRoundtripRig {
	t.Helper()
	ctx := context.Background()
	bugRepo, noteRepo := repository.NewBugRepository(db), repository.NewEntityNoteRepository(db)
	historyRepo, claimRepo := repository.NewEntityHistoryRepository(db), claimrepo.NewRepository(db)

	registry := services.NewEntityRegistry()
	registry.Register(models.EntityTypeBug, services.NewBugRepositoryAdapter(bugRepo))
	entitySvc := services.NewEntityService(wf)
	entitySvc.SetHistoryRepo(historyRepo)
	entitySvc.SetNoteRepo(noteRepo)

	noteSvc, err := services.NewNoteService(noteRepo, registry)
	require.NoError(t, err)
	ttl := 5 * time.Minute
	claimSvc := services.NewClaimService(claimRepo, &ttl)
	bugSvc := services.NewBugService(bugRepo, entitySvc, services.NewBugRepositoryAdapter(bugRepo), nil, nil, nil, root, nil)

	bug := &models.Bug{BaseEntity: models.BaseEntity{Key: "B001", Title: "Severity roundtrip bug"}, Status: "review", Severity: models.BugSeverityHigh}
	require.NoError(t, bugRepo.Create(ctx, bug))
	claim, err := claimSvc.Claim(ctx, services.ClaimInput{EntityType: "bug", EntityKey: "B001", ClaimedBy: "reviewer", SessionID: "sess-sev"})
	require.NoError(t, err)

	coord := buildSeverityRoundtripCoordinator(db, wf, registry, entitySvc, noteSvc, historyRepo, claimSvc, bugSvc)
	return &severityRoundtripRig{
		root: root, coord: coord, claimSvc: claimSvc, bugRepo: bugRepo, bugID: bug.ID, bugKey: bug.Key, sessionID: claim.SessionID,
		evaluator: ReworkStopEvaluator{History: GateResultHistoryReader{Notes: noteSvc}, Workflow: wf, ProjectRoot: root},
	}
}

func buildSeverityRoundtripCoordinator(
	db *repository.DB, wf *workflow.Service, registry *services.EntityRegistry, entitySvc *services.EntityService,
	noteSvc *services.NoteService, historyRepo *repository.EntityHistoryRepository, claimSvc *services.ClaimService, bugSvc *services.BugService,
) *gatepersist.Coordinator {
	trans := gatepersist.NewEntityServiceTransitioner(entitySvc, registry, wf)
	trans.SetTypedTransitioners(func(et models.EntityType) gatepersist.StatusTransitioner {
		if et == models.EntityTypeBug {
			return bugSvc
		}
		return nil
	})
	val := gatepersist.NewWorkflowStatusValidator(wf)
	coord := gatepersist.NewCoordinator(noteSvc, noteSvc, services.NewEntityHistoryService(historyRepo, registry), val, trans, trans, claimSvc, trans)
	coord.DB = db.DB
	coord.ReworkRoutes, coord.RoutedRework, coord.ClaimVerifier = val, trans, claimSvc
	return coord
}

func persistSeverityRound(t *testing.T, rig *severityRoundtripRig, runID string, findings []gateresult.Finding) {
	t.Helper()
	ctx := context.Background()
	require.NoError(t, os.WriteFile(filepath.Join(rig.root, ".git-keep-marker"), []byte(runID), 0o600))
	config.ClearWorkflowCache()
	gateRes := &gateresult.GateResult{
		SchemaVersion: gateresult.SchemaVersion1,
		Summary:       "review failed with mixed severities",
		Findings:      findings,
	}
	envJSON, err := json.Marshal(map[string]any{"kind": "final", "recommended_outcome": "fail", "gate_result": gateRes})
	require.NoError(t, err)
	_, err = rig.coord.Persist(ctx, gatepersist.Request{
		RunID: runID, EntityKey: rig.bugKey, EntityType: models.EntityTypeBug,
		SourceStatus: "review", Gate: "review", TargetStatus: "fixing",
		Session:      gatepersist.Session{ID: rig.sessionID, Agent: "reviewer"},
		EnvelopeJSON: envJSON, Result: gateRes, Role: gateresult.RoleRouteRework, OutcomeKey: "fail",
		EvidenceRoot: rig.root, RetirementConfirmed: true,
	})
	require.NoError(t, err)
}

func TestBlk1_SeverityRoundtripThroughGatepersistAndReworkEvaluator(t *testing.T) {
	ctx := context.Background()
	rig := newSeverityRoundtripRig(t)

	round1 := []gateresult.Finding{
		{Severity: "CRITICAL", ClassKey: "c1", ClassStatement: "crit", Fingerprint: "fp-crit-upper", Disposition: gateresult.DispositionOpen},
		{Severity: "HIGH", ClassKey: "c2", ClassStatement: "high", Fingerprint: "fp-high-upper", Disposition: gateresult.DispositionOpen},
		{Severity: "critical", ClassKey: "c3", ClassStatement: "crit2", Fingerprint: "fp-crit-lower", Disposition: gateresult.DispositionOpen},
		{Severity: "high", ClassKey: "c4", ClassStatement: "high2", Fingerprint: "fp-high-lower", Disposition: gateresult.DispositionOpen},
		{Severity: "major", ClassKey: "c5", ClassStatement: "major", Fingerprint: "fp-major", Disposition: gateresult.DispositionOpen},
		{Severity: "blocker", ClassKey: "c6", ClassStatement: "blocker", Fingerprint: "fp-blocker", Disposition: gateresult.DispositionOpen},
		{Severity: "non-blocker", ClassKey: "n1", ClassStatement: "nb", Fingerprint: "fp-nb", Disposition: gateresult.DispositionOpen},
		{Severity: "medium", ClassKey: "n2", ClassStatement: "med", Fingerprint: "fp-med", Disposition: gateresult.DispositionOpen},
		{Severity: "low", ClassKey: "n3", ClassStatement: "low", Fingerprint: "fp-low", Disposition: gateresult.DispositionOpen},
	}
	persistSeverityRound(t, rig, "run-sev-1", round1)

	stop1, err := rig.evaluator.Evaluate(ctx, models.EntityTypeBug, rig.bugKey)
	require.NoError(t, err)
	require.False(t, stop1.ShouldPause, "round 1 with blocking severities must not pause as no_progress: %+v", stop1)
	require.ElementsMatch(t, []string{"fp-crit-upper", "fp-high-upper", "fp-crit-lower", "fp-high-lower", "fp-major", "fp-blocker"}, stop1.CurrentBlockers)

	require.NoError(t, rig.bugRepo.UpdateStatus(ctx, rig.bugID, "review"))
	round2 := []gateresult.Finding{
		{Severity: "blocker", ClassKey: "c6", ClassStatement: "blocker", Fingerprint: "fp-blocker", Disposition: gateresult.DispositionOpen},
		{Severity: "medium", ClassKey: "n2", ClassStatement: "med", Fingerprint: "fp-med", Disposition: gateresult.DispositionOpen},
	}
	persistSeverityRound(t, rig, "run-sev-2", round2)

	stop2, err := rig.evaluator.Evaluate(ctx, models.EntityTypeBug, rig.bugKey)
	require.NoError(t, err)
	require.False(t, stop2.ShouldPause, "strict shrink from 6 blockers to 1 must continue: %+v", stop2)
	require.Equal(t, []string{"fp-blocker"}, stop2.CurrentBlockers)
	require.Len(t, stop2.PriorBlockers, 6)
}

func TestBlk1_NonBlockingOnlyRoundTriggersNoProgressAndMatchesDirective(t *testing.T) {
	ctx := context.Background()
	rig := newSeverityRoundtripRig(t)

	persistSeverityRound(t, rig, "run-nonblock-1", []gateresult.Finding{
		{Severity: "non-blocker", ClassKey: "n1", ClassStatement: "nb", Fingerprint: "fp-nb", Disposition: gateresult.DispositionOpen},
		{Severity: "medium", ClassKey: "n2", ClassStatement: "med", Fingerprint: "fp-med", Disposition: gateresult.DispositionOpen},
		{Severity: "low", ClassKey: "n3", ClassStatement: "low", Fingerprint: "fp-low", Disposition: gateresult.DispositionOpen},
	})
	stop, err := rig.evaluator.Evaluate(ctx, models.EntityTypeBug, rig.bugKey)
	require.NoError(t, err)
	require.True(t, stop.ShouldPause)
	require.Equal(t, PauseReasonNoProgress, stop.Reason)
	require.Empty(t, stop.CurrentBlockers)

	directive, err := sharkdata.ReadEmbedded("prompts/_partials/_gate_result_directive.md")
	require.NoError(t, err)
	sevLine := ""
	for _, line := range strings.Split(string(directive), "\n") {
		if strings.Contains(line, "| `findings[]` | `severity` |") {
			sevLine = line
			break
		}
	}
	require.NotEmpty(t, sevLine, "_gate_result_directive.md must document findings[].severity")
	blockingPart, nonBlockingPart, ok := strings.Cut(sevLine, "non-blocking:")
	require.True(t, ok, "severity row must split blocking and non-blocking lists: %q", sevLine)
	_, blockingPart, ok = strings.Cut(blockingPart, "blocking:")
	require.True(t, ok, "severity row must include blocking list: %q", sevLine)
	re := regexp.MustCompile("`([^`]+)`")
	for _, match := range re.FindAllStringSubmatch(blockingPart, -1) {
		require.True(t, gateresult.IsBlockingSeverity(match[1]), "directive blocking token %q must be blocking", match[1])
	}
	for _, match := range re.FindAllStringSubmatch(nonBlockingPart, -1) {
		require.False(t, gateresult.IsBlockingSeverity(match[1]), "directive non-blocking token %q must be non-blocking", match[1])
	}
}
