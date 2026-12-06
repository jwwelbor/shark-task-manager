package services

import (
	"context"
	"database/sql"
	"fmt"
	"path/filepath"
	"strings"

	"github.com/jwwelbor/shark-task-manager/internal/keys"
	"github.com/jwwelbor/shark-task-manager/internal/models"
)

// DeleteFeature deletes a feature by key.
//
// Parameters:
//   - ctx: context for cancellation and timeout
//   - key: feature key (e.g., "E07-F01")
//
// Returns an error if the feature is not found or cannot be deleted.
func (s *FeatureService) DeleteFeature(ctx context.Context, key string) error {
	feature, err := s.repo.GetByKey(ctx, key)
	if err != nil {
		return fmt.Errorf("failed to get feature %s: %w", key, err)
	}
	if feature == nil {
		return fmt.Errorf("feature not found: %s", key)
	}

	if s.aggregateCoordinator != nil {
		if err := s.deleteFeatureWithAggregates(ctx, key, feature); err != nil {
			return err
		}
	} else if err := s.repo.Delete(ctx, feature.ID); err != nil {
		return fmt.Errorf("failed to delete feature %s: %w", key, err)
	}
	if err := removeEntityFromIndexIfConfigured(ctx, s.searchIndexer, models.EntityTypeFeature, feature.ID); err != nil {
		return err
	}

	return nil
}

func (s *FeatureService) deleteFeatureWithAggregates(ctx context.Context, key string, feature *models.Feature) error {
	txRepo, ok := s.repo.(featureAggregateTxRepository)
	if !ok {
		return fmt.Errorf("feature repository does not support aggregate transactions")
	}
	tx, err := txRepo.BeginTx(ctx)
	if err != nil {
		return fmt.Errorf("failed to begin feature aggregate transaction: %w", err)
	}
	defer rollbackAfterAggregateMutation(tx)
	if err := txRepo.DeleteWithTx(ctx, tx, feature.ID); err != nil {
		return fmt.Errorf("failed to delete feature %s: %w", key, err)
	}
	if err := s.aggregateCoordinator.RefreshEpicStatus(ctx, tx, feature.EpicID, cascadeTrigger{
		triggerKey: feature.Key, triggerKind: "deletion", triggerType: models.EntityTypeFeature, startLeg: cascadeLegEpic, epicID: feature.EpicID,
	}); err != nil {
		return fmt.Errorf("failed to maintain epic aggregate: %w", err)
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("failed to commit feature aggregate transaction: %w", err)
	}
	return nil
}

// resolveFeatureCustomKey normalizes a caller-supplied custom feature key and
// verifies it names the epic the feature is actually being created under
// (B063 BLOCKER-1). A bare suffix ("F07") is derived against epicKey; a full
// key ("E01-F07") naming a *different* epic is rejected rather than silently
// squatting a globally-unique features.key row that the named epic's own
// auto-generation will collide with later.
func resolveFeatureCustomKey(customKey, epicKey string) (string, error) {
	trimmed := strings.ToUpper(strings.TrimSpace(customKey))

	if keys.IsFeatureKeySuffix(trimmed) {
		return epicKey + "-" + trimmed, nil
	}

	if keys.IsFeatureKey(trimmed) {
		parentEpic, _, err := keys.ParseFeatureKey(trimmed)
		if err != nil {
			return "", fmt.Errorf("invalid feature key %q: %w", customKey, err)
		}
		if parentEpic != epicKey {
			return "", fmt.Errorf("feature key %q does not belong to epic %q", trimmed, epicKey)
		}
		return trimmed, nil
	}

	return "", fmt.Errorf("%w: %q; expected format F## or %s-F## (e.g. F07 or %s-F07)", ErrInvalidFeatureCustomKey, customKey, epicKey, epicKey)
}

// nextFeatureKey generates the next available feature key (E##-F##) for a given epic.
func (s *FeatureService) nextFeatureKey(ctx context.Context, epicID int64, epicKey string) (string, error) {
	features, err := s.repo.ListByEpic(ctx, epicID)
	if err != nil {
		return "", fmt.Errorf("failed to list features for epic %s: %w", epicKey, err)
	}

	maxNum := 0
	for _, f := range features {
		// Parse feature number from key like "E07-F03"
		var num int
		if _, err := fmt.Sscanf(f.Key, epicKey+"-F%d", &num); err == nil {
			if num > maxNum {
				maxNum = num
			}
		}
	}
	return fmt.Sprintf("%s-F%02d", epicKey, maxNum+1), nil
}

