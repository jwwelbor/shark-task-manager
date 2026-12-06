package services

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"path/filepath"
	"strings"

	"github.com/jwwelbor/shark-task-manager/internal/keys"
	"github.com/jwwelbor/shark-task-manager/internal/models"
	"github.com/jwwelbor/shark-task-manager/internal/utils"
	"github.com/jwwelbor/shark-task-manager/internal/workflow"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/trace"
)

// GetProgress retrieves progress metrics for a feature.
// Computes both weighted progress (using workflow config progress weights)
// and completion progress (raw task completion percentage).
// All progress calculation is done in the service layer using the progress package.
func (s *FeatureService) GetProgress(ctx context.Context, key string) (*FeatureProgressInfo, error) {
	ctx, span := s.getTracer().Start(ctx, "FeatureService.GetProgress",
		trace.WithAttributes(attribute.String("feature.key", key)),
	)
	defer span.End()

	info, err := s.getProgressService().GetProgress(ctx, key)
	if err != nil {
		return nil, recordSpanError(span, err)
	}
	return info, nil
}

// RecalculateAndSetProgress recalculates the cached progress_pct for a feature
// and persists it. Automatically sets feature status to "completed" when weighted
// progress reaches 100% (all tasks completed).
func (s *FeatureService) RecalculateAndSetProgress(ctx context.Context, featureID int64) error {
	if s.aggregateCoordinator == nil {
		return s.getProgressService().RecalculateAndSetProgress(ctx, featureID)
	}
	txRepo, ok := s.repo.(featureAggregateTxRepository)
	if !ok {
		return fmt.Errorf("feature repository does not support aggregate transactions")
	}
	tx, err := txRepo.BeginTx(ctx)
	if err != nil {
		return fmt.Errorf("failed to begin feature progress transaction: %w", err)
	}
	defer rollbackAfterAggregateMutation(tx)
	if err := s.aggregateCoordinator.RefreshFeatureAndEpic(ctx, tx, featureID, cascadeTrigger{
		triggerKind: "progress_refresh", triggerType: models.EntityTypeFeature, startLeg: cascadeLegFeature, featureID: featureID,
	}); err != nil {
		return fmt.Errorf("failed to refresh feature progress: %w", err)
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("failed to commit feature progress: %w", err)
	}
	return nil
}

// RecalculateAndSetProgressByKey recalculates progress for a feature identified by key.
func (s *FeatureService) RecalculateAndSetProgressByKey(ctx context.Context, key string) error {
	if s.aggregateCoordinator == nil {
		return s.getProgressService().RecalculateAndSetProgressByKey(ctx, key)
	}
	feature, err := s.repo.GetByKey(ctx, key)
	if err != nil {
		return fmt.Errorf("failed to get feature %s: %w", key, err)
	}
	if feature == nil {
		return fmt.Errorf("feature not found: %s", key)
	}
	return s.RecalculateAndSetProgress(ctx, feature.ID)
}

// GetTaskCounts returns the total task count for each of the given feature IDs in a
// single batch query. This is used by the feature list command to avoid N+1 queries.
//
// Returns a map from featureID to count. Feature IDs with no tasks will have a count
// of zero (not included in the map; callers should treat missing keys as zero).
// Degrades gracefully if taskRepo is nil (returns empty map).
func (s *FeatureService) GetTaskCounts(ctx context.Context, featureIDs []int64) (map[int64]int, error) {
	return s.getProgressService().GetTaskCounts(ctx, featureIDs)
}

// GetHealth analyzes the health of a feature based on blocked tasks and approval age.
// Degrades gracefully if taskRepo is nil (returns healthy).
func (s *FeatureService) GetHealth(ctx context.Context, key string) (*FeatureHealthInfo, error) {
	return s.getProgressService().GetHealth(ctx, key)
}

