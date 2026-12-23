package templateenrich

import (
	"context"
	"database/sql"
	"fmt"

	"github.com/jwwelbor/shark-task-manager/internal/config"
	"github.com/jwwelbor/shark-task-manager/internal/repository/dbconn"
)

const taskEnrichmentQuery = `
SELECT
    COALESCE(
        (SELECT from_status FROM entity_history
         WHERE entity_type = 'task' AND entity_id = t.id
         ORDER BY id DESC LIMIT 1),
        ''
    ) AS previous_status,
    COALESCE(f.title, '') AS parent_title,
    COALESCE(e.title, '') AS grandparent_title,
    COALESCE(
        (SELECT content FROM entity_notes
         WHERE entity_type = 'task' AND entity_id = t.id
         ORDER BY created_at DESC LIMIT 1),
        ''
    ) AS latest_note_content,
    COALESCE(
        (SELECT note_type FROM entity_notes
         WHERE entity_type = 'task' AND entity_id = t.id
         ORDER BY created_at DESC LIMIT 1),
        ''
    ) AS latest_note_type,
    (SELECT COUNT(*) FROM entity_notes
     WHERE entity_type = 'task' AND entity_id = t.id
    ) AS notes_count,
    (SELECT COUNT(*) FROM entity_notes
     WHERE entity_type = 'task' AND entity_id = t.id
     AND note_type = 'rejection'
    ) AS rejection_count,
    (SELECT COUNT(*) FROM tasks
     WHERE feature_id = t.feature_id
    ) AS sibling_total,
    (SELECT COUNT(*) FROM tasks
     WHERE feature_id = t.feature_id AND status = 'completed'
    ) AS sibling_completed,
    (SELECT COUNT(*) FROM tasks
     WHERE feature_id = t.feature_id AND status = 'blocked'
    ) AS sibling_blocked,
    COALESCE(f.context_data, '') AS parent_context_data
FROM tasks t
LEFT JOIN features f ON t.feature_id = f.id
LEFT JOIN epics e ON f.epic_id = e.id
WHERE t.id = ?`

const featureEnrichmentQuery = `
SELECT
    '' AS previous_status,
    COALESCE(e.title, '') AS parent_title,
    '' AS grandparent_title,
    COALESCE(
        (SELECT content FROM entity_notes
         WHERE entity_type = 'feature' AND entity_id = f.id
         ORDER BY created_at DESC LIMIT 1),
        ''
    ) AS latest_note_content,
    COALESCE(
        (SELECT note_type FROM entity_notes
         WHERE entity_type = 'feature' AND entity_id = f.id
         ORDER BY created_at DESC LIMIT 1),
        ''
    ) AS latest_note_type,
    (SELECT COUNT(*) FROM entity_notes
     WHERE entity_type = 'feature' AND entity_id = f.id
    ) AS notes_count,
    (SELECT COUNT(*) FROM entity_notes
     WHERE entity_type = 'feature' AND entity_id = f.id
     AND note_type = 'rejection'
    ) AS rejection_count,
    (SELECT COUNT(*) FROM tasks WHERE feature_id = f.id) AS sibling_total,
    (SELECT COUNT(*) FROM tasks
     WHERE feature_id = f.id AND status = 'completed'
    ) AS sibling_completed,
    (SELECT COUNT(*) FROM tasks
     WHERE feature_id = f.id AND status = 'blocked'
    ) AS sibling_blocked,
    '' AS parent_context_data
FROM features f
LEFT JOIN epics e ON f.epic_id = e.id
WHERE f.id = ?`

const epicEnrichmentQuery = `
SELECT
    '' AS previous_status,
    '' AS parent_title,
    '' AS grandparent_title,
    COALESCE(
        (SELECT content FROM entity_notes
         WHERE entity_type = 'epic' AND entity_id = e.id
         ORDER BY created_at DESC LIMIT 1),
        ''
    ) AS latest_note_content,
    COALESCE(
        (SELECT note_type FROM entity_notes
         WHERE entity_type = 'epic' AND entity_id = e.id
         ORDER BY created_at DESC LIMIT 1),
        ''
    ) AS latest_note_type,
    (SELECT COUNT(*) FROM entity_notes
     WHERE entity_type = 'epic' AND entity_id = e.id
    ) AS notes_count,
    (SELECT COUNT(*) FROM entity_notes
     WHERE entity_type = 'epic' AND entity_id = e.id
     AND note_type = 'rejection'
    ) AS rejection_count,
    (SELECT COUNT(*) FROM features WHERE epic_id = e.id) AS sibling_total,
    (SELECT COUNT(*) FROM features
     WHERE epic_id = e.id AND status = 'completed'
    ) AS sibling_completed,
    (SELECT COUNT(*) FROM features
     WHERE epic_id = e.id AND status = 'blocked'
    ) AS sibling_blocked,
    '' AS parent_context_data
FROM epics e
WHERE e.id = ?`

// TemplateEnrichmentRepository provides consolidated enrichment data
// for template variable population via single-query lookups.
type TemplateEnrichmentRepository struct {
	db *dbconn.DB
}

// NewTemplateEnrichmentRepository creates a new TemplateEnrichmentRepository.
func NewTemplateEnrichmentRepository(db *dbconn.DB) *TemplateEnrichmentRepository {
	return &TemplateEnrichmentRepository{db: db}
}

func (r *TemplateEnrichmentRepository) queryEnrichment(
	ctx context.Context,
	query string,
	entityType string,
	entityID int64,
) (*config.TemplateEnrichmentData, error) {
	data := &config.TemplateEnrichmentData{}
	err := r.db.QueryRowContext(ctx, query, entityID).Scan(
		&data.PreviousStatus,
		&data.ParentTitle,
		&data.GrandparentTitle,
		&data.LatestNoteContent,
		&data.LatestNoteType,
		&data.NotesCount,
		&data.RejectionCount,
		&data.SiblingTotal,
		&data.SiblingCompleted,
		&data.SiblingBlocked,
		&data.ParentContextData,
	)
	if err == sql.ErrNoRows {
		return &config.TemplateEnrichmentData{}, nil
	}
	if err != nil {
		return nil, fmt.Errorf("failed to get %s enrichment for %s %d: %w", entityType, entityType, entityID, err)
	}

	return data, nil
}

// GetTaskEnrichment fetches all enrichment data for a task in a single query.
// Returns a zero-valued struct (not an error) if the task ID does not exist.
func (r *TemplateEnrichmentRepository) GetTaskEnrichment(ctx context.Context, taskID int64) (*config.TemplateEnrichmentData, error) {
	return r.queryEnrichment(ctx, taskEnrichmentQuery, "task", taskID)
}

// GetFeatureEnrichment fetches all enrichment data for a feature in a single query.
// Returns a zero-valued struct (not an error) if the feature ID does not exist.
func (r *TemplateEnrichmentRepository) GetFeatureEnrichment(ctx context.Context, featureID int64) (*config.TemplateEnrichmentData, error) {
	return r.queryEnrichment(ctx, featureEnrichmentQuery, "feature", featureID)
}

// GetEpicEnrichment fetches all enrichment data for an epic in a single query.
// Returns a zero-valued struct (not an error) if the epic ID does not exist.
func (r *TemplateEnrichmentRepository) GetEpicEnrichment(ctx context.Context, epicID int64) (*config.TemplateEnrichmentData, error) {
	return r.queryEnrichment(ctx, epicEnrichmentQuery, "epic", epicID)
}
