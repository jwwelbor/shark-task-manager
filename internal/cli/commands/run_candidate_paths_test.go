package commands

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

func TestRunCandidatePathsFileReachesController(t *testing.T) {
	old := runCandidatePathsFile
	t.Cleanup(func() { runCandidatePathsFile = old })
	runCandidatePathsFile = "/parent/selected.json"
	invocation := &runInvocation{entityType: "bug", rec: newRunLivenessRecorder(t.TempDir(), "run", "B001", true, time.Now())}
	opts, _ := invocation.runOptions(context.Background(), "/parent", "/work")
	require.Equal(t, runCandidatePathsFile, opts.CandidatePathsFile)
}
