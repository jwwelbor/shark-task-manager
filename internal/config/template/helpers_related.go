package template

import (
	"context"
	"fmt"
	"log/slog"
	"strings"

	"github.com/jwwelbor/shark-task-manager/internal/models"
)

// formatDocPathsAsCSV formats a slice of documents as comma-separated file paths.
// Returns an empty string if the slice is nil or empty.
// Handles documents with spaces in paths without escaping.
//
// Test cases (from test plan TC-FMT-01 through TC-FMT-06):
// - nil slice: returns ""
// - empty slice: returns ""
// - single doc: returns "docs/a.md"
// - three docs: returns "docs/a.md,docs/b.md,docs/c.md"
// - docs with spaces: returns "docs/My Doc.md,docs/Other.md"
// - 50+ docs: includes all paths without truncation
func formatDocPathsAsCSV(docs []*models.Document) string {
	if len(docs) == 0 {
		return ""
	}

	paths := make([]string, 0, len(docs))
	for _, doc := range docs {
		if doc != nil && doc.FilePath != "" {
			paths = append(paths, doc.FilePath)
		}
	}

	return strings.Join(paths, ",")
}

// FeaturePlaceholdersWithRelated extends FeaturePlaceholders with relationship data.
// It adds two new placeholders:
// - related_docs: comma-separated file paths of documents linked to the feature
// - related_features: comma-separated keys of related features from entity_relationships table
//
// Accepts context and repository dependencies for database queries.
// Gracefully degrades on errors: returns empty strings for missing relationships
// rather than propagating errors (required for template population reliability).
//
// Implements AC-4a.1 through AC-4a.6 from test plan Story 4a.
//
// Test cases (from test plan TC-FPH-01 through TC-FPH-05):
// - Feature with 2 docs and 3 related features (happy path)
// - Feature with 0 docs and 0 related features (empty data)
// - Nil feature pointer (no panic)
// - Document repo query failure (graceful degradation)
// - Cross-epic feature relationships (supported)
func FeaturePlaceholdersWithRelated(
	ctx context.Context,
	feature *models.Feature,
	docRepoForFeature interface {
		ListForFeature(ctx context.Context, featureID int64) ([]*models.Document, error)
	},
	featureRelRepo FeatureRelationshipRepository,
	enrichment *TemplateEnrichmentData,
) map[string]string {
	// Start with basic placeholders
	placeholders := FeaturePlaceholders(feature)

	// If feature is nil, return empty placeholders
	if feature == nil {
		return placeholders
	}

	// Add related_docs
	if docRepoForFeature != nil {
		docs, err := docRepoForFeature.ListForFeature(ctx, feature.ID)
		if err != nil {
			slog.Warn("Failed to fetch related docs for feature", "feature", feature.Key, "error", err)
			placeholders["related_docs"] = ""
		} else {
			placeholders["related_docs"] = formatDocPathsAsCSV(docs)
		}
	} else {
		placeholders["related_docs"] = ""
	}

	// Add related_features from relationship table
	if featureRelRepo != nil {
		relatedKeys, err := featureRelRepo.ListRelatedFeatures(ctx, feature.ID)
		if err != nil {
			slog.Warn("Failed to fetch related features", "feature", feature.Key, "error", err)
			placeholders["related_features"] = ""
		} else {
			placeholders["related_features"] = strings.Join(relatedKeys, ",")
		}
	} else {
		placeholders["related_features"] = ""
	}

	// Extract ALL metadata and structured fields from ContextData
	extractContextDataFields(feature.ContextData, placeholders)

	applyFeatureComplexityTier(feature, placeholders)

	// Apply enrichment data (nil-safe)
	ApplyEnrichmentData(enrichment, placeholders)

	return placeholders
}

// DocumentRepository interface for accessing documents linked to entities.
// Implementations must support querying documents by feature, task, or epic ID.
type DocumentRepository interface {
	ListForTask(ctx context.Context, taskID int64) ([]*models.Document, error)
	ListForFeature(ctx context.Context, featureID int64) ([]*models.Document, error)
	ListForEpic(ctx context.Context, epicID int64) ([]*models.Document, error)
}

// FeatureRelationshipRepository interface for accessing feature-to-feature relationships.
// Implementations must support querying related features by feature ID.
type FeatureRelationshipRepository interface {
	ListRelatedFeatures(ctx context.Context, featureID int64) ([]string, error)
}

// EpicRelationshipRepository interface for accessing epic-to-epic relationships.
// Implementations must support querying related epics by epic ID.
type EpicRelationshipRepository interface {
	ListRelatedEpics(ctx context.Context, epicID int64) ([]string, error)
}

