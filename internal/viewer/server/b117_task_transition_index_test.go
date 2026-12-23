package server

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"log/slog"
	"testing"

	"github.com/jwwelbor/shark-task-manager/internal/models"
	"github.com/jwwelbor/shark-task-manager/internal/services"
	"github.com/jwwelbor/shark-task-manager/tests/b117witness"
	"github.com/stretchr/testify/require"
)

type b117TaskIndexer func(models.EntityType, int64) error

func (index b117TaskIndexer) IndexEntity(_ context.Context, entityType models.EntityType, id int64) error {
	return index(entityType, id)
}

func (b117TaskIndexer) RemoveEntity(context.Context, models.EntityType, int64) error {
	panic("unexpected search removal")
}

func TestB117C08TransitionIndexFailurePreservesCommit(t *testing.T) {
	healthy := b117CompleteTaskWithIndexer(t, nil)
	fault := errors.New("B117 injected task index failure")
	failedIndex := b117CompleteTaskWithIndexer(t, fault)
	require.Equal(t, healthy, failedIndex)
	b117witness.Record(t, "C08.TransitionIndexFailurePreservesCommit")
}

func TestB117C05ConfiguredRejectionNotePreservesDocument(t *testing.T) {
	fixture := newProgressCoherencyFixture(t, "active", "active", 0)
	taskID := insertProgressTask(t, fixture.db, fixture.featureID, "todo")
	const reason, doc = "verified override", "docs/override.md"
	_, err := fixture.services.TaskService.TransitionStatus(context.Background(), "T-E01-F01-001", "completed",
		services.TransitionOptions{Force: true, Reason: reason, DocumentPath: doc})
	require.NoError(t, err)
	rows, err := fixture.db.Query(`SELECT content, json_extract(metadata, '$.document_path'), CAST(COALESCE(json_extract(metadata, '$.history_id'), 0) AS INTEGER)
		FROM entity_notes WHERE entity_type = 'task' AND entity_id = ? AND note_type = 'rejection'`, taskID)
	require.NoError(t, err)
	defer rows.Close()
	require.True(t, rows.Next())
	var persistedReason, persistedDocument string
	var linkedHistoryID int64
	require.NoError(t, rows.Scan(&persistedReason, &persistedDocument, &linkedHistoryID))
	require.Equal(t, reason, persistedReason)
	require.Equal(t, doc, persistedDocument)
	require.Positive(t, linkedHistoryID)
	require.False(t, rows.Next())
	require.NoError(t, rows.Err())
	assertForcedRejectionNoteLinked(t, fixture.db, reason, doc)
	b117witness.Record(t, "C05.ConfiguredRejectionNotePreservesDocument")
}

func assertForcedRejectionNoteLinked(t *testing.T, db interface {
	QueryRow(string, ...any) *sql.Row
}, reason, doc string) {
	t.Helper()
	var ehID, noteHistoryID int64
	var ehNotes, noteContent string
	var ehRejection, noteDoc *string
	var ehForced int
	require.NoError(t, db.QueryRow(`SELECT id, notes, rejection_reason, forced FROM entity_history WHERE entity_type = 'task'`).
		Scan(&ehID, &ehNotes, &ehRejection, &ehForced))
	require.Positive(t, ehID)
	require.Equal(t, reason, ehNotes)
	require.Nil(t, ehRejection)
	require.Equal(t, 1, ehForced)
	require.NoError(t, db.QueryRow(`SELECT content, json_extract(metadata, '$.document_path'), CAST(COALESCE(json_extract(metadata, '$.history_id'), 0) AS INTEGER)
		FROM entity_notes WHERE entity_type = 'task' AND note_type = 'rejection'`).
		Scan(&noteContent, &noteDoc, &noteHistoryID))
	require.Equal(t, reason, noteContent)
	require.Equal(t, ehID, noteHistoryID)
	if doc != "" {
		require.NotNil(t, noteDoc)
		require.Equal(t, doc, *noteDoc)
	}
	var noteCount, thCount int
	require.NoError(t, db.QueryRow(`SELECT COUNT(*) FROM entity_notes WHERE entity_type = 'task' AND note_type = 'rejection'`).Scan(&noteCount))
	require.Equal(t, 1, noteCount)
	require.NoError(t, db.QueryRow(`SELECT COUNT(*) FROM task_history`).Scan(&thCount))
	require.Zero(t, thCount)
}