// suggestNextFeatureKey returns the next available feature key for use in
// duplicate-key error messages, or the empty string if it could not be
// computed. Best-effort: a failure here must not mask the original
// duplicate-key error (B063).
func (s *FeatureService) suggestNextFeatureKey(ctx context.Context, epicID int64, epicKey string) string {
	next, err := s.nextFeatureKey(ctx, epicID, epicKey)
	if err != nil {
		return ""
	}
	return next
}

// resolveFeatureFilePath checks for file path collisions and handles force reassignment.
// currentFeatureKey is the key of the feature being updated (nil for new features).
func (s *FeatureService) resolveFeatureFilePath(ctx context.Context, filePath *string, currentFeatureKey *string, force bool) error {
	if filePath == nil {
		return nil
	}

	fp := *filePath

	// Check if another feature claims this file
	existingFeature, err := s.repo.GetByFilePath(ctx, fp)
	if err != nil {
		return fmt.Errorf("failed to check feature file path collision: %w", err)
	}

	if existingFeature != nil {
		// If it's the same feature being updated, no collision
		if currentFeatureKey != nil && existingFeature.Key == *currentFeatureKey {
			return nil
		}
		if !force {
			return fmt.Errorf("file '%s' is already claimed by feature %s ('%s'). Use force to reassign",
				fp, existingFeature.Key, existingFeature.Title)
		}
		// Force: release the file from the existing feature
		if err := s.repo.UpdateFilePath(ctx, existingFeature.Key, nil); err != nil {
			return fmt.Errorf("failed to release file path from feature %s: %w", existingFeature.Key, err)
		}
	}

	return nil
}

// FeatureDisplayData holds all data needed to display a feature detail view.
// Populated by GetFeatureDisplayData from a single SQL query.
type FeatureDisplayData struct {
	Tasks           []*models.Task
	StatusBreakdown map[string]int
	RelatedDocs     []*models.Document
	Notes           []*models.EntityNote
	ContextData     *models.ContextData
	DirPath         string
	Filename        string
}

// featureTaskJSON is the JSON helper type for tasks in the feature_display_data view.
type featureTaskJSON struct {
	ID             int64   `json:"id"`
	Key            string  `json:"key"`
	Title          string  `json:"title"`
	Slug           *string `json:"slug"`
	Description    *string `json:"description"`
	Status         string  `json:"status"`
	AgentType      *string `json:"agent_type"`
	Priority       *int    `json:"priority"`
	ExecutionOrder *int    `json:"execution_order"`
	FilePath       *string `json:"file_path"`
	ContextData    *string `json:"context_data"`
	BlockedReason  *string `json:"blocked_reason"`
	BlockedAt      *string `json:"blocked_at"`
	CreatedAt      string  `json:"created_at"`
	UpdatedAt      string  `json:"updated_at"`
}

// featureTaskBreakdownJSON is the JSON helper for task status breakdown rows.
type featureTaskBreakdownJSON struct {
	Status string `json:"status"`
	Count  int    `json:"cnt"`
}

// GetFeatureDisplayData fetches all data needed to display a feature in a single SQL query
// via the feature_display_data view. This reduces round-trips from ~5 to 1, critical for
// Turso cloud databases where each round-trip costs ~150-200ms.
func (s *FeatureService) GetFeatureDisplayData(ctx context.Context, feature *models.Feature, projectRoot string) (*FeatureDisplayData, error) {
	result := &FeatureDisplayData{
		Tasks:           make([]*models.Task, 0),
		StatusBreakdown: make(map[string]int),
		RelatedDocs:     make([]*models.Document, 0),
		Notes:           make([]*models.EntityNote, 0),
	}

	// Resolve feature path without re-fetching
	relPath := s.ResolveFeaturePathFromFeature(feature, projectRoot)
	if relPath != "" {
		result.DirPath = filepath.Dir(relPath) + "/"
		result.Filename = filepath.Base(relPath)
	}

	// Single query via the feature_display_data view
	raw, err := s.repo.GetFeatureDisplayDataRaw(ctx, feature.ID)
	if err != nil {
		return nil, fmt.Errorf("failed to get display data for feature %s: %w", feature.Key, err)
	}

	if err := populateFeatureDisplayTasks(result, feature, raw.TasksJSON); err != nil {
		return nil, err
	}
	// Unmarshal task status breakdown
	breakdownRaw, err := unmarshalJSONArray[featureTaskBreakdownJSON](raw.TaskBreakdownJSON)
	if err != nil {
		return nil, fmt.Errorf("failed to unmarshal task breakdown for feature %s: %w", feature.Key, err)
	}
	for _, b := range breakdownRaw {
		result.StatusBreakdown[b.Status] = b.Count
	}

	if err := populateFeatureDisplayDocuments(result, feature, raw.DocumentsJSON, raw.NotesJSON); err != nil {
		return nil, err
	}
	populateFeatureDisplayContext(result, feature)

	return result, nil
}

