package runner

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	"github.com/jwwelbor/shark-task-manager/internal/config"
	"github.com/jwwelbor/shark-task-manager/internal/services"
	"github.com/stretchr/testify/require"
)

func TestB100ParkingFailurePreservesTranscript(t *testing.T) {
	root := t.TempDir()
	buf := captureSlog(t)
	result, transitioner, dispatches := b100Run(t, config.ActionCheckOrResume,
		RunOptions{RunID: "b100-transcript", ProjectRoot: root, Observability: obsWithTranscripts(0, true)},
		nil, b100Parked(), b100Parked(), b100Parked())
	require.Equal(t, "failed", result.Outcome)
	require.Empty(t, transitioner.targets)
	require.Equal(t, 1, dispatches)
	failures := eventsByMsg(parseEvents(t, buf), "run.stage.error")
	require.Len(t, failures, 1)
	require.Equal(t, "parking_auto_exit", failures[0]["phase"])
	rel := relPathFor("b100-transcript", b099Key, 1, "blocked", "anthropic")
	require.Equal(t, rel, failures[0]["transcript_path"])
	data, err := os.ReadFile(filepath.Join(root, rel))
	require.NoError(t, err)
	require.Contains(t, string(data), "worker said nothing useful")
}

func TestB100StaleLegacyFallbackHasNoSuccessEventAndKeepsTranscript(t *testing.T) {
	root := t.TempDir()
	buf := captureSlog(t)
	dev := b099Step("development", nil, "completed")
	transitioner := &b099Transitioner{reads: []b099Read{dev, dev}, transitionErr: services.ErrAdvanceGuardStaleFromStatus}
	deps := b099Deps(transitioner, b099Actions(map[string]string{"development": config.ActionSpawnAgent}))
	deps.Dispatchers = b099Dispatch(&DispatchResult{ExitCode: 0, Stdout: "worker without an outcome"}, nil)
	ctrl, err := NewRunController(deps)
	require.NoError(t, err)
	result, err := ctrl.Run(context.Background(), b099Key, RunOptions{EntityType: "task", SessionID: "s", RunID: "b100-stale", ProjectRoot: root, Observability: obsWithTranscripts(0, true)})
	require.NoError(t, err)
	require.Equal(t, "failed", result.Outcome)
	events := parseEvents(t, buf)
	require.Empty(t, eventsByMsg(events, "run.stage.complete"))
	require.Empty(t, eventsByMsg(events, "run.stage.transition"))
	failures := eventsByMsg(events, "run.stage.error")
	require.Len(t, failures, 1)
	require.Equal(t, "transition", failures[0]["phase"])
	rel := relPathFor("b100-stale", b099Key, 1, "development", "anthropic")
	require.Equal(t, rel, failures[0]["transcript_path"])
	data, err := os.ReadFile(filepath.Join(root, rel))
	require.NoError(t, err)
	require.Contains(t, string(data), "worker without an outcome")
}

func TestB100SuccessfulLegacyFallbackEmitsCompletionAndTransition(t *testing.T) {
	dev := b099Step("development", nil, "completed")
	routed := b099Reply(t, "worker without an outcome", dev, dev, b099Status("completed"))
	require.Equal(t, []string{"completed"}, routed.transitioner.targets)
	complete := eventsByMsg(routed.events, "run.stage.complete")
	require.Len(t, complete, 1)
	require.Equal(t, "completed", complete[0]["next_status"])
	require.Len(t, eventsByMsg(routed.events, "run.stage.transition"), 1)
}
