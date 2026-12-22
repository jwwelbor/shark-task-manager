package db

import (
	"database/sql"
	"fmt"
)

func migrateSprintTables(exec sqlExecutor) error {
	if err := ensureSprintsBaseTable(exec); err != nil {
		return err
	}
	if err := ensureSprintAssignmentsTable(exec); err != nil {
		return err
	}
	return ensureSprintCapacityTable(exec)
}

func ensureSprintsBaseTable(exec sqlExecutor) error {
	exists, err := tableExists(exec, "sprints")
	if err != nil {
		return err
	}
	var stmts []namedSQL
	if !exists {
		stmts = append(stmts,
			namedSQL{"table sprints", `CREATE TABLE IF NOT EXISTS sprints (
				id INTEGER PRIMARY KEY AUTOINCREMENT, key TEXT NOT NULL UNIQUE,
				name TEXT NOT NULL, goal TEXT, start_date DATE NOT NULL, end_date DATE NOT NULL,
				status TEXT NOT NULL DEFAULT 'planning', slug TEXT, file_path TEXT,
				created_at TIMESTAMP NOT NULL DEFAULT CURRENT_TIMESTAMP,
				updated_at TIMESTAMP NOT NULL DEFAULT CURRENT_TIMESTAMP,
				CHECK (start_date < end_date)
			)`},
			namedSQL{"index idx_sprints_active_one", `CREATE UNIQUE INDEX IF NOT EXISTS idx_sprints_active_one ON sprints(status) WHERE status = 'active'`},
		)
	}
	stmts = append(stmts,
		namedSQL{"index idx_sprints_key", `CREATE UNIQUE INDEX IF NOT EXISTS idx_sprints_key ON sprints(key)`},
		namedSQL{"index idx_sprints_status", `CREATE INDEX IF NOT EXISTS idx_sprints_status ON sprints(status)`},
		namedSQL{"index idx_sprints_slug", `CREATE INDEX IF NOT EXISTS idx_sprints_slug ON sprints(slug)`},
		namedSQL{"trigger sprints_updated_at", updatedAtTriggerSQL("sprints")},
	)
	return execStatements(exec, stmts)
}

func ensureSprintAssignmentsTable(exec sqlExecutor) error {
	exists, err := tableExists(exec, "sprint_assignments")
	if err != nil {
		return err
	}
	var stmts []namedSQL
	if !exists {
		stmts = append(stmts, namedSQL{"table sprint_assignments", `CREATE TABLE IF NOT EXISTS sprint_assignments (
			id INTEGER PRIMARY KEY AUTOINCREMENT, sprint_id INTEGER NOT NULL,
			entity_type TEXT NOT NULL, entity_id INTEGER NOT NULL,
			assigned_at TIMESTAMP NOT NULL DEFAULT CURRENT_TIMESTAMP, removed_at TIMESTAMP,
			FOREIGN KEY (sprint_id) REFERENCES sprints(id) ON DELETE CASCADE
		)`})
	}
	stmts = append(stmts,
		namedSQL{"index idx_sprint_assignments_sprint", `CREATE INDEX IF NOT EXISTS idx_sprint_assignments_sprint ON sprint_assignments(sprint_id)`},
		namedSQL{"index idx_sprint_assignments_entity", `CREATE INDEX IF NOT EXISTS idx_sprint_assignments_entity ON sprint_assignments(entity_type, entity_id)`},
		namedSQL{"index idx_sprint_assignments_active_one", `CREATE UNIQUE INDEX IF NOT EXISTS idx_sprint_assignments_active_one ON sprint_assignments(entity_type, entity_id) WHERE removed_at IS NULL`},
		singleCascadeTrigger("sprint_assignments_cascade_delete_task", "tasks", `DELETE FROM sprint_assignments WHERE entity_type = 'task' AND entity_id = OLD.id;`),
		singleCascadeTrigger("sprint_assignments_cascade_delete_bug", "bugs", `DELETE FROM sprint_assignments WHERE entity_type = 'bug' AND entity_id = OLD.id;`),
		singleCascadeTrigger("sprint_assignments_cascade_delete_change_card", "change_cards", `DELETE FROM sprint_assignments WHERE entity_type = 'change_card' AND entity_id = OLD.id;`),
		singleCascadeTrigger("sprint_assignments_cascade_delete_tech_debt", "tech_debts", `DELETE FROM sprint_assignments WHERE entity_type = 'tech_debt' AND entity_id = OLD.id;`),
	)
	return execStatements(exec, stmts)
}

