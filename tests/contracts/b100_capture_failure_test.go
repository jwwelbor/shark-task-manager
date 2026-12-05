package contracts

import (
	"database/sql"
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestB100ParkingEpicCaptureFailureDoesNotDispatch(t *testing.T) {
	for _, command := range []string{"next", "run"} {
		t.Run(command, func(t *testing.T) {
			c := newB119CLIWithStatus(t, b119RecordingCLI(t), b108CascadeWorkflow, "active")
			b119Write(t, c.dir, "shark-data/workflow/epic.yaml", b100ParkingEpicWorkflow)
			c.success(t, "task", "create", "E01", "F01", "Runnable child")
			c.success(t, "status", "set", "T-E01-F01-001", "development", "--force", "--reason=fixture")
			c.success(t, "status", "set", "E01", "on_hold", "--force", "--reason=fixture")
			c.recordWorkers(t, "unused", "", "0")
			require.NoError(t, os.Rename(filepath.Join(c.dir, ".git"), filepath.Join(c.dir, ".git-fixture-hidden")))
			db, err := sql.Open("sqlite", c.dbPath)
			require.NoError(t, err)
			t.Cleanup(func() { _ = db.Close() })
			for i := 0; i < 2; i++ {
				out, stderr, err := c.command(t, command, "E01")
				require.NoError(t, err, "%s %s", out, stderr)
				require.Contains(t, string(out)+stderr, "integration base capture failed")
				require.Empty(t, c.launches(t))
				var count int
				require.NoError(t, db.QueryRow(`SELECT COUNT(*) FROM entity_notes WHERE entity_type='epic' AND note_type='review-finding' AND json_extract(metadata, '$.gate')='integration_capture'`).Scan(&count))
				require.Equal(t, 1, count)
			}
		})
	}
}
