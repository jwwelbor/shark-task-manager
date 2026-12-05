package feature

import "github.com/jwwelbor/shark-task-manager/internal/models"

// featureScanTargets matches the canonical feature column projection.
func featureScanTargets(feature *models.Feature) []interface{} {
	return []interface{}{
		&feature.ID, &feature.EpicID, &feature.Key, &feature.Title, &feature.Slug,
		&feature.Description, &feature.Status, &feature.StatusOverride, &feature.ProgressPct,
		&feature.ExecutionOrder, &feature.FilePath, &feature.ContextData, &feature.Size,
		&feature.CreatedAt, &feature.UpdatedAt,
	}
}