// TaskRelationshipRepository interface for accessing task-to-task relationships.
// Implementations must support querying related tasks by task ID.
type TaskRelationshipRepository interface {
	ListRelatedTaskKeys(ctx context.Context, taskID int64) ([]string, error)
}

// TaskPlaceholdersWithRelated extends TaskPlaceholders with relationship data.
// It adds two new placeholders:
// - related_docs: comma-separated file paths of documents linked to the task
// - related_tasks: comma-separated keys from entity_relationships table
//
// Accepts context and repository dependencies for database queries.
// Gracefully degrades on errors: returns empty strings for missing relationships
// rather than propagating errors (required for template population reliability).
//
// Implements AC-1.1 through AC-1.4 from test plan Story 1.
//
// Test cases (from test plan TC-PH-01 through TC-PH-06):
// - Task with 2 docs and 2 related tasks (happy path)
// - Task with 0 docs and 0 related tasks (empty data)
// - Task with docs, no relationships (partial data)
// - Task with docs, relationship query error (graceful degradation)
// - Nil task pointer (no panic)
// - Document repo query failure (graceful degradation)
//
// REFACTORED: Now uses TaskRelationshipRepository.ListRelatedTaskKeys() instead of
// parsing task.ContextData JSON. This aligns with the proven repository pattern
// used for features and epics (T-E07-F29-029).
func TaskPlaceholdersWithRelated(
	ctx context.Context,
	task *models.Task,
	docRepo DocumentRepository,
	taskRelRepo TaskRelationshipRepository,
	enrichment *TemplateEnrichmentData,
) map[string]string {
	// Start with basic placeholders
	placeholders := TaskPlaceholders(task)

	// If task is nil, return empty placeholders
	if task == nil {
		return placeholders
	}

	// Add related_docs
	docs, err := docRepo.ListForTask(ctx, task.ID)
	if err != nil {
		slog.Warn("Failed to fetch related docs for task", "task", task.Key, "error", err)
		placeholders["related_docs"] = ""
	} else {
		placeholders["related_docs"] = formatDocPathsAsCSV(docs)
	}

	// Add related_tasks from entity_relationships table via TaskRelationshipRepository adapter
	relatedKeys, err := taskRelRepo.ListRelatedTaskKeys(ctx, task.ID)
	if err != nil {
		slog.Warn("Failed to fetch related tasks", "task", task.Key, "error", err)
		placeholders["related_tasks"] = ""
	} else {
		placeholders["related_tasks"] = strings.Join(relatedKeys, ",")
	}

	// Extract ALL metadata and structured fields from ContextData
	extractContextDataFields(task.ContextData, placeholders)

	// Also extract complexity_tier from entity Metadata for backward compatibility
	if task.Metadata != nil {
		if tier, ok := task.Metadata["complexity_tier"].(string); ok {
			if _, exists := placeholders["complexity_tier"]; !exists {
				placeholders["complexity_tier"] = tier
			}
		}
	}

	// Ensure complexity_tier has a value (empty string if not set anywhere)
	if _, exists := placeholders["complexity_tier"]; !exists {
		placeholders["complexity_tier"] = ""
	}

	// Apply enrichment data (nil-safe)
	ApplyEnrichmentData(enrichment, placeholders)

	return placeholders
}

// EpicPlaceholdersWithRelated extends EpicPlaceholders with relationship data.
// It adds two new placeholders:
// - related_docs: comma-separated file paths of documents linked to the epic
// - related_epics: comma-separated keys of related epics from entity_relationships table
//
// Accepts context and repository dependencies for database queries.
// Gracefully degrades on errors: returns empty strings for missing relationships
// rather than propagating errors (required for template population reliability).
//
// Implements AC-4b.1 through AC-4b.5 from test plan Story 4b.
//
// Test cases (from test plan TC-EPH-01 through TC-EPH-04):
// - Epic with 2 docs and 2 related epics (happy path)
// - Epic with 0 docs and 0 related epics (empty data)
// - Nil epic pointer (no panic)
// - Epic repo query failure (graceful degradation)
func EpicPlaceholdersWithRelated(
	epic *models.Epic,
	docRepoForEpic interface {
		ListForEpic(ctx context.Context, epicID int64) ([]*models.Document, error)
	},
	epicRelRepo EpicRelationshipRepository,
	ctx context.Context,
	enrichment *TemplateEnrichmentData,
) map[string]string {
	// Start with basic placeholders
	placeholders := EpicPlaceholders(epic)

	// If epic is nil, return empty placeholders
	if epic == nil {
		return placeholders
	}

	// Add related_docs
	if docRepoForEpic != nil {
		docs, err := docRepoForEpic.ListForEpic(ctx, epic.ID)
		if err != nil {
			slog.Warn("Failed to fetch related docs for epic", "epic", epic.Key, "error", err)
			placeholders["related_docs"] = ""
		} else {
			placeholders["related_docs"] = formatDocPathsAsCSV(docs)
		}
	} else {
		placeholders["related_docs"] = ""
	}

	// Add related_epics from relationship table
	if epicRelRepo != nil {
		relatedKeys, err := epicRelRepo.ListRelatedEpics(ctx, epic.ID)
		if err != nil {
			slog.Warn("Failed to fetch related epics", "epic", epic.Key, "error", err)
			placeholders["related_epics"] = ""
		} else {
			placeholders["related_epics"] = formatEpicKeysAsCSV(relatedKeys)
		}
	} else {
		placeholders["related_epics"] = ""
	}

	// Extract ALL metadata and structured fields from ContextData
	extractContextDataFields(epic.ContextData, placeholders)

	// Apply enrichment data (nil-safe)
	ApplyEnrichmentData(enrichment, placeholders)

	return placeholders
}

