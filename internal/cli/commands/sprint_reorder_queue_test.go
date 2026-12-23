package commands

import (
	"testing"

	"github.com/jwwelbor/shark-task-manager/internal/models"
	"github.com/stretchr/testify/require"
)

// B107: each row names its own entity, not the sprint.
func TestB107_PrintReorderQueueShowsEntityKeys(t *testing.T) {
	first := 1
	out := captureStdout(t, func() {
		printReorderQueue([]*models.SprintAssignment{
			{EntityType: "task", EntityID: 102, SprintOrder: &first, Key: "T-E07-F01-001", Title: "Add login"},
			{EntityType: "bug", EntityID: 7},
		})
	})
	require.Regexp(t, `1\s+T-E07-F01-001\s+Add login`, out)
	require.Regexp(t, `~\s+bug #7`, out)
}