func b117CompleteTaskWithIndexer(t *testing.T, indexErr error) *services.TransitionResult {
	t.Helper()
	ctx := context.Background()
	fixture := newProgressCoherencyFixture(t, "active", "active", 0)
	taskID := insertProgressTask(t, fixture.db, fixture.featureID, "todo")
	var logs bytes.Buffer
	previous := slog.Default()
	slog.SetDefault(slog.New(slog.NewJSONHandler(&logs, &slog.HandlerOptions{Level: slog.LevelWarn})))
	t.Cleanup(func() { slog.SetDefault(previous) })
	calls := map[models.EntityType]int64{}
	fixture.services.TaskService.SetSearchIndexer(b117TaskIndexer(func(entityType models.EntityType, id int64) error {
		require.NotContains(t, calls, entityType)
		calls[entityType] = id
		b117AssertTaskCompletionCommitted(t, fixture, taskID)
		if entityType == models.EntityTypeTask {
			return indexErr
		}
		return nil
	}))
	result, err := fixture.services.TaskService.TransitionStatus(ctx, "T-E01-F01-001", "completed", services.TransitionOptions{
		Force: true, Reason: "B117 forced completion",
	})
	require.NoError(t, err)
	require.True(t, result.Transitioned)
	require.Equal(t, "todo", result.FromStatus)
	require.Equal(t, "completed", result.ToStatus)
	require.Equal(t, map[models.EntityType]int64{
		models.EntityTypeTask:    taskID,
		models.EntityTypeFeature: fixture.featureID,
		models.EntityTypeEpic:    fixture.epicID,
	}, calls)
	b117AssertTaskCompletionCommitted(t, fixture, taskID)
	b117AssertIndexWarning(t, &logs, taskID, indexErr)
	return result
}

func b117AssertTaskCompletionCommitted(t *testing.T, fixture *progressCoherencyFixture, taskID int64) {
	t.Helper()
	require.Equal(t, "completed", entityStatus(t, fixture.db, "tasks", taskID))
	require.Equal(t, "completed", entityStatus(t, fixture.db, "features", fixture.featureID))
	require.Equal(t, "completed", entityStatus(t, fixture.db, "epics", fixture.epicID))
	require.Equal(t, 100.0, featureProgress(t, fixture.db, fixture.featureID))
	require.Zero(t, rowCount(t, fixture.db, "task_history", "task_id = ?", taskID))
	require.Equal(t, 1, rowCount(t, fixture.db, "entity_history", "entity_type = 'task' AND entity_id = ? AND forced = 1", taskID))
	require.Equal(t, 1, rowCount(t, fixture.db, "entity_notes", "entity_type = 'task' AND entity_id = ? AND note_type = 'rejection'", taskID))
}

func b117AssertIndexWarning(t *testing.T, logs *bytes.Buffer, taskID int64, indexErr error) {
	t.Helper()
	if indexErr == nil {
		require.Empty(t, logs.String())
		return
	}
	var warning map[string]any
	require.NoError(t, json.Unmarshal(logs.Bytes(), &warning))
	require.Equal(t, "WARN", warning["level"])
	require.Equal(t, "search index update failed; rebuild the unified search index to recover", warning["msg"])
	require.Equal(t, "task", warning["entity_type"])
	require.Equal(t, float64(taskID), warning["entity_id"])
	require.Equal(t, indexErr.Error(), warning["error"])
}

