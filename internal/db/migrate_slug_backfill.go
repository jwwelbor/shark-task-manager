package db

import (
	"database/sql"
	"fmt"
)

// MigrationStats contains statistics about slug backfill migration.
type MigrationStats struct {
	EpicsTotal        int
	EpicsWithSlugs    int
	EpicsUpdated      int
	FeaturesTotal     int
	FeaturesWithSlugs int
	FeaturesUpdated   int
	TasksTotal        int
	TasksWithSlugs    int
	TasksUpdated      int
}

type slugUpdate struct {
	id   int64
	slug string
}

type ownSlugBackfillSpec struct {
	querySQL  string
	updateSQL string
	extract   func(string) string
	label     string
}

// BackfillSlugsFromFilePaths extracts slugs from existing file_path values
// and populates the slug column for epics, features, and tasks.
// Uses a three-phase approach for maximum coverage:
//
//	Phase 1: Extract epic/feature slugs from task paths (highest coverage - 278 tasks)
//	Phase 2: Extract epic slugs from feature paths (fill gaps - 11 features)
//	Phase 3: Extract slugs from own file_path (current behavior)
//
// If dryRun is true, changes are not committed and statistics are returned showing
// what WOULD be updated. This allows preview before running actual migration.
func BackfillSlugsFromFilePaths(db *sql.DB, dryRun bool) (*MigrationStats, error) {
	stats, err := loadSlugStats(db)
	if err != nil {
		return nil, err
	}

	tx, err := db.Begin()
	if err != nil {
		return nil, fmt.Errorf("failed to begin transaction: %w", err)
	}
	defer func() {
		_ = tx.Rollback() // No-op after commit; rolls back in dry-run or error.
	}()

	if err := backfillParentsFromTaskPaths(tx, stats); err != nil {
		return nil, err
	}
	if err := backfillEpicsFromFeaturePaths(tx, stats); err != nil {
		return nil, err
	}
	if err := backfillPhase3OwnPaths(tx, stats); err != nil {
		return nil, err
	}
	if dryRun {
		return stats, nil
	}
	if err := tx.Commit(); err != nil {
		return nil, fmt.Errorf("failed to commit transaction: %w", err)
	}
	return stats, nil
}

func loadSlugStats(db *sql.DB) (*MigrationStats, error) {
	stats := &MigrationStats{}
	queries := []struct {
		label string
		sql   string
		dest  *int
	}{
		{"epics", "SELECT COUNT(*) FROM epics", &stats.EpicsTotal},
		{"features", "SELECT COUNT(*) FROM features", &stats.FeaturesTotal},
		{"tasks", "SELECT COUNT(*) FROM tasks", &stats.TasksTotal},
		{"epics with slugs", "SELECT COUNT(*) FROM epics WHERE slug IS NOT NULL AND slug != ''", &stats.EpicsWithSlugs},
		{"features with slugs", "SELECT COUNT(*) FROM features WHERE slug IS NOT NULL AND slug != ''", &stats.FeaturesWithSlugs},
		{"tasks with slugs", "SELECT COUNT(*) FROM tasks WHERE slug IS NOT NULL AND slug != ''", &stats.TasksWithSlugs},
	}
	for _, q := range queries {
		if err := db.QueryRow(q.sql).Scan(q.dest); err != nil {
			return nil, fmt.Errorf("failed to count %s: %w", q.label, err)
		}
	}
	return stats, nil
}

func backfillParentsFromTaskPaths(tx *sql.Tx, stats *MigrationStats) error {
	epicSlugs, featureSlugs, err := collectParentSlugsFromTasks(tx)
	if err != nil {
		return err
	}
	epicsUpdated, err := applySlugMapUpdates(
		tx,
		"UPDATE epics SET slug = ? WHERE id = ? AND (slug IS NULL OR slug = '')",
		epicSlugs,
		"epic slug in phase 1",
	)
	if err != nil {
		return err
	}
	stats.EpicsUpdated += epicsUpdated

	featuresUpdated, err := applySlugMapUpdates(
		tx,
		"UPDATE features SET slug = ? WHERE id = ? AND (slug IS NULL OR slug = '')",
		featureSlugs,
		"feature slug in phase 1",
	)
	if err != nil {
		return err
	}
	stats.FeaturesUpdated += featuresUpdated
	return nil
}

func collectParentSlugsFromTasks(tx *sql.Tx) (map[int64]string, map[int64]string, error) {
	rows, err := tx.Query(`
		SELECT t.id, t.file_path, t.feature_id, f.epic_id
		FROM tasks t
		JOIN features f ON t.feature_id = f.id
		WHERE t.file_path IS NOT NULL AND t.file_path != ''
	`)
	if err != nil {
		return nil, nil, fmt.Errorf("failed to query tasks for phase 1: %w", err)
	}
	defer rows.Close()

	epicSlugs := make(map[int64]string)
	featureSlugs := make(map[int64]string)
	for rows.Next() {
		var taskID, featureID, epicID int64
		var filePath string
		if err := rows.Scan(&taskID, &filePath, &featureID, &epicID); err != nil {
			return nil, nil, fmt.Errorf("failed to scan task row in phase 1: %w", err)
		}
		recordFirstSlug(epicSlugs, epicID, extractEpicSlugFromPath(filePath))
		recordFirstSlug(featureSlugs, featureID, extractFeatureSlugFromPath(filePath))
	}
	if err := rows.Err(); err != nil {
		return nil, nil, fmt.Errorf("failed to iterate task rows in phase 1: %w", err)
	}
	return epicSlugs, featureSlugs, nil
}

