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
	"github.com/jwwelbor/shark-task-manager/internal/gaterun"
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
		"latest result is success":     {gateNote(t, root, 1, "route_rework", "a"), gateNote(t, root, 2, "success")},
		"resume marker after a rework": {gateNote(t, root, 3, "route_rework", "a"), resumeNote(4, 3, "B001")},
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

// failNote is a review gate summary whose fail outcome routes rework.
func failNote(t *testing.T, root string, id int64, blockers ...string) *models.EntityNote {
	t.Helper()
	note := gateNote(t, root, id, "route_rework", blockers...)
	metadata := strings.Replace(*note.Metadata, `"gate":"review"`, `"gate":"review","outcome_key":"fail"`, 1)
	note.Metadata = &metadata
	return note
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
		{"cleared identity returns", windowNotes{failNote(t, root, 1, "a", "b"), failNote(t, root, 2, "a"), failNote(t, root, 3, "a", "b")}, PauseReasonRecurringBlocker},
		{"cleared identity returns inside a shrink", windowNotes{failNote(t, root, 11, "a", "b", "c"), failNote(t, root, 12, "a"), failNote(t, root, 13, "a", "b", "d")}, PauseReasonRecurringBlocker},
		{"unchanged set", windowNotes{failNote(t, root, 21, "a"), failNote(t, root, 22, "a")}, PauseReasonNoProgress},
		{"growing set with a new identity", windowNotes{failNote(t, root, 31, "a"), failNote(t, root, 32, "a", "b")}, PauseReasonNoProgress},
		{"empty set on failure", windowNotes{failNote(t, root, 41, "a"), failNote(t, root, 42)}, PauseReasonNoProgress},
		{"strict shrink", windowNotes{failNote(t, root, 51, "a", "b"), failNote(t, root, 52, "a")}, ""},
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
	missing := failNote(t, root, 5, "a")
	runDir, err := gaterun.RunDir(root, "window-run-5")
	if err != nil {
		t.Fatal(err)
	}
	if err := os.RemoveAll(runDir); err != nil {
		t.Fatal(err)
	}
	cases := map[string]struct {
		root        string
		notes       windowNotes
		sourceError string
	}{
		"rework outcome not configured": {root, windowNotes{gateNote(t, root, 1, "route_rework", "a")}, `outcome "fail" of gate review is not configured`},
		"malformed summary metadata":    {root, windowNotes{windowNote(2, models.NoteType("review"), `{"record_kind":"gate_summary","token":"SECRET-MARKER-123"`)}, "decode persisted blocker metadata"},
		"summary without gate":          {root, windowNotes{windowNote(3, models.NoteType("review"), `{"record_kind":"gate_summary","run_id":"r","role":"route_rework"}`)}, "no run identity, gate or role"},
		"unreadable GateResult sidecar": {root, windowNotes{missing}, "read persisted blocker history"},
		"invalid rework_limit":          {stopWorkflowRoot(t, "    rework_limit: 0\n"), nil, "rework_limit must be a positive integer"},
	}
	for name, tc := range cases {
		t.Run("TC-006 "+name, func(t *testing.T) {
			notes := tc.notes
			if notes == nil {
				notes = windowNotes{failNote(t, tc.root, 8, "a", "b"), failNote(t, tc.root, 9, "a")}
			}
			assertUnknownEvidence(t, tc.root, notes, tc.sourceError)
		})
	}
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

func (w failingGateReworkWindow) ReadGateReworkWindow(context.Context, string, models.EntityType, string, string) ([]GateReworkEntry, error) {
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
