package note

import (
	"context"
	"fmt"
	"strings"

	"github.com/jwwelbor/shark-task-manager/internal/models"
	"github.com/jwwelbor/shark-task-manager/internal/repository/repoerr"
)

// Search searches for notes across entities containing the query string.
// When entityType is nil, searches across ALL entity types.
// For task entity type, supports filtering by epicKey and featureKey via joins.
func (r *EntityNoteRepository) Search(ctx context.Context, query string, noteTypes []string, entityType *models.EntityType, epicKey string, featureKey string) ([]*models.EntityNote, error) {
	sqlQuery, args := buildNoteSearchQuery(query, noteTypes, entityType, epicKey, featureKey, "", "")
	return r.queryAndScanNotes(ctx, sqlQuery, args)
}

// SearchWithTimePeriod searches for notes with optional time period filtering.
// since: filter notes created after this timestamp (YYYY-MM-DD format, optional)
// until: filter notes created before this timestamp (YYYY-MM-DD format, optional)
func (r *EntityNoteRepository) SearchWithTimePeriod(ctx context.Context, query string, noteTypes []string, epicKey string, featureKey string, since string, until string) ([]*models.EntityNote, error) {
	sqlQuery, args := buildNoteSearchQuery(query, noteTypes, nil, epicKey, featureKey, since, until)
	return r.queryAndScanNotes(ctx, sqlQuery, args)
}

func buildNoteSearchQuery(query string, noteTypes []string, entityType *models.EntityType, epicKey, featureKey, since, until string) (string, []interface{}) {
	var sqlQuery string
	args := []interface{}{"%" + query + "%"}

	if epicKey != "" || featureKey != "" {
		sqlQuery = `
			SELECT en.id, en.entity_type, en.entity_id, en.note_type, en.content, en.created_by, en.metadata, en.created_at
			FROM entity_notes AS en
			INNER JOIN tasks AS t ON en.entity_id = t.id AND en.entity_type = 'task'
			INNER JOIN features AS f ON t.feature_id = f.id
			INNER JOIN epics AS e ON f.epic_id = e.id
			WHERE en.content LIKE ?
		`
		if epicKey != "" {
			sqlQuery += " AND e.key = ?"
			args = append(args, epicKey)
		}
		if featureKey != "" {
			sqlQuery += " AND f.key = ?"
			args = append(args, featureKey)
		}
	} else {
		sqlQuery = `
			SELECT id, entity_type, entity_id, note_type, content, created_by, metadata, created_at
			FROM entity_notes AS en
			WHERE en.content LIKE ?
		`
		if entityType != nil {
			sqlQuery += " AND en.entity_type = ?"
			args = append(args, *entityType)
		}
	}

	if len(noteTypes) > 0 {
		placeholders := make([]string, len(noteTypes))
		for i, noteType := range noteTypes {
			placeholders[i] = "?"
			args = append(args, noteType)
		}
		sqlQuery += fmt.Sprintf(" AND en.note_type IN (%s)", strings.Join(placeholders, ","))
	}
	if since != "" {
		sqlQuery += " AND en.created_at >= ?"
		args = append(args, since+" 00:00:00")
	}
	if until != "" {
		sqlQuery += " AND en.created_at <= ?"
		args = append(args, until+" 23:59:59")
	}
	sqlQuery += " ORDER BY en.created_at DESC"
	return sqlQuery, args
}

func (r *EntityNoteRepository) queryAndScanNotes(ctx context.Context, sqlQuery string, args []interface{}) ([]*models.EntityNote, error) {
	rows, err := r.db.QueryContext(ctx, sqlQuery, args...)
	if err != nil {
		return nil, fmt.Errorf("failed to search entity notes: %w: %w", repoerr.ErrDatabaseFailure, err)
	}
	defer rows.Close()

	var notes []*models.EntityNote
	for rows.Next() {
		note := &models.EntityNote{}
		if err := rows.Scan(
			&note.ID,
			&note.EntityType,
			&note.EntityID,
			&note.NoteType,
			&note.Content,
			&note.CreatedBy,
			&note.Metadata,
			&note.CreatedAt,
		); err != nil {
			return nil, fmt.Errorf("failed to scan entity note: %w: %w", repoerr.ErrDatabaseFailure, err)
		}
		notes = append(notes, note)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("error iterating search results: %w: %w", repoerr.ErrDatabaseFailure, err)
	}
	return notes, nil
}