func recordFirstSlug(target map[int64]string, id int64, slug string) {
	if slug != "" && target[id] == "" {
		target[id] = slug
	}
}

func applySlugMapUpdates(tx *sql.Tx, updateSQL string, slugMap map[int64]string, errLabel string) (int, error) {
	updates := make([]slugUpdate, 0, len(slugMap))
	for id, slug := range slugMap {
		updates = append(updates, slugUpdate{id: id, slug: slug})
	}
	return applySlugUpdates(tx, updateSQL, updates, errLabel)
}

func backfillEpicsFromFeaturePaths(tx *sql.Tx, stats *MigrationStats) error {
	rows, err := tx.Query(`
		SELECT f.id, f.file_path, f.epic_id
		FROM features f
		WHERE f.file_path IS NOT NULL AND f.file_path != ''
	`)
	if err != nil {
		return fmt.Errorf("failed to query features for phase 2: %w", err)
	}
	defer rows.Close()

	var updates []slugUpdate
	for rows.Next() {
		var featureID, epicID int64
		var filePath string
		if err := rows.Scan(&featureID, &filePath, &epicID); err != nil {
			return fmt.Errorf("failed to scan feature row in phase 2: %w", err)
		}
		if slug := extractEpicSlugFromPath(filePath); slug != "" {
			updates = append(updates, slugUpdate{id: epicID, slug: slug})
		}
	}
	if err := rows.Err(); err != nil {
		return fmt.Errorf("failed to iterate feature rows in phase 2: %w", err)
	}

	updated, err := applySlugUpdates(
		tx,
		"UPDATE epics SET slug = ? WHERE id = ? AND (slug IS NULL OR slug = '')",
		updates,
		"epic slug in phase 2",
	)
	if err != nil {
		return err
	}
	stats.EpicsUpdated += updated
	return nil
}

func backfillPhase3OwnPaths(tx *sql.Tx, stats *MigrationStats) error {
	epicsUpdated, err := backfillOwnPathSlugs(tx, ownSlugBackfillSpec{
		querySQL:  "SELECT id, file_path FROM epics WHERE file_path IS NOT NULL AND file_path != '' AND (slug IS NULL OR slug = '')",
		updateSQL: "UPDATE epics SET slug = ? WHERE id = ?",
		extract:   extractEpicSlugFromPath,
		label:     "epic",
	})
	if err != nil {
		return err
	}
	stats.EpicsUpdated += epicsUpdated

	featuresUpdated, err := backfillOwnPathSlugs(tx, ownSlugBackfillSpec{
		querySQL:  "SELECT id, file_path FROM features WHERE file_path IS NOT NULL AND file_path != '' AND (slug IS NULL OR slug = '')",
		updateSQL: "UPDATE features SET slug = ? WHERE id = ?",
		extract:   extractFeatureSlugFromPath,
		label:     "feature",
	})
	if err != nil {
		return err
	}
	stats.FeaturesUpdated += featuresUpdated

	tasksUpdated, err := backfillOwnPathSlugs(tx, ownSlugBackfillSpec{
		querySQL:  "SELECT id, file_path FROM tasks WHERE file_path IS NOT NULL AND file_path != ''",
		updateSQL: "UPDATE tasks SET slug = ? WHERE id = ?",
		extract:   extractTaskSlugFromPath,
		label:     "task",
	})
	if err != nil {
		return err
	}
	stats.TasksUpdated += tasksUpdated
	return nil
}

func backfillOwnPathSlugs(tx *sql.Tx, spec ownSlugBackfillSpec) (int, error) {
	rows, err := tx.Query(spec.querySQL)
	if err != nil {
		return 0, fmt.Errorf("failed to query %ss for phase 3: %w", spec.label, err)
	}
	defer rows.Close()

	var updates []slugUpdate
	for rows.Next() {
		var id int64
		var filePath string
		if err := rows.Scan(&id, &filePath); err != nil {
			return 0, fmt.Errorf("failed to scan %s row in phase 3: %w", spec.label, err)
		}
		if slug := spec.extract(filePath); slug != "" {
			updates = append(updates, slugUpdate{id: id, slug: slug})
		}
	}
	if err := rows.Err(); err != nil {
		return 0, fmt.Errorf("failed to iterate %s rows in phase 3: %w", spec.label, err)
	}

	return applySlugUpdates(tx, spec.updateSQL, updates, spec.label+" slug in phase 3")
}

func applySlugUpdates(tx *sql.Tx, updateSQL string, updates []slugUpdate, errLabel string) (int, error) {
	total := 0
	for _, update := range updates {
		result, err := tx.Exec(updateSQL, update.slug, update.id)
		if err != nil {
			return 0, fmt.Errorf("failed to update %s: %w", errLabel, err)
		}
		affected, err := result.RowsAffected()
		if err != nil {
			return 0, fmt.Errorf("failed to read rows affected for %s: %w", errLabel, err)
		}
		total += int(affected)
	}
	return total, nil
}
