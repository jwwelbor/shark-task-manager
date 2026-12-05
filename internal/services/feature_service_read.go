package services

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"time"

	"github.com/jwwelbor/shark-task-manager/internal/config"
	"github.com/jwwelbor/shark-task-manager/internal/integration"
	"github.com/jwwelbor/shark-task-manager/internal/models"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/trace"
)

// updateIntegrationCandidateWithRetry calls integration.UpdateCandidate,
// retrying up to maxTerminalCandidateFoldAttempts total attempts while the
// error is a *integration.CandidateConflictError (see
// maxTerminalCandidateFoldAttempts's doc comment for why this bound is
// separate from candidate.go's own internal retry). Any non-conflict error
// is returned immediately.
func (s *FeatureService) updateIntegrationCandidateWithRetry(ctx context.Context, epicRunID string, event *integration.IntegrationEvent) (*integration.IntegrationCandidate, error) {
	var lastErr error
	for attempt := 0; attempt < maxTerminalCandidateFoldAttempts; attempt++ {
		candidate, err := integration.UpdateCandidate(ctx, epicRunID, event)
		if err == nil {
			return candidate, nil
		}
		var conflict *integration.CandidateConflictError
		if !errors.As(err, &conflict) {
			return nil, err
		}
		lastErr = err
		timer := time.NewTimer(terminalCandidateFoldRetryDelay)
		select {
		case <-ctx.Done():
			timer.Stop()
			return nil, ctx.Err()
		case <-timer.C:
		}
	}
	return nil, lastErr
}

// recordIntegrationFailureNote durably records a `review-finding` note on
// the epic when RecordEvent, UpdateCandidate, or RegisterRun genuinely
// fails from recordIntegrationEventForTerminalTransition — UAT Finding 2's
// fix: a persistence failure here previously left only a slog warning (a
// non-durable, non-queryable signal) while the feature's own transition
// still succeeded. This note makes the gap durably visible via `shark epic
// notes`/`shark search`.
//
// Named, flagged limitation (not closed by this note): integration_review.md's
// existing "Open findings" closure check (T-E34-F08-010, out of this task's
// file scope) only cross-checks review-finding notes that name a path
// present in the epic's accumulated diff, and this call site has no
// per-feature changed-path list to name (T-E34-F08-016's scope, not this
// one's — see the doc comment on this file's RecordEvent call above). A
// human or operator auditing `shark epic notes <epic-key>` will see this
// note; the automated integration_review gate is not guaranteed to key off
// it as written today. Closing that gap — e.g. by having integration_review
// also cross-check open review-finding notes with
// metadata.gate=="integration_capture" regardless of path, or by having
// this call site cross-reference every completed feature's own changed
// paths — is a follow-up recommendation, not something this call site
// invents on its own authority.
//
// Best-effort: a failure to write this note is logged and never raises —
// the whole point of this call site is that a side-channel failure must
// never fail the feature's own business transition.
func (s *FeatureService) recordIntegrationFailureNote(ctx context.Context, epicKey, featureKey, epicRunID, stage string, cause error) {
	if s.integrationNoteRecorder == nil {
		return
	}
	content := fmt.Sprintf(
		"integration capture failed for feature %s (epic run %s) at stage %q: %v — the integration candidate/registration for this epic run may be incomplete; verify with `shark integration backfill` before trusting integration_review.",
		featureKey, epicRunID, stage, cause,
	)
	metadata, err := json.Marshal(map[string]string{
		"gate":             "integration_capture",
		"severity":         "critical",
		"closure_category": "reference",
		"disposition":      "open",
		"feature_key":      featureKey,
		"epic_run_id":      epicRunID,
		"stage":            stage,
	})
	if err != nil {
		slog.WarnContext(ctx, "integration failure note metadata encoding failed",
			"feature_key", featureKey, "epic_key", epicKey, "epic_run_id", epicRunID, "stage", stage, "error", err)
		return
	}
	if _, err := s.integrationNoteRecorder.AddNoteWithMetadata(
		ctx, models.EntityTypeEpic, epicKey, "review-finding", content, integration.CaptureCreatedBy, string(metadata),
	); err != nil {
		slog.WarnContext(ctx, "integration failure note recording failed",
			"feature_key", featureKey, "epic_key", epicKey, "epic_run_id", epicRunID, "stage", stage, "error", err)
	}
}

// GetNextStatus returns the available transitions for the current status of a feature.
func (s *FeatureService) GetNextStatus(ctx context.Context, featureKey string) (*NextStatusInfo, error) {
	return s.entitySvc.GetNextStatus(ctx, s.entityRepo, models.EntityTypeFeature, featureKey,
		s.makeResolveActionFn(ctx))
}

