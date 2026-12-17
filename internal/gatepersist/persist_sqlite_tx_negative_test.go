package gatepersist

import (
	"context"
	"database/sql"
	"testing"
	"time"

	"github.com/jwwelbor/shark-task-manager/internal/gateresult"
	"github.com/jwwelbor/shark-task-manager/internal/models"
	"github.com/jwwelbor/shark-task-manager/internal/repository"
	noteRepoPkg "github.com/jwwelbor/shark-task-manager/internal/repository/note"
	"github.com/stretchr/testify/require"
)

func TestBlk2_RealSQLiteMaxOpenConns1_MidTxFailureRollsBackNotesAndKickback(t *testing.T) {
	ctx := context.Background()
	rig := newSQLiteTxRig(t)
	rawDB, ok := rig.coord.DB.(*sql.DB)
	require.True(t, ok)

	_, err := rawDB.ExecContext(ctx, `CREATE TRIGGER blk2_fail_feature_update BEFORE UPDATE ON features BEGIN SELECT RAISE(ABORT, 'injected main transition failure'); END`)
	require.NoError(t, err)

	req := newSQLiteTxRequest(t, rig, "review failed; must roll back mid-tx")
	_, err = rig.coord.Persist(ctx, req)
	require.Error(t, err)
	require.Contains(t, err.Error(), "injected main transition failure")

	notes, err := rig.noteSvc.ListNotes(ctx, models.EntityTypeFeature, rig.featureKey, nil)
	require.NoError(t, err)
	require.Empty(t, notes, "mid-tx failure must roll back all inserted entity_notes")

	gotFeature, err := rig.featureRepo.GetByKey(ctx, rig.featureKey)
	require.NoError(t, err)
	require.Equal(t, models.FeatureStatus("in_review"), gotFeature.Status)

	gotTask, err := rig.taskRepo.GetByKey(ctx, rig.childKey)
	require.NoError(t, err)
	require.Equal(t, models.TaskStatus("completed"), gotTask.Status, "mid-tx failure must roll back child kickback transition")
}

func TestBlk2_RealSQLiteMaxOpenConns1_SessionNoteTxRejections(t *testing.T) {
	ctx := context.Background()
	rig := newSQLiteTxRig(t)
	rawDB, ok := rig.coord.DB.(*sql.DB)
	require.True(t, ok)
	noteRepo := noteRepoPkg.NewEntityNoteRepository(repository.NewDB(rawDB))

	feature, err := rig.featureRepo.GetByKey(ctx, rig.featureKey)
	require.NoError(t, err)

	sampleNote := &models.EntityNote{
		EntityType: models.EntityTypeFeature,
		EntityID:   feature.ID,
		NoteType:   models.NoteType("review"),
		Content:    "session guard check",
	}
	err = noteRepo.CreateForSessionWithTx(ctx, nil, sampleNote, rig.featureKey, rig.sessionID, time.Minute)
	require.Error(t, err)
	_, _, err = rig.noteSvc.AddNoteForSessionWithTx(ctx, nil, models.EntityTypeFeature, rig.featureKey, "review", "content", "reviewer", "", rig.sessionID, time.Minute)
	require.Error(t, err)

	assertSessionNoteRejectedInTx(t, ctx, rawDB, rig, noteRepo, sampleNote, "wrong-session", 5*time.Minute, "mismatched session_id")

	_, err = rawDB.ExecContext(ctx, `UPDATE entity_claims SET last_heartbeat = datetime('now', '-10 minutes') WHERE entity_key = ?`, rig.featureKey)
	require.NoError(t, err)
	assertSessionNoteRejectedInTx(t, ctx, rawDB, rig, noteRepo, sampleNote, rig.sessionID, 5*time.Minute, "expired claim TTL")

	_, err = rawDB.ExecContext(ctx, `DELETE FROM entity_claims WHERE entity_key = ?`, rig.featureKey)
	require.NoError(t, err)
	assertSessionNoteRejectedInTx(t, ctx, rawDB, rig, noteRepo, sampleNote, rig.sessionID, 5*time.Minute, "missing claim")
}

func assertSessionNoteRejectedInTx(
	t *testing.T, ctx context.Context, rawDB *sql.DB, rig *sqliteTxRig,
	noteRepo *noteRepoPkg.EntityNoteRepository, sampleNote *models.EntityNote,
	sessionID string, ttl time.Duration, label string,
) {
	t.Helper()
	tx, err := rawDB.BeginTx(ctx, nil)
	require.NoError(t, err)
	defer func() { _ = tx.Rollback() }()

	err = noteRepo.CreateForSessionWithTx(ctx, tx, sampleNote, rig.featureKey, sessionID, ttl)
	require.Error(t, err, "CreateForSessionWithTx must reject %s", label)

	_, _, err = rig.noteSvc.AddNoteForSessionWithTx(ctx, tx, models.EntityTypeFeature, rig.featureKey, "review", "content", "reviewer", "", sessionID, ttl)
	require.Error(t, err, "AddNoteForSessionWithTx must reject %s", label)
}

func TestNB18_RealSQLiteMaxOpenConns1_KickbackDerivesTargetStatusWhenOmitted(t *testing.T) {
	ctx := context.Background()
	rig := newSQLiteTxRig(t)
	req := newSQLiteTxRequest(t, rig, "review failed; derive kickback target_status")
	req.Result.Kickbacks = []gateresult.Kickback{{EntityKey: rig.childKey, TargetStatus: "", Reason: "fix without explicit target"}}

	res, err := rig.coord.Persist(ctx, req)
	require.NoError(t, err)
	require.True(t, res.PersistenceComplete && res.TransitionApplied && res.Transitioned)

	gotTask, err := rig.taskRepo.GetByKey(ctx, rig.childKey)
	require.NoError(t, err)
	require.Equal(t, models.TaskStatus("todo"), gotTask.Status)
}

func TestBlk1_RealSQLiteMaxOpenConns1_ReplayRejectsInvalidClaimSessions(t *testing.T) {
	ctx := context.Background()
	rig := newSQLiteTxRig(t)
	rawDB, ok := rig.coord.DB.(*sql.DB)
	require.True(t, ok)

	initial := newSQLiteTxRequest(t, rig, "review failed; initial persist for replay claim test")
	res, err := rig.coord.Persist(ctx, initial)
	require.NoError(t, err)
	require.True(t, res.PersistenceComplete)

	mismatch := newSQLiteTxRequest(t, rig, "review failed; initial persist for replay claim test")
	mismatch.Session.ID = "wrong-session"
	_, err = rig.coord.Persist(ctx, mismatch)
	require.Error(t, err, "replay must reject mismatched claim session")
	require.Contains(t, err.Error(), "verify claim ownership")

	_, err = rawDB.ExecContext(ctx, `UPDATE entity_claims SET last_heartbeat = datetime('now', '-10 minutes') WHERE entity_key = ?`, rig.featureKey)
	require.NoError(t, err)
	_, err = rig.coord.Persist(ctx, initial)
	require.Error(t, err, "replay must reject expired claim session")
	require.Contains(t, err.Error(), "verify claim ownership")

	_, err = rawDB.ExecContext(ctx, `DELETE FROM entity_claims WHERE entity_key = ?`, rig.featureKey)
	require.NoError(t, err)
	_, err = rig.coord.Persist(ctx, initial)
	require.Error(t, err, "replay must reject missing claim session")
	require.Contains(t, err.Error(), "verify claim ownership")
}
