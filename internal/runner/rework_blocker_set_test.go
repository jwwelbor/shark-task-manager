package runner

import (
	"context"
	"testing"

	"github.com/jwwelbor/shark-task-manager/internal/gateresult"
	"github.com/jwwelbor/shark-task-manager/internal/models"
)

type fixedGateReworkWindow []GateReworkEntry

func (w fixedGateReworkWindow) ReadGateReworkWindow(context.Context, string, models.EntityType, string, string) ([]GateReworkEntry, error) {
	return w, nil
}

func TestTC002EmptyPersistedFailurePausesAtGateDecision(t *testing.T) {
	for name, history := range map[string]fixedGateReworkWindow{
		"first failure has no blockers": {{Role: "route_rework", Blockers: map[string]struct{}{}}},
		"failure clears every blocker":  {{Role: "success", Blockers: map[string]struct{}{"blocker": {}}}, {Role: "route_rework", Blockers: map[string]struct{}{}}},
	} {
		t.Run(name, func(t *testing.T) {
			guard := &reworkGuard{}
			controller := &RunController{gateIngest: &GateIngestDeps{ReworkHistory: history}}
			controller.gateWindowDecision(context.Background(), guard, GateIngestRequest{
				ProjectRoot: "/project", EntityType: models.EntityTypeTask, EntityKey: "E01-F01-001", Gate: "review",
			})
			if !guard.repeated || guard.pause != "" || guard.failure != nil {
				t.Fatalf("empty failed blocker set must pause as no progress, guard=%+v", guard)
			}
		})
	}
}

func TestTC001DeterministicCheckIdentityBecomesOpenBlocker(t *testing.T) {
	result := &gateresult.GateResult{Findings: []gateresult.Finding{{Severity: gateresult.SeverityBlocker, Fingerprint: "go-file-length-500", Disposition: gateresult.DispositionOpen}}}
	got, err := openGateBlockerSet(result)
	if err != nil {
		t.Fatal(err)
	}
	_, found := got["go-file-length-500"]
	if len(got) != 1 || !found {
		t.Fatalf("open blocker set = %#v, want exact deterministic check identity", got)
	}
}

func TestTC001OrdinaryFindingKeepsFingerprintAndClassFallback(t *testing.T) {
	result := &gateresult.GateResult{Findings: []gateresult.Finding{
		{Severity: gateresult.SeverityBlocker, Fingerprint: "ordinary-42", ClassKey: "ordinary", Disposition: gateresult.DispositionOpen},
		{Severity: gateresult.SeverityBlocker, ClassKey: "class-fallback", Disposition: gateresult.DispositionOpen},
		{Severity: gateresult.SeverityBlocker, ClassKey: "closed", Disposition: gateresult.DispositionFixed},
	}}
	got, err := openGateBlockerSet(result)
	if err != nil {
		t.Fatal(err)
	}
	want := map[string]struct{}{"ordinary-42": {}, "class-fallback": {}}
	if len(got) != len(want) {
		t.Fatalf("open blocker set = %#v, want %#v", got, want)
	}
	for identity := range want {
		if _, ok := got[identity]; !ok {
			t.Errorf("open blocker set missing %q: %#v", identity, got)
		}
	}
}

func TestTC001MissingFindingIdentityDoesNotSynthesizeBlocker(t *testing.T) {
	result := &gateresult.GateResult{Findings: []gateresult.Finding{{Severity: gateresult.SeverityBlocker, Disposition: gateresult.DispositionOpen}}}
	if got, err := openGateBlockerSet(result); err == nil || got != nil {
		t.Fatalf("missing identity should fail closed, got=%#v err=%v", got, err)
	}
}

func TestTD264_OpenGateBlockerSetExcludesNonBlockers(t *testing.T) {
	result := &gateresult.GateResult{Findings: []gateresult.Finding{
		{Severity: gateresult.SeverityBlocker, Fingerprint: "b-open", Disposition: gateresult.DispositionOpen},
		{Severity: "non-blocker", Fingerprint: "nb-open", Disposition: gateresult.DispositionOpen},
		{Severity: "minor", Fingerprint: "minor-open", Disposition: gateresult.DispositionOpen},
		{Severity: gateresult.SeverityBlocker, Fingerprint: "b-fixed", Disposition: gateresult.DispositionFixed},
	}}
	got, err := openGateBlockerSet(result)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 1 {
		t.Fatalf("open blocker set = %#v, want only b-open", got)
	}
	if _, ok := got["b-open"]; !ok {
		t.Fatalf("open blocker set = %#v, missing b-open", got)
	}
}

func TestTC001ReworkHistoryRequiresStrictShrinkAndRejectsRecurrence(t *testing.T) {
	set := func(ids ...string) map[string]struct{} {
		out := make(map[string]struct{}, len(ids))
		for _, id := range ids {
			out[id] = struct{}{}
		}
		return out
	}
	if !ReworkHistoryMadeProgress([]map[string]struct{}{set("a", "b"), set("a")}) {
		t.Fatal("strict blocker shrink was not accepted")
	}
	if !ReworkHistoryMadeProgress([]map[string]struct{}{set("a"), set()}) {
		t.Fatal("clearing the final blocker was not accepted as a strict set shrink")
	}
	if !ReworkHistoryMadeProgress([]map[string]struct{}{set("z"), set("w"), set("y", "w"), set("y")}) {
		t.Fatal("blocker introduced in round 3 and retained in round 4 was falsely treated as recurring")
	}
	for _, history := range [][]map[string]struct{}{
		{set("a", "b"), set("a", "b")},
		{set("a", "b"), set("a", "c")},
		{set("a", "b"), set("b"), set("a")},
		{set("a", "b"), set("b"), set("a", "b"), set("a")},
	} {
		if ReworkHistoryMadeProgress(history) {
			t.Fatalf("non-progress history accepted: %#v", history)
		}
	}
}
