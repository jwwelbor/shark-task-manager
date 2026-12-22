package db

import (
	"database/sql"
	"fmt"
	"strings"
)

func dropFourDisplayViews(exec sqlExecutor) error {
	return execStatements(exec, []namedSQL{
		{"drop epic_display_data", `DROP VIEW IF EXISTS epic_display_data`},
		{"drop feature_display_data", `DROP VIEW IF EXISTS feature_display_data`},
		{"drop task_display_data", `DROP VIEW IF EXISTS task_display_data`},
		{"drop viewer_task_relationships", `DROP VIEW IF EXISTS viewer_task_relationships`},
	})
}

func recreateFourDisplayViews(exec sqlExecutor) error {
	return execStatements(exec, []namedSQL{
		{"view epic_display_data", epicDisplayDataViewSQL},
		{"view feature_display_data", featureDisplayDataViewSQL},
		{"view task_display_data", taskDisplayDataViewSQL},
		{"view viewer_task_relationships", viewerTaskRelationshipsViewSQL},
	})
}

func migrateDropPolymorphicEntityTypeChecks(db *sql.DB) error {
	notesNeed, relNeed, tagsNeed, err := checkPolymorphicRebuildNeeds(db)
	if err != nil || (!notesNeed && !relNeed && !tagsNeed) {
		return err
	}
	return runDropPolymorphicEntityTypeChecksTx(db, notesNeed, relNeed, tagsNeed)
}

func checkPolymorphicRebuildNeeds(db *sql.DB) (bool, bool, bool, error) {
	notesSQL, err := readTableCreateSQL(db, "entity_notes")
	if err != nil {
		return false, false, false, err
	}
	relSQL, err := readTableCreateSQL(db, "entity_relationships")
	if err != nil {
		return false, false, false, err
	}
	tagsSQL, err := readTableCreateSQL(db, "entity_tags")
	if err != nil {
		return false, false, false, err
	}
	notesNeed := notesSQL != "" && (strings.Contains(notesSQL, "entity_type IN (") || strings.Contains(notesSQL, "entity_type IN("))
	relNeed := relSQL != "" && (strings.Contains(relSQL, "from_entity_type IN(") || strings.Contains(relSQL, "from_entity_type IN ("))
	tagsNeed := tagsSQL != "" && strings.Contains(tagsSQL, "entity_type IN")
	return notesNeed, relNeed, tagsNeed, nil
}

func runDropPolymorphicEntityTypeChecksTx(db *sql.DB, notesNeed, relNeed, tagsNeed bool) error {
	tx, err := db.Begin()
	if err != nil {
		return fmt.Errorf("failed to begin transaction: %w", err)
	}
	defer func() { _ = tx.Rollback() }()

	if err := withStashedViewsTx(tx, func() error {
		if err := dropFourDisplayViews(tx); err != nil {
			return err
		}
		if err := applyPolymorphicRebuilds(tx, notesNeed, relNeed, tagsNeed); err != nil {
			return err
		}
		return recreateFourDisplayViews(tx)
	}); err != nil {
		return err
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("failed to commit: %w", err)
	}
	return nil
}

func applyPolymorphicRebuilds(tx *sql.Tx, notesNeed, relNeed, tagsNeed bool) error {
	if notesNeed {
		if err := rebuildEntityNotesTx(tx); err != nil {
			return fmt.Errorf("entity_notes: %w", err)
		}
	}
	if relNeed {
		if err := rebuildEntityRelationshipsTx(tx); err != nil {
			return fmt.Errorf("entity_relationships: %w", err)
		}
	}
	if tagsNeed {
		if err := rebuildEntityTagsTx(tx); err != nil {
			return fmt.Errorf("entity_tags: %w", err)
		}
	}
	return nil
}

func migrateEntityNotesExpandNoteTypes(db *sql.DB) error {
	tableSQL, err := readTableCreateSQL(db, "entity_notes")
	if err != nil || tableSQL == "" {
		return err
	}
	if strings.Contains(tableSQL, "'review'") || !strings.Contains(tableSQL, "note_type IN") {
		return nil
	}
	return rebuildEntityNotesTableWithDDL(db, `CREATE TABLE entity_notes_new (
		id INTEGER PRIMARY KEY AUTOINCREMENT, entity_type TEXT NOT NULL, entity_id INTEGER NOT NULL,
		note_type TEXT CHECK (note_type IN (
			'comment', 'decision', 'blocker', 'solution', 'reference',
			'implementation', 'testing', 'future', 'question', 'rejection',
			'requirement', 'review'
		)) NOT NULL,
		content TEXT NOT NULL, created_by TEXT,
		created_at TIMESTAMP NOT NULL DEFAULT CURRENT_TIMESTAMP, metadata TEXT
	)`)
}

