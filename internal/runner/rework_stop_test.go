package runner

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/jwwelbor/shark-task-manager/internal/config"
	"github.com/jwwelbor/shark-task-manager/internal/models"
	"github.com/jwwelbor/shark-task-manager/internal/testcapture"
	"github.com/jwwelbor/shark-task-manager/internal/workflow"
)

func evaluateStop(t *testing.T, root string, notes windowNotes) (ReworkStop, error) {
	t.Helper()
	evaluator := ReworkStopEvaluator{History: GateResultHistoryReader{Notes: notes}, Workflow: workflow.NewService(t.TempDir()), ProjectRoot: root}
	return evaluator.Evaluate(context.Background(), models.EntityTypeBug, "B001")
}

// TestTC006PreflightContinuesWithoutReworkEvidence pins REQ-NF-002: an entity
// with no GateResult, or whose latest result is not a rework, dispatches as
// before; a valid resume marker followed by nothing is a fresh window.
func TestTC006PreflightContinuesWithoutReworkEvidence(t *testing.T) {
	root := t.TempDir()
	for name, notes := range map[string]windowNotes{
		"no gate notes":                {},
		"latest result is success":     append(gateNotes(1, "route_rework", "a"), gateNotes(2, "success")...),
		"resume marker after a rework": append(gateNotes(3, "route_rework", "a"), resumeNote(40, 39, "B001")),
	} {
		t.Run("TC-006 "+name, func(t *testing.T) {
			got, err := evaluateStop(t, root, notes)
			if err != nil || got.ShouldPause {
				t.Fatalf("want continue, got %+v err=%v", got, err)
			}
		})
	}
}