// ValidateStatus checks if a status is valid in the feature workflow.
func (s *FeatureService) ValidateStatus(status string) error {
	return s.entitySvc.GetWorkflowService().ValidateStatus(status)
}

// makeResolveActionFn returns a ResolveActionFn that generates Feature-specific
// placeholders including enrichment data, related documents, and related features.
func (s *FeatureService) makeResolveActionFn(ctx context.Context) ResolveActionFn {
	return func(entity models.Entity, status string) *config.PopulatedAction {
		feature, ok := entity.(*models.Feature)
		if !ok {
			return nil
		}

		// Fetch enrichment data (optional, graceful degradation)
		var enrichment *config.TemplateEnrichmentData
		if s.enrichRepo != nil {
			data, err := s.enrichRepo.GetFeatureEnrichment(ctx, feature.ID)
			if err != nil {
				slog.Warn("Failed to fetch enrichment data for feature", "feature", feature.Key, "error", err)
			} else {
				enrichment = data
			}
		}

		var placeholders map[string]string
		if s.docRepo != nil && s.relRepo != nil {
			placeholders = config.FeaturePlaceholdersWithRelated(ctx, feature, s.docRepo, s.relRepo, enrichment)
		} else {
			placeholders = config.FeaturePlaceholders(feature)
			config.ApplyEnrichmentData(enrichment, placeholders)
		}

		// Fresh transition context: suppress RESUME CONTEXT preamble in templates.
		// is_resume="true" is reserved for shark get (display_service.go).
		placeholders["is_resume"] = "false"

		return s.entitySvc.ResolveActionForStatus(status, placeholders)
	}
}

// GetFeature retrieves a feature by key.
func (s *FeatureService) GetFeature(ctx context.Context, key string) (*models.Feature, error) {
	ctx, span := s.getTracer().Start(ctx, "FeatureService.GetFeature",
		trace.WithAttributes(attribute.String("feature.key", key)),
	)
	defer span.End()

	feature, err := s.repo.GetByKey(ctx, key)
	if err != nil {
		return nil, recordSpanError(span, fmt.Errorf("failed to get feature %s: %w", key, err))
	}
	if feature == nil {
		return nil, recordSpanError(span, fmt.Errorf("feature not found: %s", key))
	}
	return feature, nil
}

// GetFeatureWithTags returns the feature and the sorted list of tag names
// attached to it. When tagSvc is nil the tags slice is nil (graceful
// degradation — consistent with F04 REQ-F-018). When ListTagsForEntity fails
// the method returns (nil, nil, wrappedErr) per AC-T3.
func (s *FeatureService) GetFeatureWithTags(ctx context.Context, key string) (*models.Feature, []string, error) {
	ctx, span := s.getTracer().Start(ctx, "FeatureService.GetFeatureWithTags",
		trace.WithAttributes(attribute.String("feature.key", key)),
	)
	defer span.End()

	feature, err := s.GetFeature(ctx, key)
	if err != nil {
		return nil, nil, err
	}
	if s.tagSvc == nil {
		return feature, nil, nil
	}
	names, err := s.tagSvc.ListTagsForEntity(ctx, models.EntityTypeFeature, feature.ID)
	if err != nil {
		return nil, nil, recordSpanError(span, fmt.Errorf("load tags for feature %s: %w", key, err))
	}
	return feature, names, nil
}

// GetFeatureByID retrieves a feature by its database ID.
// This is used when iterating over features that were returned with IDs but no keys,
// such as after RecalculateAndSetProgress to get the updated feature record.
func (s *FeatureService) GetFeatureByID(ctx context.Context, id int64) (*models.Feature, error) {
	feature, err := s.repo.GetByID(ctx, id)
	if err != nil {
		return nil, fmt.Errorf("failed to get feature by ID %d: %w", id, err)
	}
	if feature == nil {
		return nil, fmt.Errorf("feature not found for ID %d", id)
	}
	return feature, nil
}