func rebuildEntityNotesTableWithDDL(db *sql.DB, createNewSQL string) error {
	tx, err := db.Begin()
	if err != nil {
		return fmt.Errorf("failed to begin transaction: %w", err)
	}
	defer func() { _ = tx.Rollback() }()

	if err := withStashedViewsTx(tx, func() error {
		if err := dropFourDisplayViews(tx); err != nil {
			return err
		}
		if err := rebuildEntityNotesCommonTx(tx, createNewSQL); err != nil {
			return err
		}
		return recreateFourDisplayViews(tx)
	}); err != nil {
		return err
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("failed to commit entity_notes rebuild: %w", err)
	}
	return nil
}

func rebuildEntityNotesCommonTx(tx *sql.Tx, createNewSQL string) error {
	types := []string{"task", "feature", "epic", "bug", "change", "idea", "tech_debt"}
	stmts := []namedSQL{
		{"create entity_notes_new", createNewSQL},
		{"copy entity_notes", `INSERT INTO entity_notes_new (id, entity_type, entity_id, note_type, content, created_by, created_at, metadata) SELECT id, entity_type, entity_id, note_type, content, created_by, created_at, metadata FROM entity_notes`},
	}
	for _, et := range types {
		stmts = append(stmts, namedSQL{"drop trigger " + et, "DROP TRIGGER IF EXISTS entity_notes_cascade_delete_" + et})
	}
	stmts = append(stmts,
		namedSQL{"drop entity_notes", `DROP TABLE entity_notes`},
		namedSQL{"rename entity_notes_new", `ALTER TABLE entity_notes_new RENAME TO entity_notes`},
		namedSQL{"index idx_entity_notes_type", `CREATE INDEX IF NOT EXISTS idx_entity_notes_type ON entity_notes(note_type)`},
		namedSQL{"index idx_entity_notes_created_at", `CREATE INDEX IF NOT EXISTS idx_entity_notes_created_at ON entity_notes(created_at)`},
		namedSQL{"index idx_entity_notes_entity_type", `CREATE INDEX IF NOT EXISTS idx_entity_notes_entity_type ON entity_notes(entity_type, entity_id, note_type)`},
		namedSQL{"index idx_entity_notes_type_entity", `CREATE INDEX IF NOT EXISTS idx_entity_notes_type_entity ON entity_notes(note_type, entity_type, entity_id)`},
	)
	stmts = append(stmts, entityNotesCascadeTriggerStmts(types...)...)
	return withPreservedSequenceTx(tx, "entity_notes", func() error {
		return execStatements(tx, stmts)
	})
}

func rebuildEntityNotesTx(tx *sql.Tx) error {
	return rebuildEntityNotesCommonTx(tx, `CREATE TABLE entity_notes_new (
		id INTEGER PRIMARY KEY AUTOINCREMENT, entity_type TEXT NOT NULL, entity_id INTEGER NOT NULL,
		note_type TEXT CHECK (note_type IN (
			'comment', 'decision', 'blocker', 'solution', 'reference',
			'implementation', 'testing', 'future', 'question', 'rejection'
		)) NOT NULL,
		content TEXT NOT NULL, created_by TEXT,
		created_at TIMESTAMP NOT NULL DEFAULT CURRENT_TIMESTAMP, metadata TEXT
	)`)
}

func entityRelationshipCascadeTriggerStmts() []namedSQL {
	stmts := make([]namedSQL, 0, len(polymorphicCascadeEntities))
	for _, ent := range polymorphicCascadeEntities {
		et := string(ent.entityType)
		stmts = append(stmts, singleCascadeTrigger(
			"entity_relationships_cascade_delete_"+et,
			ent.table,
			fmt.Sprintf("DELETE FROM entity_relationships WHERE (from_entity_type = '%s' AND from_entity_id = OLD.id) OR (to_entity_type = '%s' AND to_entity_id = OLD.id);", et, et),
		))
	}
	return stmts
}