func populateFeatureDisplayTasks(result *FeatureDisplayData, feature *models.Feature, tasksJSON string) error {
	// Unmarshal tasks
	tasksRaw, err := unmarshalJSONArray[featureTaskJSON](tasksJSON)
	if err != nil {
		return fmt.Errorf("failed to unmarshal tasks for feature %s: %w", feature.Key, err)
	}
	for _, tj := range tasksRaw {
		task := &models.Task{BaseEntity: models.BaseEntity{ID: tj.ID,
			Key:   tj.Key,
			Title: tj.Title,

			Slug:        tj.Slug,
			Description: tj.Description,

			FilePath: tj.FilePath,

			ContextData: tj.ContextData}, Status: models.TaskStatus(tj.Status),
			FeatureID: feature.ID,

			AgentType: tj.AgentType,

			BlockedReason:  tj.BlockedReason,
			ExecutionOrder: tj.ExecutionOrder,
		}
		if tj.Priority != nil {
			task.Priority = *tj.Priority
		}
		result.Tasks = append(result.Tasks, task)
	}

	return nil
}

func populateFeatureDisplayDocuments(result *FeatureDisplayData, feature *models.Feature, documentsJSON, notesJSON string) error {
	// Unmarshal related documents (reuse documentJSON from epic_service.go — same package)
	docsRaw, err := unmarshalJSONArray[documentJSON](documentsJSON)
	if err != nil {
		return fmt.Errorf("failed to unmarshal documents for feature %s: %w", feature.Key, err)
	}
	for _, d := range docsRaw {
		result.RelatedDocs = append(result.RelatedDocs, &models.Document{
			ID:       d.ID,
			Title:    d.Title,
			FilePath: d.FilePath,
		})
	}

	// Unmarshal notes (reuse noteJSON from epic_service.go — same package)
	notesRaw, err := unmarshalJSONArray[noteJSON](notesJSON)
	if err != nil {
		return fmt.Errorf("failed to unmarshal notes for feature %s: %w", feature.Key, err)
	}
	for _, n := range notesRaw {
		result.Notes = append(result.Notes, &models.EntityNote{
			ID:         n.ID,
			EntityType: models.EntityTypeFeature,
			EntityID:   feature.ID,
			NoteType:   models.NoteType(n.NoteType),
			Content:    n.Content,
			CreatedBy:  n.CreatedBy,
			Metadata:   n.Metadata,
		})
	}

	return nil
}

func populateFeatureDisplayContext(result *FeatureDisplayData, feature *models.Feature) {
	// Parse context data from feature's stored context_data column
	if feature.ContextData != nil && *feature.ContextData != "" {
		cd, parseErr := models.FromJSON(*feature.ContextData)
		if parseErr == nil {
			result.ContextData = cd
		}
	}
}

// ============================================================
// featureCascadeReadAdapter — adapts FeatureRepository to CascadeFeatureRepo
// ============================================================

// featureCascadeReadAdapter wraps FeatureRepository and satisfies CascadeFeatureRepo.
// When a FeatureService cascade starts at cascadeLegEpic, the cascade helper still
// calls featureRepo.GetByID once to obtain feature.EpicID, but never calls
// GetByIDTx or UpdateStatusTx on the feature itself (those are only reachable when
// featureNeedsReopen is true, which requires startLeg == cascadeLegFeature).
// The Tx stubs are therefore unreachable in practice; they exist only to satisfy the
// CascadeFeatureRepo interface.
type featureCascadeReadAdapter struct {
	repo FeatureRepository
}

func (a *featureCascadeReadAdapter) GetByID(ctx context.Context, id int64) (*models.Feature, error) {
	return a.repo.GetByID(ctx, id)
}

// GetByIDTx is unreachable for cascadeLegEpic triggers but is required by the
// CascadeFeatureRepo interface. Delegates to the non-Tx variant.
func (a *featureCascadeReadAdapter) GetByIDTx(ctx context.Context, _ *sql.Tx, id int64) (*models.Feature, error) {
	return a.repo.GetByID(ctx, id)
}

// UpdateStatusTx is unreachable for cascadeLegEpic triggers but is required by the
// CascadeFeatureRepo interface. Returns an error to make any accidental call visible.
func (a *featureCascadeReadAdapter) UpdateStatusTx(_ context.Context, _ *sql.Tx, _ int64, _ string, _ *string, _ *string) error {
	return fmt.Errorf("featureCascadeReadAdapter.UpdateStatusTx: unreachable for cascadeLegEpic triggers")
}