// GetWorkBreakdown categorizes remaining work by responsibility using workflow config.
func (s *FeatureService) GetWorkBreakdown(ctx context.Context, key string) (*WorkBreakdown, error) {
	return s.getProgressService().GetWorkBreakdown(ctx, key)
}

// GetActionItems returns tasks requiring immediate attention for a feature.
// Groups tasks into awaiting_approval, blocked, and in_progress categories.
// Degrades gracefully if taskRepo is nil (returns empty result).
func (s *FeatureService) GetActionItems(ctx context.Context, key string) (*FeatureActionItems, error) {
	return s.getProgressService().GetActionItems(ctx, key)
}

// GetEnrichedTaskStatusBreakdown returns task status counts for a feature,
// enriched with workflow metadata (phase, color, order) from the task-level workflow.
// Returns a []workflow.StatusCount ordered by workflow phase.
func (s *FeatureService) GetEnrichedTaskStatusBreakdown(ctx context.Context, key string) ([]workflow.StatusCount, error) {
	return s.getProgressService().GetEnrichedTaskStatusBreakdown(ctx, key)
}

// GetTaskStatusBreakdownByFeatureID returns the enriched task status breakdown for a feature
// using its database ID directly, avoiding a redundant key-based lookup when the caller
// already has the feature loaded.
func (s *FeatureService) GetTaskStatusBreakdownByFeatureID(ctx context.Context, featureID int64) ([]workflow.StatusCount, error) {
	return s.getProgressService().GetTaskStatusBreakdownByFeatureID(ctx, featureID)
}

// ResolveFeaturePathFromFeature resolves the file path for a feature using an already-loaded
// feature model, avoiding a redundant key-based lookup when the caller already has the feature.
func (s *FeatureService) ResolveFeaturePathFromFeature(feature *models.Feature, projectRoot string) string {
	if feature == nil {
		return ""
	}
	if feature.FilePath != nil && *feature.FilePath != "" {
		return *feature.FilePath
	}
	// Construct default relative path using feature key
	// Feature key format: E07-F01, path: docs/plan/E07/E07-F01/feature.md
	parts := strings.SplitN(feature.Key, "-", 2)
	if len(parts) == 2 {
		return fmt.Sprintf("docs/plan/%s/%s/feature.md", parts[0], feature.Key)
	}
	return fmt.Sprintf("docs/plan/%s/feature.md", feature.Key)
}

// GetTaskStatusBreakdown returns the count of tasks per status for a feature.
func (s *FeatureService) GetTaskStatusBreakdown(ctx context.Context, key string) (map[string]int, error) {
	return s.getProgressService().GetTaskStatusBreakdown(ctx, key)
}

// CreateFeature creates a new feature under the specified epic.
//
// Parameters:
//   - ctx: context for cancellation and timeout
//   - input: feature creation parameters
//
// Returns the created feature.
func (s *FeatureService) CreateFeature(ctx context.Context, input CreateFeatureInput) (*models.Feature, error) {
	epic, epicKey, err := s.resolveCreateFeatureEpic(ctx, input)
	if err != nil {
		return nil, err
	}
	featureKey, err := s.resolveCreateFeatureKey(ctx, input, epic, epicKey)
	if err != nil {
		return nil, err
	}
	statusStr := strings.TrimSpace(input.Status)
	if statusStr == "" {
		statusStr = "draft"
	}
	filePath, err := s.resolveCreateFeaturePath(ctx, input, epic, epicKey, featureKey)
	if err != nil {
		return nil, err
	}
	feature := &models.Feature{BaseEntity: models.BaseEntity{Key: featureKey,
		Title:       strings.TrimSpace(input.Title),
		Description: input.Description,
		FilePath:    filePath,
		Size:        input.Size}, EpicID: epic.ID,

		Status:         models.FeatureStatus(statusStr),
		ExecutionOrder: input.ExecutionOrder,
	}

	if err := feature.Validate(); err != nil {
		return nil, fmt.Errorf("feature validation failed: %w", err)
	}

	if err := s.persistNewFeature(ctx, feature, epic); err != nil {
		return nil, err
	}

	if err := attachTagsIfAny(ctx, s.tagSvc, models.EntityTypeFeature, feature.ID, input.Tags); err != nil {
		return nil, err
	}
	if err := indexEntityIfConfigured(ctx, s.searchIndexer, models.EntityTypeFeature, feature.ID); err != nil {
		return nil, err
	}

	if s.aggregateCoordinator == nil {
		s.maybeReopenParentEpic(ctx, epic, feature.Key)
	}
	return feature, nil
}