// ListFeatures retrieves features with optional filtering by status.
// Note: EpicKey filtering in FeatureFilters is not supported at the service level
// because FeatureService does not have an epic repository to resolve epic keys to IDs.
// Callers needing epic-scoped feature lists should resolve the epicID externally.
func (s *FeatureService) ListFeatures(ctx context.Context, filters FeatureFilters) ([]*models.Feature, error) {
	ctx, span := s.getTracer().Start(ctx, "FeatureService.ListFeatures")
	defer span.End()

	// Block 1: pre-filter by tag IDs (E28-F05 §2.5.2).
	var taggedIDSet map[int64]struct{}
	if len(filters.Tags) > 0 {
		if s.tagSvc == nil {
			return nil, recordSpanError(span, &TagFilterUnavailableError{})
		}
		ids, err := s.tagSvc.EntityIDsByTags(ctx, models.EntityTypeFeature, filters.Tags, TagQueryOpAnd)
		if err != nil {
			return nil, recordSpanError(span, err)
		}
		if len(ids) == 0 {
			return []*models.Feature{}, nil // REQ-F-017 short-circuit
		}
		taggedIDSet = make(map[int64]struct{}, len(ids))
		for _, id := range ids {
			taggedIDSet[id] = struct{}{}
		}
	}

	features, err := s.repo.List(ctx)
	if err != nil {
		return nil, recordSpanError(span, fmt.Errorf("failed to list features: %w", err))
	}

	// Apply status filter in-memory
	if filters.Status != "" {
		filtered := make([]*models.Feature, 0)
		for _, f := range features {
			if string(f.Status) == filters.Status {
				filtered = append(filtered, f)
			}
		}
		features = filtered
	}

	// Block 2: post-filter in-memory (E28-F05 §2.5.2).
	features = filterByTagIDs(features, taggedIDSet, func(f *models.Feature) int64 { return f.ID })

	return features, nil
}

// ListFeaturesByEpicKey retrieves features for a specific epic using filters.EpicKey,
// with optional status filtering via filters.Status and tag filtering via filters.Tags.
// Unlike ListFeatures, this supports epic-scoped queries by resolving the epic key via epicLookupRepo.
// Returns an error if epicLookupRepo is nil or the epic does not exist.
//
// Tag filtering (E28-F05): when filters.Tags is non-empty, Block 1 pre-filters the entity ID
// set via tagSvc.EntityIDsByTags, and Block 2 post-filters the base-list result in-memory.
// This preserves the indexed ListByEpic / ListByEpicAndStatus repository path.
func (s *FeatureService) ListFeaturesByEpicKey(ctx context.Context, filters FeatureFilters) ([]*models.Feature, error) {
	ctx, span := s.getTracer().Start(ctx, "FeatureService.ListFeaturesByEpicKey")
	defer span.End()

	if s.epicLookupRepo == nil {
		return nil, recordSpanError(span, fmt.Errorf("epic lookup repository not available"))
	}
	epic, err := s.epicLookupRepo.GetByKey(ctx, filters.EpicKey)
	if err != nil {
		return nil, recordSpanError(span, fmt.Errorf("epic %s does not exist: %w", filters.EpicKey, err))
	}
	if epic == nil {
		return nil, recordSpanError(span, fmt.Errorf("epic %s not found", filters.EpicKey))
	}

	// Block 1: pre-filter by tag IDs (E28-F05 §2.5.2).
	var taggedIDSet map[int64]struct{}
	if len(filters.Tags) > 0 {
		if s.tagSvc == nil {
			return nil, recordSpanError(span, &TagFilterUnavailableError{})
		}
		ids, err := s.tagSvc.EntityIDsByTags(ctx, models.EntityTypeFeature, filters.Tags, TagQueryOpAnd)
		if err != nil {
			return nil, recordSpanError(span, err)
		}
		if len(ids) == 0 {
			return []*models.Feature{}, nil // REQ-F-017 short-circuit
		}
		taggedIDSet = make(map[int64]struct{}, len(ids))
		for _, id := range ids {
			taggedIDSet[id] = struct{}{}
		}
	}

	var features []*models.Feature
	if filters.Status != "" {
		features, err = s.repo.ListByEpicAndStatus(ctx, epic.ID, models.FeatureStatus(filters.Status))
	} else {
		features, err = s.repo.ListByEpic(ctx, epic.ID)
	}
	if err != nil {
		return nil, recordSpanError(span, fmt.Errorf("failed to list features for epic %s: %w", filters.EpicKey, err))
	}

	// Block 2: post-filter in-memory (E28-F05 §2.5.2).
	features = filterByTagIDs(features, taggedIDSet, func(f *models.Feature) int64 { return f.ID })

	return features, nil
}

// GetTaskCount returns the number of tasks for a feature.
func (s *FeatureService) GetTaskCount(ctx context.Context, featureID int64) (int, error) {
	count, err := s.repo.GetTaskCount(ctx, featureID)
	if err != nil {
		return 0, fmt.Errorf("failed to get task count for feature %d: %w", featureID, err)
	}
	return count, nil
}

// GetStatusBreakdownBatch fetches task status breakdowns for multiple features in one query.
// Returns a map of featureID -> (taskStatus -> count).
// Returns nil, nil if taskRepo is not available (graceful degradation).
func (s *FeatureService) GetStatusBreakdownBatch(ctx context.Context, featureIDs []int64) (map[int64]map[models.TaskStatus]int, error) {
	return s.getProgressService().GetStatusBreakdownBatch(ctx, featureIDs)
}
