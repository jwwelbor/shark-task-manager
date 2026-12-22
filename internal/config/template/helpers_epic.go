package template

import "github.com/jwwelbor/shark-task-manager/internal/models"

// EpicPlaceholders creates a map of template placeholders from an Epic.
// Returns a map suitable for use with PopulateTemplate.
// Returns an empty map if epic is nil.
func EpicPlaceholders(epic *models.Epic) map[string]string {
	if epic == nil {
		return make(map[string]string)
	}
	m := EntityPlaceholders(epic)

	// Epic-specific key aliases
	// Backward-compatible alias (deprecated)
	m["epic_id"] = epic.Key

	// Epic-specific fields
	m["priority"] = string(epic.Priority)

	// base_commit: the epic's write-once integration base, stored in context_data.
	// Epics activated before stamping existed get it from EpicService.ApplyBaseCommitPlaceholder.
	m["base_commit"] = models.BaseCommitFromContextJSON(epic.ContextData)

	// Optional epic-specific pointer fields
	if epic.BusinessValue != nil {
		m["business_value"] = string(*epic.BusinessValue)
	}

	// Size placeholders (REQ-F-011): independent of complexity_tier (REQ-F-012 / D6).
	applySizePlaceholders(epic.Size, m)

	return m
}

// storedComplexityTier returns metadata.complexity_tier from a feature's
// context data, or "" when it is absent or unreadable.
func storedComplexityTier(contextData *string) string {
	if contextData == nil || *contextData == "" {
		return ""
	}
	cd, err := models.FromJSON(*contextData)
	if err != nil {
		return ""
	}
	tier, _ := cd.Metadata["complexity_tier"].(string)
	return tier
}

// applyFeatureComplexityTier copies complexity_tier from the entity Metadata for
// backward compatibility (never overriding a ContextData value) and guarantees
// the key exists, as an empty string if it is not set anywhere.
func applyFeatureComplexityTier(feature *models.Feature, placeholders map[string]string) {
	if feature.Metadata != nil {
		if tier, ok := feature.Metadata["complexity_tier"].(string); ok {
			if _, exists := placeholders["complexity_tier"]; !exists {
				placeholders["complexity_tier"] = tier
			}
		}
	}
	if _, exists := placeholders["complexity_tier"]; !exists {
		placeholders["complexity_tier"] = ""
	}
}