func (s *FeatureService) resolveCreateFeatureEpic(ctx context.Context, input CreateFeatureInput) (*models.Epic, string, error) {
	if strings.TrimSpace(input.Title) == "" {
		return nil, "", fmt.Errorf("feature title cannot be empty")
	}
	if strings.TrimSpace(input.EpicKey) == "" {
		return nil, "", fmt.Errorf("epic key cannot be empty")
	}

	if err := enforceTagsRequired(ctx, s.tagSvc, models.EntityTypeFeature, input.Tags); err != nil {
		return nil, "", err
	}
	if err := enforceSizeRequired(s.sizeCfg, models.EntityTypeFeature, input.Size); err != nil {
		return nil, "", err
	}

	epicKey := strings.ToUpper(strings.TrimSpace(input.EpicKey))

	// Validate epic exists (requires epicLookupRepo)
	if s.epicLookupRepo == nil {
		return nil, "", fmt.Errorf("epic lookup not available: epicLookupRepo is nil")
	}

	epic, err := s.epicLookupRepo.GetByKey(ctx, epicKey)
	if err != nil {
		return nil, "", fmt.Errorf("failed to get epic %s: %w", epicKey, err)
	}
	if epic == nil {
		return nil, "", fmt.Errorf("epic not found: %s", epicKey)
	}

	return epic, epicKey, nil
}

func (s *FeatureService) resolveCreateFeatureKey(ctx context.Context, input CreateFeatureInput, epic *models.Epic, epicKey string) (string, error) {
	var err error
	// Determine feature key (B063: honor a custom key when supplied, following
	// the same validation/uniqueness pattern as EpicService.CreateEpic).
	var featureKey string
	if input.CustomKey != "" {
		var keyErr error
		featureKey, keyErr = resolveFeatureCustomKey(input.CustomKey, epicKey)
		if keyErr != nil {
			return "", keyErr
		}
		existing, err := s.repo.GetByKey(ctx, featureKey)
		if err == nil && existing != nil {
			return "", keys.DuplicateKeyError("feature", featureKey, s.suggestNextFeatureKey(ctx, epic.ID, epicKey))
		}
		if err != nil && !errors.Is(err, sql.ErrNoRows) {
			return "", fmt.Errorf("failed to check existing feature key %s: %w", featureKey, err)
		}
	} else {
		featureKey, err = s.nextFeatureKey(ctx, epic.ID, epicKey)
		if err != nil {
			return "", fmt.Errorf("failed to generate feature key: %w", err)
		}
	}

	return featureKey, nil
}

func (s *FeatureService) resolveCreateFeaturePath(ctx context.Context, input CreateFeatureInput, epic *models.Epic, epicKey, featureKey string) (*string, error) {
	// Resolve file path
	var filePath *string
	if input.FilePath != nil {
		if err := s.resolveFeatureFilePath(ctx, input.FilePath, nil, input.Force); err != nil {
			return nil, err
		}
		filePath = input.FilePath
	} else {
		// Default path: {epicDir}/{featureKey}-{featureSlug}/feature.md
		// Use the epic's existing file_path to determine the parent directory,
		// rather than generating a new folder name from the slug/title.
		featureSlug := utils.GenerateSlug(input.Title)
		var epicDir string
		if epic.FilePath != nil && *epic.FilePath != "" {
			epicDir = filepath.Dir(*epic.FilePath)
		} else if epic.Slug != nil && *epic.Slug != "" {
			epicDir = fmt.Sprintf("docs/plan/%s-%s", epicKey, *epic.Slug)
		} else {
			epicSlug := utils.GenerateSlug(epic.Title)
			epicDir = fmt.Sprintf("docs/plan/%s-%s", epicKey, epicSlug)
		}
		defaultPath := fmt.Sprintf("%s/%s-%s/feature.md", epicDir, featureKey, featureSlug)
		filePath = &defaultPath
	}

	return filePath, nil
}

