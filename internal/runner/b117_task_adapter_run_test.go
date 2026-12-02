package runner

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/jwwelbor/shark-task-manager/tests/b117witness"
)

// TestB117C04PostDispatchPrerequisiteFailureAppliesNothing admits the task at
// preflight, completes one worker dispatch, then fails the ordinary adapter's
// prerequisite read: the run must fail in post_dispatch without applying the
// worker's reply or dispatching again. The control proves the same reply is
// applied when the second read succeeds.
func TestB117C04PostDispatchPrerequisiteFailureAppliesNothing(t *testing.T) {
	const reply = "RECOMMENDED OUTCOME: verified"
	control := &b117World{status: "development", prerequisite: "completed"}
	require.Equal(t, "completed", b117NewRun(t, false, control, reply).run(t, "b117-control").FinalStatus)
	require.Equal(t, []string{"completed"}, control.legacyWrites)

	buf := captureSlog(t)
	world := &b117World{status: "development", prerequisite: "completed", failFromRead: 2}
	result := b117NewRun(t, false, world, reply).run(t, "b117-post-dispatch")

	require.Equal(t, "failed", result.Outcome)
	require.Contains(t, result.Error, errB117PrerequisiteRead.Error())
	stage := firstStageError(t, parseEvents(t, buf))
	require.Equal(t, "post_dispatch", stage["phase"])
	require.Contains(t, stage["error"], errB117PrerequisiteRead.Error())
	require.Len(t, world.dispatches, 1)
	require.Empty(t, world.legacyWrites)
	require.Zero(t, world.gateWrites)
	require.Equal(t, "development", world.status)
	require.Equal(t, 2, world.reads)
	b117witness.Record(t, "C04.post-dispatch-lookup-failure")
}

// TestB117C04ControllerAdvanceFirstFailureStopsRun fails the first lookup made
// by the controller's advance stage after a successful preflight read.
func TestB117C04ControllerAdvanceFirstFailureStopsRun(t *testing.T) {
	buf := captureSlog(t)
	world := &b117World{status: "draft", prerequisite: "completed", failFromRead: 2}
	result := b117NewRun(t, false, world, "").run(t, "b117-advance")

	require.Equal(t, "failed", result.Outcome)
	stage := firstStageError(t, parseEvents(t, buf))
	require.Equal(t, "advance_status", stage["phase"])
	require.Contains(t, stage["error"], errB117PrerequisiteRead.Error())
	require.Empty(t, world.dispatches)
	require.Empty(t, world.legacyWrites)
	require.Zero(t, world.gateWrites)
	require.Equal(t, "draft", world.status)
	b117witness.Record(t, "C04.controller-advance-first-failure")
}

func TestB117C04ContractReachesDispatcherAndRoutes(t *testing.T) {
	const verified = "RECOMMENDED OUTCOME: verified"
	const envelope = `{"kind": "final", "recommended_outcome": "verified", "evidence": [], "gate_result": {"schema_version": 1, "summary": "ok"}}`
	for name, tc := range map[string]struct {
		structured          bool
		reply, contract     string
		legacyWrites, gates int
	}{
		"structured valid verified": {true, envelope, "gate_result_v1", 0, 1},
		"legacy text verified":      {false, verified, "legacy", 1, 0},
	} {
		t.Run(name, func(t *testing.T) {
			world := &b117World{status: "development", prerequisite: "completed"}
			result := b117NewRun(t, tc.structured, world, tc.reply).run(t, "b117-"+strings.ReplaceAll(name, " ", "-"))
			require.Equal(t, "completed", result.Outcome, result.Error)
			require.Equal(t, "completed", world.status)
			require.Len(t, world.dispatches, 1)
			require.Equal(t, tc.contract, world.dispatches[0].ResultContract)
			require.Equal(t, "sonnet", world.dispatches[0].Model)
			require.Len(t, world.legacyWrites, tc.legacyWrites)
			require.Equal(t, tc.gates, world.gateWrites)
			b117witness.Record(t, "C04.contract-routes-verified")
		})
	}
}

func TestB117C04StructuredStepRejectsInvalidRepliesAtGateIngest(t *testing.T) {
	for name, tc := range map[string]struct{ reply, failure string }{
		"text only outcome":      {"RECOMMENDED OUTCOME: verified", "gate ingestion: decode worker-control envelope"},
		"envelope without gate":  {`{"kind": "final", "recommended_outcome": "verified", "evidence": []}`, "missing the required nested gate_result payload"},
		"malformed gate payload": {`{"kind": "final", "recommended_outcome": "verified", "evidence": [], "gate_result": "x"}`, "gate ingestion: decode gate_result payload"},
	} {
		t.Run(name, func(t *testing.T) {
			buf := captureSlog(t)
			world := &b117World{status: "development", prerequisite: "completed"}
			result := b117NewRun(t, true, world, tc.reply).run(t, "b117-invalid-"+strings.ReplaceAll(name, " ", "-"))

			require.Equal(t, "failed", result.Outcome)
			stage := firstStageError(t, parseEvents(t, buf))
			require.Equal(t, "gate_ingest", stage["phase"])
			require.Contains(t, stage["error"], tc.failure)
			require.Len(t, world.dispatches, 1)
			require.Equal(t, "gate_result_v1", world.dispatches[0].ResultContract)
			require.Zero(t, world.gateWrites)
			require.Empty(t, world.legacyWrites)
			require.Equal(t, "development", world.status)
			b117witness.Record(t, "C04.structured-invalid-fails-gate-ingest")
		})
	}
}
