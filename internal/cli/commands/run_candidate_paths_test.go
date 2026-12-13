package commands

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

func TestRunCandidatePathsFileReachesController(t *testing.T) {
	oldPaths, oldUnits := runCandidatePathsFile, runReviewUnitsFile
	t.Cleanup(func() {
		runCandidatePathsFile = oldPaths
		runReviewUnitsFile = oldUnits
	})
	runCandidatePathsFile = "/parent/selected.json"
	runReviewUnitsFile = "/parent/units.json"
	invocation := &runInvocation{entityType: "bug", rec: newRunLivenessRecorder(t.TempDir(), "run", "B001", true, time.Now())}
	opts, _ := invocation.runOptions(context.Background(), "/parent", "/work")
	require.Equal(t, runCandidatePathsFile, opts.CandidatePathsFile)
	require.Equal(t, runReviewUnitsFile, opts.ReviewUnitsFile)
}