func (s *FeatureService) persistNewFeature(ctx context.Context, feature *models.Feature, epic *models.Epic) error {
	featureKey := feature.Key
	if s.aggregateCoordinator != nil {
		txRepo, ok := s.repo.(featureAggregateTxRepository)
		if !ok {
			return fmt.Errorf("feature repository does not support aggregate transactions")
		}
		tx, err := txRepo.BeginTx(ctx)
		if err != nil {
			return fmt.Errorf("failed to begin feature aggregate transaction: %w", err)
		}
		defer rollbackAfterAggregateMutation(tx)
		if err := txRepo.CreateWithTx(ctx, tx, feature); err != nil {
			return fmt.Errorf("failed to create feature %s: %w", featureKey, err)
		}
		if err := s.aggregateCoordinator.RefreshEpicStatus(ctx, tx, epic.ID, cascadeTrigger{
			triggerKey: feature.Key, triggerKind: "creation", triggerType: models.EntityTypeFeature, startLeg: cascadeLegEpic, epicID: epic.ID,
		}); err != nil {
			return fmt.Errorf("failed to maintain epic aggregate: %w", err)
		}
		if err := tx.Commit(); err != nil {
			return fmt.Errorf("failed to commit feature aggregate transaction: %w", err)
		}
	} else if err := s.repo.Create(ctx, feature); err != nil {
		return fmt.Errorf("failed to create feature %s: %w", featureKey, err)
	}
	return nil
}

// maybeReopenParentEpic checks if the parent epic is in a terminal status
// and reopens it using the cascade helper (history-based target resolution).
// When cascade deps are not wired (e.g., tests without full wiring), this is
// a no-op — the cascade helper guards itself via cascadeEnabled.
//
// Best-effort: errors are logged via slog.Warn, never propagated to the caller.
//
// Parameters:
//   - ctx: context for cancellation
//   - epic: the parent epic model (already retrieved during feature creation)
//   - featureKey: key of the newly created feature (for audit logging)
func (s *FeatureService) maybeReopenParentEpic(ctx context.Context, epic *models.Epic, featureKey string) {
	if !s.cascadeEnabled() {
		return
	}
	cascadeParentReopens(ctx, s.cascadeDepsBundle(), cascadeTrigger{
		triggerKey:  featureKey,
		triggerKind: "creation",
		triggerType: models.EntityTypeFeature,
		startLeg:    cascadeLegEpic,
		epicID:      epic.ID,
	})
}

// UpdateFeature updates fields on an existing feature.
// Only non-nil fields in updates are applied.
//
// Parameters:
//   - ctx: context for cancellation and timeout
//   - key: feature key (e.g., "E07-F01")
//   - updates: fields to update
//
// Returns the updated feature.
func (s *FeatureService) UpdateFeature(ctx context.Context, key string, updates FeatureUpdates) (*models.Feature, error) {
	feature, err := s.repo.GetByKey(ctx, key)
	if err != nil {
		return nil, fmt.Errorf("failed to get feature %s: %w", key, err)
	}
	if feature == nil {
		return nil, fmt.Errorf("feature not found: %s", key)
	}
	previousStatus := feature.Status

	if err := applyFeatureUpdates(feature, updates); err != nil {
		return nil, err
	}
	if err := feature.Validate(); err != nil {
		return nil, fmt.Errorf("feature validation failed: %w", err)
	}

	// file_path is included in the Update query — single atomic operation
	if updates.FilePath != nil {
		feature.FilePath = updates.FilePath
	}

	if err := s.persistFeatureUpdate(ctx, key, feature, previousStatus, updates); err != nil {
		return nil, err
	}
	// `--tag` on update is additive only; detach goes through `shark feature tag rm`.
	if err := attachTagsIfAny(ctx, s.tagSvc, models.EntityTypeFeature, feature.ID, updates.Tags); err != nil {
		return nil, err
	}
	if err := indexEntityIfConfigured(ctx, s.searchIndexer, models.EntityTypeFeature, feature.ID); err != nil {
		return nil, err
	}

	return feature, nil
}

