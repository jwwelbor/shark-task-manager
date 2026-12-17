package services

import (
	"context"
	"fmt"
	"sort"

	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/trace"

	"github.com/jwwelbor/shark-task-manager/internal/models"
)

// ListTagsForEntity returns the sorted ascending list of normalized tag names
// attached to (entityType, entityID). Returns an empty non-nil slice when no
// tags are attached.
func (s *TagService) ListTagsForEntity(ctx context.Context, entityType models.EntityType, entityID int64) ([]string, error) {
	ctx, span := s.getTracer().Start(ctx, "tag_service.list_tags_for_entity",
		trace.WithAttributes(
			attribute.String("entity.type", string(entityType)),
			attribute.Int64("entity.id", entityID),
		),
	)
	defer span.End()

	byID, err := s.AttachedTagNamesByIDs(ctx, entityType, []int64{entityID})
	if err != nil {
		return nil, recordSpanError(span, fmt.Errorf("tag service: list tags for entity %s/%d: %w", entityType, entityID, err))
	}
	return byID[entityID], nil
}

// AttachedTagNamesByIDs returns a map from entityID to its sorted list of
// attached tag names. Every input ID appears in the map (including those with
// zero attachments, mapped to an empty non-nil slice). Empty input returns a
// non-nil empty map.
func (s *TagService) AttachedTagNamesByIDs(ctx context.Context, entityType models.EntityType, entityIDs []int64) (map[int64][]string, error) {
	if len(entityIDs) == 0 {
		return map[int64][]string{}, nil
	}

	ctx, span := s.getTracer().Start(ctx, "tag_service.attached_tag_names_by_ids",
		trace.WithAttributes(
			attribute.String("entity.type", string(entityType)),
			attribute.Int("entity.count", len(entityIDs)),
		),
	)
	defer span.End()

	rows, err := s.entityTagRepo.ListTagNamesByEntities(ctx, entityType, entityIDs)
	if err != nil {
		return nil, recordSpanError(span, fmt.Errorf("tag service: attached tag names by ids: list: %w", err))
	}

	// Bucket rows into map.
	result := make(map[int64][]string, len(entityIDs))
	for _, row := range rows {
		result[row.EntityID] = append(result[row.EntityID], row.TagName)
	}

	// Ensure every input ID is present in the map.
	for _, id := range entityIDs {
		if _, ok := result[id]; !ok {
			result[id] = []string{}
		}
	}

	// Sort each slice (repository already returns ordered, but defensive sort is cheap).
	for id := range result {
		sort.Strings(result[id])
	}

	return result, nil
}

// EnforceRequired returns *TagRequiredError when the configured
// TagRequiredFor slice contains entityType.String() and names is empty
// (nil or []string{}). Otherwise returns nil. Name contents are not
// validated here — AttachMany handles that. Entries in the configured
// slice are matched with case-sensitive ==; mis-cased entries silently
// disable enforcement for that type (allowed lowercase values: "task",
// "feature", "epic", "bug", "change", "idea").
func (s *TagService) EnforceRequired(
	ctx context.Context,
	entityType models.EntityType,
	names []string,
) error {
	_, span := s.getTracer().Start(ctx, "tag_service.enforce_required",
		trace.WithAttributes(
			attribute.String("entity.type", string(entityType)),
			attribute.Int("tag.count", len(names)),
		),
	)
	defer span.End()

	if len(names) > 0 {
		return nil
	}

	required := s.cfg.TagRequiredFor()
	if len(required) == 0 {
		return nil
	}
	et := string(entityType)
	for _, r := range required {
		if r == et {
			return recordSpanError(span, &TagRequiredError{EntityType: et})
		}
	}
	return nil
}