// stopWorkflowRoot is a project whose bug review gate fails back to fixing as
// a route_rework, with the given review-step rework_limit line.
func stopWorkflowRoot(t *testing.T, limit string) string {
	t.Helper()
	root := t.TempDir()
	yaml := `version: "1.0"
start: fixing
steps:
  fixing:
    phase: development
    action: spawn_agent
    agent: developer
    outcomes: {pass: review, fail: fixing, blocked: on_hold}
  review:
    phase: review
    action: spawn_agent
    agent: developer
    result_contract: gate_result_v1
` + limit + `    outcomes: {pass: completed, fail: fixing, blocked: on_hold}
    outcome_roles: {pass: success, fail: route_rework, blocked: blocked}
  on_hold:
    phase: paused
    parking: true
  completed:
    phase: done
    terminal: true
`
	if err := os.MkdirAll(filepath.Join(root, "workflow"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "workflow", "bug.yaml"), []byte(yaml), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, ".sharkconfig.json"), []byte(`{"workflow_config": "workflow"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	config.ClearWorkflowCache()
	t.Cleanup(config.ClearWorkflowCache)
	return root
}

// failNotes returns a review gate summary whose fail outcome routes rework
// together with its persisted review-finding notes.
func failNotes(id int64, blockers ...string) []*models.EntityNote {
	notes := gateNotes(id, "route_rework", blockers...)
	metadata := strings.Replace(*notes[0].Metadata, `"gate":"review"`, `"gate":"review","outcome_key":"fail"`, 1)
	notes[0].Metadata = &metadata
	return notes
}

func joinNotes(groups ...[]*models.EntityNote) windowNotes {
	var out windowNotes
	for _, g := range groups {
		out = append(out, g...)
	}
	return out
}

func evaluateConfigured(t *testing.T, root string, notes windowNotes) (ReworkStop, error) {
	t.Helper()
	evaluator := ReworkStopEvaluator{History: GateResultHistoryReader{Notes: notes}, Workflow: workflow.NewService(root), ProjectRoot: root}
	return evaluator.Evaluate(context.Background(), models.EntityTypeBug, "B001")
}

// TestTC006EvaluatorClassifiesRecurringVersusNoProgress pins the spec reason
// table: a cleared identity that returns is recurring_blocker; unchanged,
// growing and empty-on-failure sets are no_progress; a strict shrink continues.
func TestTC006EvaluatorClassifiesRecurringVersusNoProgress(t *testing.T) {
	root := stopWorkflowRoot(t, "")
	cases := []struct {
		name   string
		notes  windowNotes
		reason string
	}{
		{"cleared identity returns", joinNotes(failNotes(1, "a", "b"), failNotes(2, "a"), failNotes(3, "a", "b")), PauseReasonRecurringBlocker},
		{"cleared identity returns inside a shrink", joinNotes(failNotes(11, "a", "b", "c"), failNotes(12, "a"), failNotes(13, "a", "b", "d")), PauseReasonRecurringBlocker},
		{"unchanged set", joinNotes(failNotes(21, "a"), failNotes(22, "a")), PauseReasonNoProgress},
		{"growing set with a new identity", joinNotes(failNotes(31, "a"), failNotes(32, "a", "b")), PauseReasonNoProgress},
		{"empty set on failure", joinNotes(failNotes(41, "a"), failNotes(42)), PauseReasonNoProgress},
		{"strict shrink", joinNotes(failNotes(51, "a", "b"), failNotes(52, "a")), ""},
	}
	for _, tc := range cases {
		t.Run("TC-006 "+tc.name, func(t *testing.T) {
			got, err := evaluateConfigured(t, root, tc.notes)
			if err != nil {
				t.Fatal(err)
			}
			if got.ShouldPause != (tc.reason != "") || got.Reason != tc.reason || got.Gate != "review" || got.Status != "fixing" {
				t.Fatalf("decision = %+v, want reason %q at review->fixing", got, tc.reason)
			}
		})
	}
}

// TestTC006PreflightFailsClosedOnUnknownEvidence pins the unknown_evidence
// row: unreadable or malformed evidence and invalid config are a structured
// pause with a bounded diagnostic, never a continue and never a bare error.
func TestTC006PreflightFailsClosedOnUnknownEvidence(t *testing.T) {
	root := stopWorkflowRoot(t, "")
	cases := map[string]struct {
		root        string
		notes       windowNotes
		sourceError string
	}{
		"rework outcome not configured": {root, gateNotes(1, "route_rework", "a"), `outcome "fail" of gate review is not configured`},
		"malformed summary metadata":    {root, windowNotes{windowNote(2, models.NoteType("review"), `{"record_kind":"gate_summary","token":"SECRET-MARKER-123"`)}, "decode persisted blocker metadata"},
		"summary without gate":          {root, windowNotes{windowNote(3, models.NoteType("review"), `{"record_kind":"gate_summary","run_id":"r","role":"route_rework"}`)}, "no run identity, gate or role"},
		"malformed finding metadata":    {root, append(failNotes(5, "a"), windowNote(59, models.NoteType("review-finding"), `{"record_kind":"finding","token":"SECRET-MARKER-456"`)), "decode persisted blocker metadata"},
		"finding missing run_id":        {root, append(failNotes(6, "a"), windowNote(69, models.NoteType("review-finding"), `{"record_kind":"finding","severity":"blocker","disposition":"open","fingerprint":"x"}`)), "no run identity, severity or disposition"},
		"open blocker finding lacks id": {root, append(failNotes(7, "a"), windowNote(79, models.NoteType("review-finding"), `{"record_kind":"finding","run_id":"window-run-7","severity":"blocker","disposition":"open"}`)), "no stable blocker identity"},
		"invalid rework_limit":          {stopWorkflowRoot(t, "    rework_limit: 0\n"), nil, "rework_limit must be a positive integer"},
	}
	for name, tc := range cases {
		t.Run("TC-006 "+name, func(t *testing.T) {
			notes := tc.notes
			if notes == nil {
				notes = joinNotes(failNotes(8, "a", "b"), failNotes(9, "a"))
			}
			assertUnknownEvidence(t, tc.root, notes, tc.sourceError)
		})
	}
}

// TestTD264_EvaluatorUsesEntityNotesWithoutRunsDirAndExcludesNonBlockers
// proves that ReworkStopEvaluator reads persisted review-finding notes even
// when .shark/runs/ does not exist, and excludes non-blocker findings so a
// round fixing a blocker while introducing a new non-blocker continues.
func TestTD264_EvaluatorUsesEntityNotesWithoutRunsDirAndExcludesNonBlockers(t *testing.T) {
	root := stopWorkflowRoot(t, "")
	// Ensure .shark/runs does not exist on disk.
	if _, err := os.Stat(filepath.Join(root, ".shark", "runs")); !os.IsNotExist(err) {
		t.Fatalf(".shark/runs must not exist for this test")
	}
	notes := joinNotes(
		failNotes(1, "blocker-1", "blocker-2"),
		[]*models.EntityNote{windowNote(19, models.NoteType("review-finding"), `{"record_kind":"finding","gate":"review","run_id":"window-run-1","severity":"non-blocker","class_key":"nb-old","fingerprint":"nb-old","disposition":"open"}`)},
		failNotes(2, "blocker-1"),
		[]*models.EntityNote{windowNote(29, models.NoteType("review-finding"), `{"record_kind":"finding","gate":"review","run_id":"window-run-2","severity":"non-blocker","class_key":"nb-new","fingerprint":"nb-new","disposition":"open"}`)},
	)
	got, err := evaluateConfigured(t, root, notes)
	if err != nil {
		t.Fatal(err)
	}
	if got.ShouldPause {
		t.Fatalf("eliminated blocker-2 with new non-blocker must register progress, got %+v", got)
	}
	if len(got.CurrentBlockers) != 1 || got.CurrentBlockers[0] != "blocker-1" {
		t.Fatalf("CurrentBlockers = %v, want [blocker-1]", got.CurrentBlockers)
	}
}

// TestTD276_PlanningGateReworkLimitCappedAtThree verifies that an is_planning
// gate caps rework_limit at 3 even when workflow or step sets a higher limit.
func TestTD276_PlanningGateReworkLimitCappedAtThree(t *testing.T) {
	root := t.TempDir()
	yaml := `version: "1.0"
rework_limit: 5
start: task_generation
steps:
  task_generation:
    phase: decomposition
    is_planning: true
    action: spawn_agent
    agent: developer
    outcomes: {pass: task_review, fail: task_generation, blocked: on_hold}
  task_review:
    phase: review
    is_planning: true
    rework_limit: 6
    action: spawn_agent
    agent: developer
    result_contract: gate_result_v1
    outcomes: {pass: completed, fail: task_generation, blocked: on_hold}
    outcome_roles: {pass: success, fail: route_rework, blocked: blocked}
  on_hold:
    phase: paused
    parking: true
  completed:
    phase: done
    terminal: true
`
	if err := os.MkdirAll(filepath.Join(root, "workflow"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "workflow", "feature.yaml"), []byte(yaml), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, ".sharkconfig.json"), []byte(`{"workflow_config": "workflow"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	config.ClearWorkflowCache()
	t.Cleanup(config.ClearWorkflowCache)

	svc := workflow.NewService(root)
	limit, err := resolveReworkLimit(svc, "feature", "task_review")
	if err != nil {
		t.Fatal(err)
	}
	if limit != 3 {
		t.Fatalf("resolveReworkLimit(feature, task_review) = %d, want 3", limit)
	}
}

func TestNB19_PlanningGateReworkStopEvaluateBoundary(t *testing.T) {
	root := t.TempDir()
	yaml := "version: \"1.0\"\nstart: task_generation\nsteps:\n" +
		"  task_generation:\n    phase: decomposition\n    is_planning: true\n    action: spawn_agent\n    agent: developer\n    outcomes: {pass: task_review, fail: task_generation, blocked: on_hold}\n" +
		"  task_review:\n    phase: review\n    is_planning: true\n    rework_limit: 6\n    action: spawn_agent\n    agent: developer\n    result_contract: gate_result_v1\n    outcomes: {pass: completed, fail: task_generation, blocked: on_hold}\n    outcome_roles: {pass: success, fail: route_rework, blocked: blocked}\n" +
		"  on_hold:\n    phase: paused\n    parking: true\n  completed:\n    phase: done\n    terminal: true\n"
	if err := os.MkdirAll(filepath.Join(root, "workflow"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "workflow", "feature.yaml"), []byte(yaml), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, ".sharkconfig.json"), []byte(`{"workflow_config": "workflow"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	config.ClearWorkflowCache()
	t.Cleanup(config.ClearWorkflowCache)
	svc := workflow.NewService(root)

	eval := ReworkStopEvaluator{Workflow: svc}
	assertPlanningGateStop(t, eval, 2, false, "", 2, 3)
	assertPlanningGateStop(t, eval, 3, false, "", 3, 3)
	assertPlanningGateStop(t, eval, 4, true, PauseReasonReworkLimit, 4, 3)
}

func assertPlanningGateStop(t *testing.T, eval ReworkStopEvaluator, rounds int, wantPause bool, wantReason string, wantCount, wantLimit int) {
	t.Helper()
	eval.History = GateResultHistoryReader{Notes: planningGateReworkNotes(rounds)}
	got, err := eval.Evaluate(context.Background(), models.EntityTypeFeature, "E01-F01")
	if err != nil {
		t.Fatalf("%d trailing reworks: unexpected err: %v", rounds, err)
	}
	if got.ShouldPause != wantPause || got.Reason != wantReason || got.ReworkCount != wantCount || got.ReworkLimit != wantLimit {
		t.Fatalf("%d trailing reworks: got %+v, want pause=%v reason=%q count=%d limit=%d", rounds, got, wantPause, wantReason, wantCount, wantLimit)
	}
}

func planningGateReworkNotes(rounds int) windowNotes {
	blockers := []string{"b1", "b2", "b3", "b4"}
	var notes windowNotes
	for i := 0; i < rounds; i++ {
		id := int64(i + 1)
		runID := fmt.Sprintf("plan-run-%d", id)
		notes = append(notes, windowNote(id*10, models.NoteType("review"), fmt.Sprintf(`{"record_kind":"gate_summary","gate":"task_review","outcome_key":"fail","run_id":%q,"role":"route_rework"}`, runID)))
		for j := 0; j < len(blockers)-i; j++ {
			b := blockers[j]
			notes = append(notes, windowNote(id*10+int64(j+1), models.NoteType("review-finding"),
				fmt.Sprintf(`{"record_kind":"finding","gate":"task_review","run_id":%q,"severity":"blocker","class_key":%q,"fingerprint":%q,"disposition":"open"}`, runID, b, b)))
		}
	}
	return notes
}

// assertUnknownEvidence requires a bounded unknown_evidence pause and verifies
// that logs retain only the fixed classification, never source error text.
func assertUnknownEvidence(t *testing.T, root string, notes windowNotes, sourceError string) {
	t.Helper()
	var logs bytes.Buffer
	defer testcapture.SaveLoggerState()()
	slog.SetDefault(slog.New(slog.NewTextHandler(&logs, nil)))
	got, err := evaluateConfigured(t, root, notes)
	if err != nil || !got.ShouldPause || got.Reason != PauseReasonUnknownEvidence {
		t.Fatalf("want unknown_evidence pause, got %+v err=%v", got, err)
	}
	assertSafeEvidenceLog(t, got, logs.String(), root, sourceError)
}

func assertSafeEvidenceLog(t *testing.T, got ReworkStop, logText, root, sourceError string) {
	t.Helper()
	if got.Diagnostic == "" || len(got.Diagnostic) > maxDiagnosticLength {
		t.Fatalf("diagnostic %q must be present and bounded by %d", got.Diagnostic, maxDiagnosticLength)
	}
	if strings.Contains(fmt.Sprintf("%+v", got), "SECRET-MARKER") || strings.Contains(got.Diagnostic, root) {
		t.Fatalf("decision leaks source material: %+v", got)
	}
	if !strings.Contains(logText, got.Diagnostic) || strings.Contains(logText, sourceError) {
		t.Fatalf("safe log must retain the fixed diagnostic but not source error %q, got %q", sourceError, logText)
	}
	if strings.Contains(logText, "SECRET-MARKER") || strings.Contains(logText, root) {
		t.Fatalf("safe log leaks input-derived data: %q", logText)
	}
}

// TestTC006EvaluatorReturnsCancellationAsError keeps a cancelled command an
// error rather than an evidence verdict.
func TestTC006EvaluatorReturnsCancellationAsError(t *testing.T) {
	root := stopWorkflowRoot(t, "")
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	evaluator := ReworkStopEvaluator{History: GateResultHistoryReader{Notes: cancelledNotes{}}, Workflow: workflow.NewService(root), ProjectRoot: root}
	if _, err := evaluator.Evaluate(ctx, models.EntityTypeBug, "B001"); !errors.Is(err, context.Canceled) {
		t.Fatalf("err = %v, want context.Canceled", err)
	}
}

type cancelledNotes struct{}

func (cancelledNotes) ListNotes(ctx context.Context, _ models.EntityType, _ string, _ []string) ([]*models.EntityNote, error) {
	return nil, ctx.Err()
}

// TestTC006DecisionBoundsBlockerIdentities pins REQ-NF-004's count bound and
// stable ordering of reported identities.
func TestTC006DecisionBoundsBlockerIdentities(t *testing.T) {
	set := map[string]struct{}{}
	for _, id := range []string{"z", "a", "m"} {
		set[id] = struct{}{}
	}
	if got := boundedBlockers(set); strings.Join(got, ",") != "a,m,z" {
		t.Fatalf("identities = %v, want sorted", got)
	}
	for i := 0; i < 2*maxReportedBlockers; i++ {
		set[strings.Repeat("b", i+2)] = struct{}{}
	}
	if got := boundedBlockers(set); len(got) != maxReportedBlockers {
		t.Fatalf("reported %d identities, want cap %d", len(got), maxReportedBlockers)
	}
}

type failingGateReworkWindow struct{ err error }

func (w failingGateReworkWindow) ReadGateReworkWindow(context.Context, models.EntityType, string, string) ([]GateReworkEntry, error) {
	return nil, w.err
}

// TestTC006LiveRunPausesOnUnknownEvidence pins that the decision a live run
// takes after an applied rework is the same unknown_evidence pause as the
// preflight, not a stage failure carrying the source error.
func TestTC006LiveRunPausesOnUnknownEvidence(t *testing.T) {
	shrink := fixedGateReworkWindow{
		{Role: "route_rework", Blockers: map[string]struct{}{"a": {}, "b": {}}},
		{Role: "route_rework", Blockers: map[string]struct{}{"a": {}}},
	}
	cases := map[string]struct {
		history GateReworkWindowReader
		limit   string
	}{
		"unreadable blocker history":         {failingGateReworkWindow{errors.New("result sidecar is missing")}, ""},
		"applied result missing from window": {fixedGateReworkWindow{}, ""},
		"invalid rework_limit":               {shrink, "    rework_limit: 0\n"},
	}
	for name, tc := range cases {
		t.Run("TC-006 "+name, func(t *testing.T) {
			guard := &reworkGuard{}
			controller := &RunController{gateIngest: &GateIngestDeps{ReworkHistory: tc.history}, workflowSvc: workflow.NewService(stopWorkflowRoot(t, tc.limit))}
			controller.gateWindowDecision(context.Background(), guard, GateIngestRequest{
				ProjectRoot: "/project", EntityType: models.EntityTypeBug, EntityKey: "B001", Gate: "review",
			})
			if guard.failure != nil || guard.pause != PauseReasonUnknownEvidence || guard.stop == nil {
				t.Fatalf("want unknown_evidence pause, guard=%+v", guard)
			}
			if guard.stop.Diagnostic == "" || len(guard.stop.Diagnostic) > maxDiagnosticLength || guard.stop.Gate != "review" {
				t.Fatalf("decision = %+v, want bounded diagnostic at review", *guard.stop)
			}
		})
	}
}