func ensureSprintCapacityTable(exec sqlExecutor) error {
	exists, err := tableExists(exec, "sprint_capacity")
	if err != nil {
		return err
	}
	var stmts []namedSQL
	if !exists {
		stmts = append(stmts, namedSQL{"table sprint_capacity", `CREATE TABLE IF NOT EXISTS sprint_capacity (
			id INTEGER PRIMARY KEY AUTOINCREMENT, sprint_id INTEGER NOT NULL,
			agent_type TEXT NOT NULL, capacity_points REAL NOT NULL DEFAULT 0,
			allocated_points REAL,
			created_at TIMESTAMP NOT NULL DEFAULT CURRENT_TIMESTAMP,
			updated_at TIMESTAMP NOT NULL DEFAULT CURRENT_TIMESTAMP,
			FOREIGN KEY (sprint_id) REFERENCES sprints(id) ON DELETE CASCADE,
			UNIQUE (sprint_id, agent_type)
		)`})
	}
	stmts = append(stmts,
		namedSQL{"index idx_sprint_capacity_sprint", `CREATE INDEX IF NOT EXISTS idx_sprint_capacity_sprint ON sprint_capacity(sprint_id)`},
		namedSQL{"trigger sprint_capacity_updated_at", updatedAtTriggerSQL("sprint_capacity")},
	)
	return execStatements(exec, stmts)
}

func migrateSprintCompletionsTable(exec sqlExecutor) error {
	return execStatements(exec, []namedSQL{
		{"table sprint_completions", `CREATE TABLE IF NOT EXISTS sprint_completions (
			id INTEGER PRIMARY KEY AUTOINCREMENT, sprint_id INTEGER NOT NULL UNIQUE,
			completed_at TIMESTAMP NOT NULL DEFAULT CURRENT_TIMESTAMP,
			planned_entity_count INTEGER NOT NULL DEFAULT 0,
			completed_entity_count INTEGER NOT NULL DEFAULT 0,
			carried_over_count INTEGER NOT NULL DEFAULT 0,
			dropped_count INTEGER NOT NULL DEFAULT 0,
			planned_size_sum REAL, completed_size_sum REAL, carryover_mode TEXT NOT NULL,
			next_sprint_id INTEGER,
			FOREIGN KEY (sprint_id) REFERENCES sprints(id) ON DELETE CASCADE,
			FOREIGN KEY (next_sprint_id) REFERENCES sprints(id)
		)`},
		{"index idx_sprint_completions_sprint", `CREATE INDEX IF NOT EXISTS idx_sprint_completions_sprint ON sprint_completions(sprint_id)`},
	})
}

func migrateSprintAdmissionEvidenceTables(exec sqlExecutor) error {
	return execStatements(exec, []namedSQL{
		{"table sprint_admission_overrides", `CREATE TABLE IF NOT EXISTS sprint_admission_overrides (
			id INTEGER PRIMARY KEY AUTOINCREMENT, sprint_id INTEGER NOT NULL,
			entity_type TEXT NOT NULL, entity_id INTEGER NOT NULL,
			reason TEXT NOT NULL, requested_by TEXT NOT NULL, reason_code TEXT NOT NULL,
			created_at TIMESTAMP NOT NULL DEFAULT CURRENT_TIMESTAMP,
			FOREIGN KEY (sprint_id) REFERENCES sprints(id) ON DELETE CASCADE,
			UNIQUE (sprint_id, entity_type, entity_id)
		)`},
		{"table sprint_goal_reviews", `CREATE TABLE IF NOT EXISTS sprint_goal_reviews (
			id INTEGER PRIMARY KEY AUTOINCREMENT, sprint_id INTEGER NOT NULL,
			goal TEXT NOT NULL, before_result TEXT NOT NULL, after_result TEXT NOT NULL,
			reviewer TEXT NOT NULL,
			outcome TEXT NOT NULL CHECK (outcome IN ('accepted', 'rejected')),
			reviewed_at TIMESTAMP NOT NULL DEFAULT CURRENT_TIMESTAMP,
			FOREIGN KEY (sprint_id) REFERENCES sprints(id) ON DELETE CASCADE
		)`},
		{"index idx_sprint_goal_reviews_latest", `CREATE INDEX IF NOT EXISTS idx_sprint_goal_reviews_latest ON sprint_goal_reviews (sprint_id, reviewed_at DESC, id DESC)`},
	})
}

var sprintOrderBackfillSQL = `WITH sprint_max AS MATERIALIZED (
	SELECT
		sa.sprint_id,
		CASE WHEN COALESCE(MAX(sa.sprint_order), 0) > 0 THEN MAX(sa.sprint_order) ELSE 0 END AS max_order
	FROM sprint_assignments sa
	WHERE sa.removed_at IS NULL
	GROUP BY sa.sprint_id
),
ranked AS MATERIALIZED (
	SELECT
		sa.id,
		COALESCE(sm.max_order, 0) + ROW_NUMBER() OVER (
			PARTITION BY sa.sprint_id
			ORDER BY ` + epochSecondsExpr("sa.assigned_at") + ` ASC, sa.id ASC
		) AS new_order
	FROM sprint_assignments sa
	INNER JOIN sprints sp ON sp.id = sa.sprint_id
	LEFT JOIN sprint_max sm ON sm.sprint_id = sa.sprint_id
	WHERE sp.status IN ('planning', 'active')
	  AND sa.removed_at IS NULL
	  AND sa.sprint_order IS NULL
)
UPDATE sprint_assignments
SET sprint_order = (SELECT r.new_order FROM ranked r WHERE r.id = sprint_assignments.id)
WHERE id IN (SELECT id FROM ranked)`

