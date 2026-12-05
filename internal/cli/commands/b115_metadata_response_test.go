package commands

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"testing"
	"time"

	"github.com/jwwelbor/shark-task-manager/internal/models"
	"github.com/jwwelbor/shark-task-manager/internal/services"
	"github.com/spf13/cobra"
	"github.com/stretchr/testify/require"
)

type b115SnapshotUpdateService struct {
	snapshot *models.Task
	updates  services.TaskUpdates
}

func (s *b115SnapshotUpdateService) UpdateTask(_ context.Context, _ string, updates services.TaskUpdates) (*models.Task, error) {
	s.updates = updates
	return s.snapshot, nil
}

// The real service interleavings are exercised with independent SQLite
// connections in server tests; this pins both command JSON projections.
func TestB115TaskUpdateCommandsReturnServiceLifecycleSnapshot(t *testing.T) {
	for _, unified := range []bool{false, true} {
		for _, variant := range []string{"normal", "parallel", "clear"} {
			for _, held := range []bool{false, true} {
				t.Run(fmt.Sprintf("unified=%t/%s/held=%t", unified, variant, held), func(t *testing.T) {
					checkB115MetadataCommand(t, unified, variant, held)
				})
			}
		}
	}
}

func checkB115MetadataCommand(t *testing.T, unified bool, variant string, held bool) {
	t.Helper()
	status := models.TaskStatus("todo")
	var reason *string
	var blockedAt sql.NullTime
	if held {
		status = "blocked"
		value := "Auto-blocked: test"
		reason = &value
		blockedAt = sql.NullTime{Time: time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC), Valid: true}
	}
	svc := &b115SnapshotUpdateService{snapshot: &models.Task{BaseEntity: models.BaseEntity{Key: "T-E01-F01-001", Title: "updated title"}, Status: status, BlockedReason: reason, BlockedAt: blockedAt}}
	previous := taskUpdateSvcOverride
	taskUpdateSvcOverride = svc
	t.Cleanup(func() { taskUpdateSvcOverride = previous })
	run := runTaskUpdate
	if unified {
		run = runUpdate
	}
	cmd := &cobra.Command{Use: "update <task-key>", Args: cobra.ExactArgs(1), RunE: run}
	registerUpdateFlags(cmd)
	args := []string{"T-E01-F01-001", "--title=updated title"}
	if variant == "parallel" {
		args = append(args, "--parallel")
	} else if variant == "clear" {
		args = append(args, "--depends-on=")
	}
	out, err := b091Execute(t, true, cmd, args...)
	require.NoError(t, err, out)
	var result models.Task
	require.NoError(t, json.Unmarshal([]byte(out), &result), out)
	require.Equal(t, svc.snapshot.Key, result.Key)
	require.Equal(t, svc.snapshot.Title, result.Title)
	require.Equal(t, status, result.Status)
	require.Equal(t, reason, result.BlockedReason)
	require.Equal(t, blockedAt, result.BlockedAt)
	require.NotNil(t, svc.updates.Title)
	require.Equal(t, "updated title", *svc.updates.Title)
	require.Equal(t, variant == "parallel", svc.updates.SkipResequence)
	require.Equal(t, variant == "clear", svc.updates.ClearDependsOn)
}
