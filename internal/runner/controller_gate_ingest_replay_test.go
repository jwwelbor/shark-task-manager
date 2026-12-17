package runner

import (
	"context"
	"testing"
	"time"

	"github.com/jwwelbor/shark-task-manager/internal/config"
	"github.com/jwwelbor/shark-task-manager/internal/gatepersist"
	"github.com/jwwelbor/shark-task-manager/internal/gaterun"
	"github.com/jwwelbor/shark-task-manager/internal/services"
	"github.com/jwwelbor/shark-task-manager/internal/workflow"
)

// TestIngestGateResultForDispatch_SameStageConflictingReplayStillFailsClosed
// proves gateStageRunID's per-stage scoping did NOT weaken gaterun's create-once
// contract for retries WITHIN a single stage.
func TestIngestGateResultForDispatch_SameStageConflictingReplayStillFailsClosed(t *testing.T) {
	key := "E01-F01-001"
	transitioner := &fakeTransitioner{status: map[string]string{key: "code_review"}}
	coordinator := newSharedNoteCoordinator(
		fakeStatusValidator{valid: map[string]bool{"code_review": true, "qa": true}},
		transitioner, transitioner, &fakeLeaseReleaser{}, transitioner,
	)
	controller := newGateIngestController(t, coordinator)

	nextInfo := &services.NextStatusInfo{
		AvailableTransitions: []services.TransitionInfoWithAction{{TransitionInfo: workflow.TransitionInfo{TargetStatus: "qa"}}},
		Outcomes:             map[string]string{"pass": "qa"},
	}
	action := &config.PopulatedAction{Provider: "anthropic"}
	opts := RunOptions{ProjectRoot: t.TempDir(), RunID: "run-same-stage-conflict", EntityType: "task", SessionID: "sess-1"}
	disabled := false

	first := passDispatch("first attempt")
	if _, _, err := controller.ingestGateResultForDispatch(
		context.Background(), key, "code_review", nextInfo, action, opts, first, &disabled, 1,
	); err != nil {
		t.Fatalf("expected the first attempt at stage 1 to succeed: %v", err)
	}

	conflicting := passDispatch("a DIFFERENT attempt at the SAME stage")
	_, _, err := controller.ingestGateResultForDispatch(
		context.Background(), key, "code_review", nextInfo, action, opts, conflicting, &disabled, 1,
	)
	if err == nil {
		t.Fatal("expected a conflicting replay at the SAME stage (same stageN, same opts.RunID) to fail closed")
	}
	if !gaterun.IsConflict(err) {
		t.Fatalf("expected a *gaterun.ConflictError (create-once contract preserved for same-stage retries), got: %v", err)
	}
}

// TestIngestGateResultForDispatch_SameStageIdenticalReplayIsIdempotent verifies
// byte-identical retries at the same stage succeed idempotently without adding
// duplicate gate-summary notes.
func TestIngestGateResultForDispatch_SameStageIdenticalReplayIsIdempotent(t *testing.T) {
	key := "E01-F01-001"
	transitioner := &fakeTransitioner{status: map[string]string{key: "code_review"}}
	notes := &fakeNoteWriter{}
	coordinator := gatepersist.NewCoordinator(
		notes, notes, fakeHistoryReader{},
		fakeStatusValidator{valid: map[string]bool{"code_review": true, "qa": true}},
		transitioner, transitioner, &fakeLeaseReleaser{}, transitioner,
	)
	controller := newGateIngestController(t, coordinator)

	nextInfo := &services.NextStatusInfo{
		AvailableTransitions: []services.TransitionInfoWithAction{{TransitionInfo: workflow.TransitionInfo{TargetStatus: "qa"}}},
		Outcomes:             map[string]string{"pass": "qa"},
	}
	action := &config.PopulatedAction{Provider: "anthropic"}
	opts := RunOptions{ProjectRoot: t.TempDir(), RunID: "run-same-stage-idempotent", EntityType: "task", SessionID: "sess-1"}
	disabled := false
	identical := passDispatch("identical every time")

	toStatus1, _, err := controller.ingestGateResultForDispatch(
		context.Background(), key, "code_review", nextInfo, action, opts, identical, &disabled, 1,
	)
	if err != nil {
		t.Fatalf("expected the first attempt at stage 1 to succeed: %v", err)
	}
	notesAfterFirst := len(notes.notes)
	if notesAfterFirst == 0 {
		t.Fatal("expected the first attempt to write at least one gate-summary note")
	}

	toStatus2, _, err := controller.ingestGateResultForDispatch(
		context.Background(), key, "code_review", nextInfo, action, opts, identical, &disabled, 1,
	)
	if err != nil {
		t.Fatalf("expected a byte-identical replay at the SAME stage to succeed idempotently, got error: %v", err)
	}
	if toStatus1 != toStatus2 {
		t.Fatalf("expected both attempts to resolve the same target status, got %q then %q", toStatus1, toStatus2)
	}
	if len(notes.notes) != notesAfterFirst {
		t.Fatalf("expected the idempotent replay to write no additional notes, had %d notes after first attempt, %d after replay", notesAfterFirst, len(notes.notes))
	}
}

// TestIngestGateResultForDispatch_MalformedEnvelopeFailsClosed asserts the
// gate_result_v1 path never falls through to the legacy recommendedOutcome
// parser on a malformed envelope.
func TestIngestGateResultForDispatch_MalformedEnvelopeFailsClosed(t *testing.T) {
	transitioner := &fakeTransitioner{status: map[string]string{"E01-F01-001": "todo"}}
	coordinator := newSharedNoteCoordinator(
		fakeStatusValidator{valid: map[string]bool{"todo": true, "in_review": true}},
		transitioner, transitioner, &fakeLeaseReleaser{}, transitioner,
	)
	controller := newGateIngestController(t, coordinator)

	nextInfo := &services.NextStatusInfo{
		AvailableTransitions: []services.TransitionInfoWithAction{{TransitionInfo: workflow.TransitionInfo{TargetStatus: "in_review"}}},
		Outcomes:             map[string]string{"pass": "in_review"},
	}
	action := &config.PopulatedAction{Provider: "anthropic"}
	dispatchResult := &DispatchResult{ExitCode: 0, Stdout: "worker finished successfully", Duration: time.Millisecond}
	opts := RunOptions{ProjectRoot: t.TempDir(), RunID: "run-abc123def456abc123def456abc123", EntityType: "task", SessionID: "sess-1"}
	disabled := false

	toStatus, _, err := controller.ingestGateResultForDispatch(
		context.Background(), "E01-F01-001", "todo", nextInfo, action, opts, dispatchResult, &disabled, 1,
	)
	if err == nil {
		t.Fatalf("expected malformed envelope to fail closed, got toStatus=%q", toStatus)
	}
	if transitioner.status["E01-F01-001"] != "todo" {
		t.Fatalf("expected no transition to have occurred, entity is now %q", transitioner.status["E01-F01-001"])
	}
}
