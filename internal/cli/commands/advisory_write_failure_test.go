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
	mock := &MockSprintService{
		StartSprintFunc: func(ctx context.Context, key string) (*models.Sprint, error) { return started, nil },
		CountNullSprintOrderFunc: func(ctx context.Context, sprintKey string) (int, error) {
			return 3, nil
		},
	}
	cleanup := setupSprintTest(t, mock)
	defer cleanup()
	origJSON := cli.GlobalConfig.JSON
	defer func() { cli.GlobalConfig.JSON = origJSON }()
	cli.GlobalConfig.JSON = false

	old := os.Stdout
	os.Stdout = rejectingFile(t)
	defer func() { os.Stdout = old }()

	cmd := &cobra.Command{}
	cmd.SetContext(context.Background())
	assert.NoError(t, runSprintStart(cmd, []string{"S001"}))
}
