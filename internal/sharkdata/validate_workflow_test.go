package sharkdata

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"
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

func TestValidateAt_UnreadableSubdirReportsError(t *testing.T) {
	if runtime.GOOS == "windows" || os.Geteuid() == 0 {
		t.Skip("chmod 0000 is not enforced on Windows or as root")
	}
	dest := filepath.Join(t.TempDir(), SharkDataDirName)
	_, err := InitAt(dest)
	require.NoError(t, err)

	unreadable := filepath.Join(dest, "prompts", "zz-unreferenced")
	require.NoError(t, os.Mkdir(unreadable, 0o000))
	t.Cleanup(func() { _ = os.Chmod(unreadable, 0o755) })

	report, err := ValidateAt(dest)
	require.NoError(t, err)
	found := false
	for _, issue := range report.Issues {
		if issue.Level == IssueLevelError && issue.Path == "prompts/zz-unreferenced" && strings.HasPrefix(issue.Message, "walk:") {
			found = true
			break
		}
	}
	assert.True(t, found, "expected walk: error for unreadable prompts/zz-unreferenced, got: %+v", report.Issues)
}

func TestValidateAt_RosterMemberFieldChecks(t *testing.T) {
	dest := filepath.Join(t.TempDir(), SharkDataDirName)
	_, err := InitAt(dest)
	require.NoError(t, err)

	rosterPath := filepath.Join(dest, sharkAttackRosterPath)
	raw, err := os.ReadFile(rosterPath)
	require.NoError(t, err)

	updated := strings.Replace(
		string(raw),
		"    role: ",
		"    unknown_extra_field: true\n    role: ",
		1,
	)
	require.NotEqual(t, string(raw), updated, "expected roster fixture to contain member role field")
	updated = strings.Replace(updated, "    responsibilities:", "    responsibilities_removed:", 1)
	require.NoError(t, os.WriteFile(rosterPath, []byte(updated), 0o600))

	report, err := ValidateAt(dest)
	require.NoError(t, err)
	var messages []string
	for _, issue := range report.Issues {
		if issue.Level == IssueLevelError && issue.Path == sharkAttackRosterPath {
			messages = append(messages, issue.Message)
		}
	}
	joined := strings.Join(messages, "\n")
	assert.Contains(t, joined, "unknown_extra_field is not a supported roster field")
	assert.Contains(t, joined, "responsibilities is required")
}
