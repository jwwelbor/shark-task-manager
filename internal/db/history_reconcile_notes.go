package db

import (
	"database/sql"
	"encoding/json"
	"fmt"
	"strings"
)

type permutedEHRow struct {
	newID    int64
	normFrom string
	toStatus string
}

type rejectionNoteMetaPrefix struct {
	HistoryID  int64  `json:"history_id"`
	FromStatus string `json:"from_status"`
	ToStatus   string `json:"to_status"`
}

type noteMetadataUpdate struct {
	noteID   int64
	metadata string
}

func buildPermutedEHMap(sorted []ehOrderRow, origIDs []int64) map[int64]permutedEHRow {
	moved := make(map[int64]permutedEHRow)
	for i, r := range sorted {
		if r.id == origIDs[i] {
			continue
		}
		moved[r.id] = permutedEHRow{
			newID:    origIDs[i],
			normFrom: r.normFrom,
			toStatus: r.toStatus,
		}
	}
	return moved
}

func remapOneNoteMetadata(rawMeta string, moved map[int64]permutedEHRow) (string, bool) {
	var meta rejectionNoteMetaPrefix
	if err := json.Unmarshal([]byte(rawMeta), &meta); err != nil || meta.HistoryID <= 0 {
		return "", false
	}
	perm, ok := moved[meta.HistoryID]
	if !ok {
		return "", false
	}
	// Collision guard: legacy pre-F02 notes may hold a task_history.id that
	// numerically matches a permuted entity_history.id. Require matching
	// (from_status, to_status) before rewriting history_id.
	if strings.TrimSpace(meta.FromStatus) != perm.normFrom || meta.ToStatus != perm.toStatus {
		return "", false
	}
	var obj map[string]any
	if err := json.Unmarshal([]byte(rawMeta), &obj); err != nil {
		return "", false
	}
	obj["history_id"] = perm.newID
	updated, err := json.Marshal(obj)
	if err != nil {
		return "", false
	}
	return string(updated), true
}

func collectTaskRejectionNoteUpdates(tx *sql.Tx, taskID int64, moved map[int64]permutedEHRow) ([]noteMetadataUpdate, error) {
	rows, err := tx.Query(`
		SELECT id, metadata
		FROM entity_notes
		WHERE entity_type = 'task' AND entity_id = ? AND note_type = 'rejection'
		  AND metadata IS NOT NULL AND metadata != ''
	`, taskID)
	if err != nil {
		if strings.Contains(strings.ToLower(err.Error()), "no such table: entity_notes") {
			return nil, nil
		}
		return nil, fmt.Errorf("query rejection notes for task %d: %w", taskID, err)
	}
	defer func() { _ = rows.Close() }()

	var updates []noteMetadataUpdate
	for rows.Next() {
		var noteID int64
		var rawMeta string
		if err := rows.Scan(&noteID, &rawMeta); err != nil {
			return nil, fmt.Errorf("scan rejection note for task %d: %w", taskID, err)
		}
		updated, changed := remapOneNoteMetadata(rawMeta, moved)
		if !changed {
			continue
		}
		updates = append(updates, noteMetadataUpdate{noteID: noteID, metadata: updated})
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate rejection notes for task %d: %w", taskID, err)
	}
	return updates, nil
}

// remapTaskRejectionNoteHistoryIDs keeps entity_notes.metadata.history_id
// aligned after applyIDPermutation rewrites entity_history.id values for a task.
func remapTaskRejectionNoteHistoryIDs(tx *sql.Tx, taskID int64, sorted []ehOrderRow, origIDs []int64) error {
	moved := buildPermutedEHMap(sorted, origIDs)
	if len(moved) == 0 {
		return nil
	}
	updates, err := collectTaskRejectionNoteUpdates(tx, taskID, moved)
	if err != nil {
		return err
	}
	for _, u := range updates {
		if _, err := tx.Exec(`UPDATE entity_notes SET metadata = ? WHERE id = ?`, u.metadata, u.noteID); err != nil {
			return fmt.Errorf("remap history_id on entity_note %d for task %d: %w", u.noteID, taskID, err)
		}
	}
	return nil
}