func migrateSprintAssignmentsAddSprintOrder(db *sql.DB) error {
	return withMigrationTx(db, func(tx *sql.Tx) error {
		return migrateSprintAssignmentsAddSprintOrderExec(tx)
	})
}

func migrateSprintAssignmentsAddSprintOrderExec(exec sqlExecutor) error {
	exists, err := columnExists(exec, "sprint_assignments", "sprint_order")
	if err != nil {
		return err
	}
	var stmts []namedSQL
	if !exists {
		stmts = append(stmts, namedSQL{"add sprint_assignments.sprint_order", `ALTER TABLE sprint_assignments ADD COLUMN sprint_order INTEGER`})
	}
	// Always backfill active/planning NULL sprint_order rows even when the
	// column already existed from an interrupted pre-fix attempt (R4-F4).
	stmts = append(stmts,
		namedSQL{"backfill sprint_order", sprintOrderBackfillSQL},
		namedSQL{"index idx_sprint_assignments_order_unique", `CREATE UNIQUE INDEX IF NOT EXISTS idx_sprint_assignments_order_unique
			ON sprint_assignments(sprint_id, sprint_order) WHERE sprint_order IS NOT NULL AND removed_at IS NULL`},
	)
	return execStatements(exec, stmts)
}

func migrateDropSprintActiveIndex(exec sqlExecutor) error {
	if _, err := exec.Exec(`DROP INDEX IF EXISTS idx_sprints_active_one`); err != nil {
		return fmt.Errorf("failed to drop idx_sprints_active_one: %w", err)
	}
	return nil
}

func migrateAddTagsAndEntityTags(exec sqlExecutor) error {
	stmts := []namedSQL{
		{"table tags", `CREATE TABLE IF NOT EXISTS tags (
			id INTEGER PRIMARY KEY AUTOINCREMENT,
			name TEXT NOT NULL UNIQUE COLLATE NOCASE,
			created_at DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP,
			updated_at DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP
		)`},
		{"index idx_tags_name", `CREATE UNIQUE INDEX IF NOT EXISTS idx_tags_name ON tags(name)`},
		{"index idx_tags_created_at", `CREATE INDEX IF NOT EXISTS idx_tags_created_at ON tags(created_at)`},
		{"table entity_tags", `CREATE TABLE IF NOT EXISTS entity_tags (
			id INTEGER PRIMARY KEY AUTOINCREMENT, entity_type TEXT NOT NULL CHECK (entity_type IN ('epic', 'feature', 'task', 'bug', 'change', 'idea')),
			entity_id INTEGER NOT NULL, tag_id INTEGER NOT NULL REFERENCES tags(id) ON DELETE CASCADE,
			created_at DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP,
			UNIQUE(entity_type, entity_id, tag_id)
		)`},
		{"index idx_entity_tags_entity", `CREATE INDEX IF NOT EXISTS idx_entity_tags_entity ON entity_tags(entity_type, entity_id)`},
		{"index idx_entity_tags_tag", `CREATE INDEX IF NOT EXISTS idx_entity_tags_tag ON entity_tags(tag_id)`},
		{"index idx_entity_tags_tag_entity", `CREATE INDEX IF NOT EXISTS idx_entity_tags_tag_entity ON entity_tags(tag_id, entity_type)`},
	}
	for _, e := range []struct{ et, tbl string }{
		{"epic", "epics"}, {"feature", "features"}, {"task", "tasks"},
		{"bug", "bugs"}, {"change", "change_cards"}, {"idea", "ideas"},
	} {
		stmts = append(stmts, singleCascadeTrigger(
			"entity_tags_cascade_delete_"+e.et, e.tbl,
			fmt.Sprintf("DELETE FROM entity_tags WHERE entity_type = '%s' AND entity_id = OLD.id;", e.et),
		))
	}
	return execStatements(exec, stmts)
}

func migrateAddSizeColumns(exec sqlExecutor) error {
	return addColumnsIfMissing(exec, []columnMigrationSpec{
		{"epics", "size", "size INTEGER NULL"},
		{"features", "size", "size INTEGER NULL"},
		{"tasks", "size", "size INTEGER NULL"},
		{"bugs", "size", "size INTEGER NULL"},
		{"change_cards", "size", "size INTEGER NULL"},
		{"ideas", "size", "size INTEGER NULL"},
		{"tech_debts", "size", "size INTEGER NULL"},
	})
}
