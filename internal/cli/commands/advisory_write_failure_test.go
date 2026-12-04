package commands

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	"github.com/spf13/cobra"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/jwwelbor/shark-task-manager/internal/cli"
	"github.com/jwwelbor/shark-task-manager/internal/models"
)

// rejectingFile returns a closed *os.File, which rejects every write.
func rejectingFile(t *testing.T) *os.File {
	t.Helper()
	f, err := os.Create(filepath.Join(t.TempDir(), "closed"))
	require.NoError(t, err)
	require.NoError(t, f.Close())
	_, werr := f.WriteString("x")
	require.Error(t, werr, "sink must reject writes before probing the handler")
	return f
}

func placeholderResp() NextResponse {
	return annotateUnresolvedPlaceholders(NextResponse{
		EntityKey: "T-E07-F01-001", EntityType: "task", Prompt: "Implement <task_id>.",
	})
}

// R16-A: the shared placeholder warning (callers: next and plan) keeps the exact
// line on a writable stderr and does not fail or alter the response on a rejecting one.
func TestB108_R16A_PlaceholderWarningExactLineAndRejectingSink(t *testing.T) {
	var got NextResponse
	stderr := captureStderrOutput(func() { got = preparePlanNextResponseForOutput(placeholderResp()) })
	assert.Equal(t, "[shark-stats] WARN: T-E07-F01-001 has 1 unresolved placeholders\n", stderr)
	assert.Equal(t, []string{"<task_id>"}, got.UnresolvedPlaceholders)

	old := os.Stderr
	os.Stderr = rejectingFile(t)
	defer func() { os.Stderr = old }()
	var got2 NextResponse
	assert.NotPanics(t, func() { got2 = preparePlanNextResponseForOutput(placeholderResp()) })
	assert.Equal(t, got, got2, "response must be identical when the diagnostic sink fails")
}

func TestB108_R16A_NoTokensWritesNothing(t *testing.T) {
	stderr := captureStderrOutput(func() {
		preparePlanNextResponseForOutput(NextResponse{EntityKey: "T-E07-F01-001", Prompt: "done"})
	})
	assert.Empty(t, stderr)
}

// R16-B: sprint start keeps succeeding when the stdout advisory write fails.
func TestB108_R16B_SprintStartAdvisoryWriteFailureStillSucceeds(t *testing.T) {
	started := newTestSprint()
	started.Status = models.SprintStatus("active")
	broken := rejectingFile(t)
	rejectAdvisory := false
	countCalls := 0
	mock := &MockSprintService{
		StartSprintFunc: func(ctx context.Context, key string) (*models.Sprint, error) { return started, nil },
		CountNullSprintOrderFunc: func(ctx context.Context, sprintKey string) (int, error) {
			countCalls++
			if rejectAdvisory {
				os.Stdout = broken
			}
			return 3, nil
		},
	}
	defer setupSprintTest(t, mock)()
	old := *cli.GlobalConfig
	defer func() { *cli.GlobalConfig = old }()
	cli.GlobalConfig.JSON, cli.GlobalConfig.NoColor = false, true
	start := func() error {
		writable := os.Stdout
		defer func() { os.Stdout = writable }()
		cmd := &cobra.Command{}
		cmd.SetContext(context.Background())
		return runSprintStart(cmd, []string{"S001"})
	}
	success := "✓ Started sprint " + started.Key + " (" + started.Name + ")\n"
	const warning = "Warning: 3 items have no sprint order. Use `shark sprint reorder` to set pull priority.\n"
	out, stderr, err := b108CaptureRun(t, start)
	require.NoError(t, err)
	require.Empty(t, stderr)
	require.Equal(t, success+warning, out)
	rejectAdvisory = true
	out, stderr, err = b108CaptureRun(t, start)
	require.NoError(t, err)
	require.Empty(t, stderr)
	require.Equal(t, success, out)
	require.Equal(t, 2, countCalls)
}