func applyFeatureUpdates(feature *models.Feature, updates FeatureUpdates) error {
	// Apply non-nil updates
	if updates.Title != nil {
		if strings.TrimSpace(*updates.Title) == "" {
			return fmt.Errorf("feature title cannot be empty")
		}
		feature.Title = strings.TrimSpace(*updates.Title)
	}
	if updates.Description != nil {
		feature.Description = updates.Description
	}
	if updates.Status != nil {
		feature.Status = *updates.Status
	}
	if updates.ExecutionOrder != nil {
		feature.ExecutionOrder = updates.ExecutionOrder
	}

	// Three-branch Size update logic (E07-F42 AC-T1).
	if updates.ClearSize {
		feature.Size = nil
	} else if updates.Size != nil {
		feature.Size = updates.Size
	}
	// else: leave feature.Size unchanged (no-op)

	return nil
}

func (s *FeatureService) persistFeatureUpdate(ctx context.Context, key string, feature *models.Feature, previousStatus models.FeatureStatus, updates FeatureUpdates) error {
	var saveErr error
	if s.aggregateCoordinator != nil && updates.Status != nil {
		return s.persistFeatureUpdateWithAggregates(ctx, key, feature, previousStatus, updates.SkipResequence)
	} else if updates.SkipResequence {
		saveErr = s.repo.UpdateNoResequence(ctx, feature)
	} else {
		saveErr = s.repo.Update(ctx, feature)
	}
	if saveErr != nil {
		return fmt.Errorf("failed to update feature %s: %w", key, saveErr)
	}

	return nil
}

func (s *FeatureService) persistFeatureUpdateWithAggregates(ctx context.Context, key string, feature *models.Feature, previousStatus models.FeatureStatus, skipResequence bool) error {
	txRepo, ok := s.repo.(featureAggregateTxRepository)
	if !ok {
		return fmt.Errorf("feature repository does not support aggregate transactions")
	}
	tx, err := txRepo.BeginTx(ctx)
	if err != nil {
		return fmt.Errorf("failed to begin feature update transaction: %w", err)
	}
	defer rollbackAfterAggregateMutation(tx)
	if err := txRepo.UpdateWithTx(ctx, tx, feature, skipResequence); err != nil {
		return fmt.Errorf("failed to update feature %s: %w", key, err)
	}
	triggerKind := "status_update"
	featureWf := s.entitySvc.GetWorkflowService().ForLevel(workflow.LevelFeature)
	if featureWf.IsTerminalStatus(string(previousStatus)) && !featureWf.IsTerminalStatus(string(feature.Status)) {
		triggerKind = "regression"
	}
	if err := s.aggregateCoordinator.RefreshEpicStatus(ctx, tx, feature.EpicID, cascadeTrigger{
		triggerKey: feature.Key, triggerKind: triggerKind, triggerType: models.EntityTypeFeature, startLeg: cascadeLegEpic, epicID: feature.EpicID,
	}); err != nil {
		return fmt.Errorf("failed to maintain feature aggregates: %w", err)
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("failed to commit feature update: %w", err)
	}
	return nil
}