// TemplateEnrichmentData contains pre-fetched enrichment data for template rendering.
// All fields are optional (zero-value means "not fetched" or "not applicable").
// This struct is constructed by the service layer and passed to *PlaceholdersWithRelated().
type TemplateEnrichmentData struct {
	// Previous status from entity_history (tasks only in v1)
	PreviousStatus string

	// Parent entity titles for hierarchical context
	ParentTitle      string // feature.title for tasks, epic.title for features
	GrandparentTitle string // epic.title for tasks (empty for features/epics)

	// ParentContextData is the owning feature's context data (tasks only). It
	// carries the complexity tier research stored on the feature.
	ParentContextData string

	// Latest note from entity_notes
	LatestNoteContent string
	LatestNoteType    string

	// Note counts
	NotesCount     int
	RejectionCount int

	// Sibling progress (children of the same parent)
	SiblingTotal     int
	SiblingCompleted int
	SiblingBlocked   int
}

// TemplateEnrichmentRepository provides consolidated enrichment data
// for template variable population. Implementations should fetch all
// data in a single query to minimize Turso round-trips.
type TemplateEnrichmentRepository interface {
	GetTaskEnrichment(ctx context.Context, taskID int64) (*TemplateEnrichmentData, error)
	GetFeatureEnrichment(ctx context.Context, featureID int64) (*TemplateEnrichmentData, error)
	GetEpicEnrichment(ctx context.Context, epicID int64) (*TemplateEnrichmentData, error)
}

// ApplyEnrichmentData merges enrichment data into the placeholder map.
// If enrichment is nil, this is a no-op (nil-safe).
// This is exported for use by services that need to apply enrichment data
// to basic placeholders (when *PlaceholdersWithRelated is not used).
func ApplyEnrichmentData(enrichment *TemplateEnrichmentData, placeholders map[string]string) {
	if enrichment == nil {
		return
	}

	if enrichment.PreviousStatus != "" {
		placeholders["previous_status"] = enrichment.PreviousStatus
	}
	if enrichment.ParentTitle != "" {
		placeholders["parent_title"] = enrichment.ParentTitle
	}
	if enrichment.GrandparentTitle != "" {
		placeholders["grandparent_title"] = enrichment.GrandparentTitle
	}
	if tier := storedComplexityTier(&enrichment.ParentContextData); tier != "" && placeholders["complexity_tier"] == "" {
		placeholders["complexity_tier"] = tier
	}
	if enrichment.LatestNoteContent != "" {
		placeholders["latest_note"] = enrichment.LatestNoteContent
		placeholders["latest_note_type"] = enrichment.LatestNoteType
	}

	placeholders["notes_count"] = fmt.Sprintf("%d", enrichment.NotesCount)
	placeholders["rejection_count"] = fmt.Sprintf("%d", enrichment.RejectionCount)
	placeholders["sibling_total"] = fmt.Sprintf("%d", enrichment.SiblingTotal)
	placeholders["sibling_completed"] = fmt.Sprintf("%d", enrichment.SiblingCompleted)
	placeholders["sibling_blocked"] = fmt.Sprintf("%d", enrichment.SiblingBlocked)
}

// formatEpicKeysAsCSV formats a slice of epic keys as comma-separated values.
// Returns an empty string if the slice is nil or empty.
//
// Test cases (from test plan TC-EKCSV-01 through TC-EKCSV-04):
// - nil slice: returns ""
// - empty slice: returns ""
// - single key: returns "E01"
// - three keys: returns "E01,E05,E07"
func formatEpicKeysAsCSV(keys []string) string {
	if len(keys) == 0 {
		return ""
	}
	return strings.Join(keys, ",")
}
