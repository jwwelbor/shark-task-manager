package runner

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/jwwelbor/shark-task-manager/internal/config"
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
