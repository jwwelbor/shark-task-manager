package db

import (
	"database/sql"
	"encoding/json"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func insertRejectionNoteJSON(t *testing.T, d *sql.DB, tid int64, content string, meta map[string]any) int64 {
	t.Helper()
	raw, err := json.Marshal(meta)
	require.NoError(t, err)
	res, err := d.Exec(`INSERT INTO entity_notes (entity_type, entity_id, note_type, content, metadata) VALUES ('task', ?, 'rejection', ?, ?)`, tid, content, string(raw))
	require.NoError(t, err)
	id, err := res.LastInsertId()
	require.NoError(t, err)
	return id
}

func readRejectionNoteMeta(t *testing.T, d *sql.DB, noteID int64) map[string]any {
	t.Helper()
	var raw string
	require.NoError(t, d.QueryRow(`SELECT metadata FROM entity_notes WHERE id=?`, noteID).Scan(&raw))
	var out map[string]any
	require.NoError(t, json.Unmarshal([]byte(raw), &out))
	return out
}

func TestReconcile_RemapsPermutedRejectionNoteHistoryIDAndProtectsLegacyIDs(t *testing.T) {
	d, tid := openFreshV37R6Task(t, openRawTempSQLite, "development")

	seedEH(t, d, tid, []ehSeed{
		{fromStatus: ns("draft"), toStatus: "review", changedAt: "2026-12-22 10:00:02"},
		{fromStatus: ns("review"), toStatus: "development", changedAt: "2026-12-22 10:00:03"},
	})
	var ehFirstID, ehRejID int64
	require.NoError(t, d.QueryRow(`SELECT id FROM entity_history WHERE entity_type='task' AND entity_id=? AND from_status='draft' AND to_status='review'`, tid).Scan(&ehFirstID))
	require.NoError(t, d.QueryRow(`SELECT id FROM entity_history WHERE entity_type='task' AND entity_id=? AND from_status='review' AND to_status='development'`, tid).Scan(&ehRejID))

	liveNoteID := insertRejectionNoteJSON(t, d, tid, "live note", map[string]any{
		"history_id": ehRejID, "from_status": "review", "to_status": "development", "document_path": "docs/review/notes.md",
	})
	zeroNoteID := insertRejectionNoteJSON(t, d, tid, "legacy zero", map[string]any{
		"history_id": 0, "from_status": "review", "to_status": "development",
	})
	collideNoteID := insertRejectionNoteJSON(t, d, tid, "legacy collide", map[string]any{
		"history_id": ehFirstID, "from_status": "qa", "to_status": "blocked",
	})

	// Backfill an earlier task_history-only creation row (10:00:01) to force ID permutation.
	seedTH(t, d, tid, []thSeed{{newStatus: "draft", timestamp: "2026-12-22 10:00:01"}})
	inserted, err := BackfillTaskHistoryToEntityHistory(d)
	require.NoError(t, err)
	assert.Equal(t, int64(1), inserted)

	var newRejID int64
	require.NoError(t, d.QueryRow(`SELECT id FROM entity_history WHERE entity_type='task' AND entity_id=? AND from_status='review' AND to_status='development'`, tid).Scan(&newRejID))
	require.NotEqual(t, ehRejID, newRejID, "test precondition: permutation must move rejection row id")

	gotLive := readRejectionNoteMeta(t, d, liveNoteID)
	assert.Equal(t, float64(newRejID), gotLive["history_id"])
	assert.Equal(t, "review", gotLive["from_status"])
	assert.Equal(t, "development", gotLive["to_status"])
	assert.Equal(t, "docs/review/notes.md", gotLive["document_path"])

	assert.Equal(t, float64(0), readRejectionNoteMeta(t, d, zeroNoteID)["history_id"])
	assert.Equal(t, float64(ehFirstID), readRejectionNoteMeta(t, d, collideNoteID)["history_id"])
}
