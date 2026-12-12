package contracts

import (
	"context"
	"fmt"
	"os"
	"testing"

	"github.com/jwwelbor/shark-task-manager/internal/db"
	"github.com/jwwelbor/shark-task-manager/internal/gatepersist"
	"github.com/jwwelbor/shark-task-manager/internal/gaterun"
	"github.com/jwwelbor/shark-task-manager/internal/models"
	"github.com/stretchr/testify/require"
)

func TestTC002BoundFailureProvenanceFromRealCoordinator(t *testing.T) {
	t.Parallel()
	f := prepareTC001CompleteReview(t)
	writeTC001ReviewResult(t, f, "pass")
	f.shark("run", "B001", "--apply-result", f.resultPath, "--run-id", "tc002-review", "--session", "fixture-session")
	require.NoError(t, os.WriteFile(f.resultPath, []byte(`{"kind":"final","recommended_outcome":"fail","gate_result":{"schema_version":1,"summary":"no findings"}}`), 0600))
	f.shark("run", "B001", "--apply-result", f.resultPath, "--run-id", "tc002-qa", "--session", "fixture-session")
	dir, err := gaterun.RunDir(f.project, "tc002-qa")
	require.NoError(t, err)
	state, exists, err := gaterun.LoadOperationState(dir)
	require.NoError(t, err)
	require.True(t, exists)
	require.Equal(t, gaterun.PersistenceStateTransitioned, state.PersistenceState)
	require.Equal(t, gatepersist.CurrentAdmissionVersion, state.AdmissionVersion)
	database, err := db.InitDB(f.dbPath)
	require.NoError(t, err)
	defer database.Close()
	var count int
	reason := gatepersist.BoundTransitionReason("qa", "fail", "tc002-qa", state.OperationDigest)
	err = database.QueryRowContext(context.Background(), "SELECT count(*) FROM entity_history WHERE notes = ?", reason).Scan(&count)
	require.NoError(t, err, fmt.Sprintf("read persisted QA transition %q", reason))
	require.Equal(t, 1, count)
	f.shark("run", "B001", "--apply-result", f.resultPath, "--run-id", "tc002-development", "--session", "fixture-session")
	devDir, err := gaterun.RunDir(f.project, "tc002-development")
	require.NoError(t, err)
	dev, exists, err := gaterun.LoadOperationState(devDir)
	require.NoError(t, err)
	require.True(t, exists)
	require.Equal(t, gaterun.PersistenceStateTransitioned, dev.PersistenceState)
	require.Equal(t, gatepersist.CurrentAdmissionVersion, dev.AdmissionVersion)
	reason = gatepersist.BoundTransitionReason("development", "fail", "tc002-development", dev.OperationDigest)
	err = database.QueryRowContext(context.Background(), "SELECT count(*) FROM entity_history WHERE notes = ?", reason).Scan(&count)
	require.NoError(t, err)
	require.Equal(t, 0, count, "same-status result has no transition history")
	var note models.EntityNote
	note.NoteType = models.NoteType("review")
	var metadata string
	err = database.QueryRowContext(context.Background(), "SELECT content, metadata FROM entity_notes WHERE json_extract(metadata, '$.run_id') = ? AND json_extract(metadata, '$.record_kind') = ?", "tc002-development", "gate_summary").Scan(&note.Content, &metadata)
	require.NoError(t, err)
	note.Metadata = &metadata
	require.NoError(t, gatepersist.VerifySummaryProvenance(&note, dev, "development", dev.OperationDigest, "no findings"))
}