func rebuildEntityRelationshipsTx(tx *sql.Tx) error {
	allTrigs := entityRelationshipCascadeTriggerStmts()
	var recreateTrigs []namedSQL
	stmts := []namedSQL{
		{"create entity_relationships_new", `CREATE TABLE entity_relationships_new (
			id INTEGER PRIMARY KEY AUTOINCREMENT, from_entity_type TEXT NOT NULL,
			from_entity_id INTEGER NOT NULL, to_entity_type TEXT NOT NULL,
			to_entity_id INTEGER NOT NULL,
			relationship_type TEXT NOT NULL CHECK(relationship_type IN (
				'depends_on','blocks','related_to','follows',
				'spawned_from','duplicates','references','linked_to','question_blocks'
			)),
			created_at DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP,
			UNIQUE(from_entity_type, from_entity_id, to_entity_type, to_entity_id, relationship_type)
		)`},
		{"copy entity_relationships", `INSERT INTO entity_relationships_new (id, from_entity_type, from_entity_id, to_entity_type, to_entity_id, relationship_type, created_at)
			SELECT id, from_entity_type, from_entity_id, to_entity_type, to_entity_id, relationship_type, created_at FROM entity_relationships`},
	}
	for i, ent := range polymorphicCascadeEntities {
		trig := allTrigs[i]
		stmts = append(stmts, namedSQL{"drop trigger " + trig.name, "DROP TRIGGER IF EXISTS " + quoteSQLiteIdent(trig.name)})
		if exists, err := tableExists(tx, ent.table); err != nil {
			return err
		} else if exists {
			recreateTrigs = append(recreateTrigs, trig)
		}
	}
	stmts = append(stmts,
		namedSQL{"drop entity_relationships", `DROP TABLE entity_relationships`},
		namedSQL{"rename entity_relationships_new", `ALTER TABLE entity_relationships_new RENAME TO entity_relationships`},
		namedSQL{"index idx_er_from", `CREATE INDEX IF NOT EXISTS idx_er_from ON entity_relationships(from_entity_type, from_entity_id)`},
		namedSQL{"index idx_er_to", `CREATE INDEX IF NOT EXISTS idx_er_to ON entity_relationships(to_entity_type, to_entity_id)`},
		namedSQL{"index idx_er_type", `CREATE INDEX IF NOT EXISTS idx_er_type ON entity_relationships(relationship_type)`},
	)
	stmts = append(stmts, recreateTrigs...)
	return withPreservedSequenceTx(tx, "entity_relationships", func() error {
		return execStatements(tx, stmts)
	})
}

func rebuildEntityTagsTx(tx *sql.Tx) error {
	entities := []struct{ et, tbl string }{
		{"epic", "epics"}, {"feature", "features"}, {"task", "tasks"},
		{"bug", "bugs"}, {"change", "change_cards"}, {"idea", "ideas"},
		{"tech_debt", "tech_debts"},
	}
	stmts := []namedSQL{
		{"create entity_tags_new", `CREATE TABLE entity_tags_new (
			id INTEGER PRIMARY KEY AUTOINCREMENT, entity_type TEXT NOT NULL,
			entity_id INTEGER NOT NULL, tag_id INTEGER NOT NULL REFERENCES tags(id) ON DELETE CASCADE,
			created_at DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP,
			UNIQUE(entity_type, entity_id, tag_id)
		)`},
		{"copy entity_tags", `INSERT INTO entity_tags_new (id, entity_type, entity_id, tag_id, created_at) SELECT id, entity_type, entity_id, tag_id, created_at FROM entity_tags`},
	}
	for _, e := range entities {
		stmts = append(stmts, namedSQL{"drop tag trigger " + e.et, "DROP TRIGGER IF EXISTS entity_tags_cascade_delete_" + e.et})
	}
	stmts = append(stmts,
		namedSQL{"drop entity_tags", `DROP TABLE entity_tags`},
		namedSQL{"rename entity_tags_new", `ALTER TABLE entity_tags_new RENAME TO entity_tags`},
		namedSQL{"index idx_entity_tags_entity", `CREATE INDEX IF NOT EXISTS idx_entity_tags_entity ON entity_tags(entity_type, entity_id)`},
		namedSQL{"index idx_entity_tags_tag", `CREATE INDEX IF NOT EXISTS idx_entity_tags_tag ON entity_tags(tag_id)`},
		namedSQL{"index idx_entity_tags_tag_entity", `CREATE INDEX IF NOT EXISTS idx_entity_tags_tag_entity ON entity_tags(tag_id, entity_type)`},
	)
	for _, e := range entities {
		stmts = append(stmts, singleCascadeTrigger(
			"entity_tags_cascade_delete_"+e.et, e.tbl,
			fmt.Sprintf("DELETE FROM entity_tags WHERE entity_type = '%s' AND entity_id = OLD.id;", e.et),
		))
	}
	return withPreservedSequenceTx(tx, "entity_tags", func() error {
		return execStatements(tx, stmts)
	})
}
