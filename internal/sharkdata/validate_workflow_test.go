package sharkdata

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestEntityWorkflowFiles_IncludesAllEight(t *testing.T) {
	want := []EntityWorkflowFile{
		{Slot: "epic", Filename: "epic.yaml"},
		{Slot: "feature", Filename: "feature.yaml"},
		{Slot: "task", Filename: "task.yaml"},
		{Slot: "bug", Filename: "bug.yaml"},
		{Slot: "change", Filename: "change.yaml"},
		{Slot: "tech_debt", Filename: "tech-debt.yaml"},
		{Slot: "question", Filename: "question.yaml"},
		{Slot: "sprint", Filename: "sprint.yaml"},
	}

	got := EntityWorkflowFiles()
	require.Equal(t, want, got)

	// Verify EntityWorkflowFiles returns a fresh defensive copy.
	got[0].Slot = "mutated"
	got[0].Filename = "mutated.yaml"

	again := EntityWorkflowFiles()
	assert.Equal(t, want, again)
}

func TestValidateAt_MissingQuestionYAML(t *testing.T) {
	dest := filepath.Join(t.TempDir(), SharkDataDirName)
	_, err := InitAt(dest)
	require.NoError(t, err)

	defaultReport, err := ValidateAt(dest)
	require.NoError(t, err)
	assert.False(t, defaultReport.HasErrors(), "default bundle should validate without errors: %+v", defaultReport.Issues)

	require.NoError(t, os.Remove(filepath.Join(dest, "workflow", "question.yaml")))

	report, err := ValidateAt(dest)
	require.NoError(t, err)
	assert.True(t, report.HasErrors())

	found := false
	for _, issue := range report.Issues {
		if issue.Level == IssueLevelError && issue.Path == "workflow/question.yaml" {
			found = true
			break
		}
	}
	assert.True(t, found, "expected error issue for workflow/question.yaml, got: %+v", report.Issues)
}