func TestB117C08TransitionFailuresSkipIndexAndRollBack(t *testing.T) {
	for _, failure := range []string{"transition", "aggregate", "commit"} {
		t.Run(failure, func(t *testing.T) {
			fixture := newProgressCoherencyFixture(t, "active", "active", 0)
			taskID := insertProgressTask(t, fixture.db, fixture.featureID, "todo")
			fixture.services.TaskService.SetSearchIndexer(b117TaskIndexer(func(models.EntityType, int64) error {
				t.Fatal("index invoked after a failed mutation")
				return nil
			}))
			cause := b117InjectTransitionFailure(t, fixture, failure)
			result, err := fixture.services.TaskService.TransitionStatus(context.Background(), "T-E01-F01-001", "completed",
				services.TransitionOptions{Force: true, Reason: "must roll back"})
			require.Nil(t, result)
			require.ErrorContains(t, err, cause)
			if failure == "aggregate" {
				require.ErrorIs(t, err, errInjectedAggregateFailure)
			}
			b117AssertUnchangedProgress(t, fixture, taskID, "todo", "active", 0)
		})
	}
	b117witness.Record(t, "C08.TransitionFailuresSkipIndexAndRollBack")
}

func b117InjectTransitionFailure(t *testing.T, fixture *progressCoherencyFixture, failure string) string {
	t.Helper()
	switch failure {
	case "transition":
		_, err := fixture.db.Exec(`CREATE TRIGGER b117_transition_abort BEFORE INSERT ON entity_history
			WHEN new.entity_type='task' BEGIN SELECT RAISE(ABORT, 'B117 transition fault'); END`)
		require.NoError(t, err)
		return "B117 transition fault"
	case "aggregate":
		fixture.injectAggregateFailure(failEpicRead)
		return errInjectedAggregateFailure.Error()
	default:
		_, err := fixture.db.Exec(`CREATE TABLE b117_commit_fault (
			task_id INTEGER REFERENCES tasks(id) DEFERRABLE INITIALLY DEFERRED);
			CREATE TRIGGER b117_task_commit_abort AFTER UPDATE OF status ON tasks BEGIN
				INSERT INTO b117_commit_fault VALUES (-1);
			END`)
		require.NoError(t, err)
		return "failed to commit task aggregate transaction"
	}
}

func b117AssertUnchangedProgress(t *testing.T, fixture *progressCoherencyFixture, taskID int64, taskStatus, parentStatus string, progress float64) {
	t.Helper()
	require.Equal(t, taskStatus, entityStatus(t, fixture.db, "tasks", taskID))
	require.Equal(t, parentStatus, entityStatus(t, fixture.db, "features", fixture.featureID))
	require.Equal(t, parentStatus, entityStatus(t, fixture.db, "epics", fixture.epicID))
	require.Equal(t, progress, featureProgress(t, fixture.db, fixture.featureID))
	for _, table := range []string{"task_history", "entity_history", "entity_notes", "advance_guard_consumptions"} {
		require.Zero(t, rowCount(t, fixture.db, table, "1 = 1"), "%s", table)
	}
}

func TestB117C08SameTargetStillRefreshesIndex(t *testing.T) {
	fixture := newProgressCoherencyFixture(t, "active", "active", 0)
	taskID := insertProgressTask(t, fixture.db, fixture.featureID, "todo")
	calls := 0
	fixture.services.TaskService.SetSearchIndexer(b117TaskIndexer(func(entityType models.EntityType, id int64) error {
		calls++
		require.Equal(t, models.EntityTypeTask, entityType)
		require.Equal(t, taskID, id)
		return nil
	}))
	result, err := fixture.services.TaskService.TransitionStatus(context.Background(), "T-E01-F01-001", "todo",
		services.TransitionOptions{Force: true})
	require.NoError(t, err)
	require.False(t, result.Transitioned)
	require.Equal(t, "todo", result.ToStatus)
	require.Equal(t, 1, calls)
	b117AssertUnchangedProgress(t, fixture, taskID, "todo", "active", 0)
	b117witness.Record(t, "C08.SameTargetStillRefreshesIndex")
}
