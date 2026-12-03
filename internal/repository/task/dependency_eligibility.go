package task

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"

	"github.com/jwwelbor/shark-task-manager/internal/models"
)

// prerequisitesInTaskEpic limits new holds to branches whose direct
// prerequisites are all discoverable from the dependent's epic.
func prerequisitesInTaskEpic(ctx context.Context, tx *sql.Tx, task *models.Task) (bool, error) {
	eligible, err := legacyPrerequisitesInTaskEpic(ctx, tx, task)
	if err != nil || !eligible {
		return false, err
	}

	var outsideEpic bool
	err = tx.QueryRowContext(ctx, `
		SELECT EXISTS (
			SELECT 1 FROM entity_relationships er
			LEFT JOIN tasks p ON p.id = er.to_entity_id
			LEFT JOIN features pf ON pf.id = p.feature_id
			JOIN features f ON f.id = ?
			WHERE er.from_entity_type = 'task' AND er.from_entity_id = ?
			  AND er.to_entity_type = 'task' AND er.relationship_type = 'depends_on'
			  AND (pf.epic_id IS NULL OR pf.epic_id <> f.epic_id)
		)`, task.FeatureID, task.ID).Scan(&outsideEpic)
	if err != nil {
		return false, fmt.Errorf("failed to check relationship prerequisite scope for %s: %w", task.Key, err)
	}
	return !outsideEpic, nil
}

func legacyPrerequisitesInTaskEpic(ctx context.Context, tx *sql.Tx, task *models.Task) (bool, error) {
	if task.DependsOn == nil || *task.DependsOn == "" {
		return true, nil
	}
	var keys []string
	if err := json.Unmarshal([]byte(*task.DependsOn), &keys); err != nil || keys == nil {
		return false, nil
	}
	for _, key := range keys {
		var sameEpic bool
		err := tx.QueryRowContext(ctx, `
			SELECT EXISTS (
				SELECT 1 FROM tasks p
				JOIN features pf ON pf.id = p.feature_id
				JOIN features f ON f.id = ?
				WHERE p.key = ? AND pf.epic_id = f.epic_id
			)`, task.FeatureID, key).Scan(&sameEpic)
		if err != nil {
			return false, fmt.Errorf("failed to check legacy prerequisite %s for %s: %w", key, task.Key, err)
		}
		if !sameEpic {
			return false, nil
		}
	}
	return true, nil
}
