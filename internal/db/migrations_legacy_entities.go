package db

import (
	"database/sql"
	"fmt"
	"strings"
)

func migrateBugAndChangeCardTables(db *sql.DB) error {
	if err := ensureLegacyBugsTable(db); err != nil {
		return err
	}
	return ensureLegacyChangeCardsTable(db)
}

func ensureLegacyBugsTable(db *sql.DB) error {
	exists, err := tableExists(db, "bugs")
	if err != nil {
		return err
	}
	var stmts []namedSQL
	if !exists {
		stmts = append(stmts, namedSQL{"table bugs", `CREATE TABLE bugs (
			id INTEGER PRIMARY KEY AUTOINCREMENT, key TEXT NOT NULL UNIQUE,
			title TEXT NOT NULL, slug TEXT, description TEXT,
			status TEXT NOT NULL DEFAULT 'reported',
			severity TEXT NOT NULL CHECK (severity IN ('critical', 'high', 'medium', 'low')) DEFAULT 'medium',
			linked_entity_type TEXT, linked_entity_key TEXT,
			context_data TEXT, file_path TEXT,
			created_at TIMESTAMP NOT NULL DEFAULT CURRENT_TIMESTAMP,
			updated_at TIMESTAMP NOT NULL DEFAULT CURRENT_TIMESTAMP
		)`})
	}
	stmts = append(stmts,
		namedSQL{"index idx_bugs_key", `CREATE UNIQUE INDEX IF NOT EXISTS idx_bugs_key ON bugs(key)`},
		namedSQL{"index idx_bugs_status", `CREATE INDEX IF NOT EXISTS idx_bugs_status ON bugs(status)`},
		namedSQL{"index idx_bugs_severity", `CREATE INDEX IF NOT EXISTS idx_bugs_severity ON bugs(severity)`},
		namedSQL{"index idx_bugs_linked_entity_type", `CREATE INDEX IF NOT EXISTS idx_bugs_linked_entity_type ON bugs(linked_entity_type)`},
		namedSQL{"index idx_bugs_slug", `CREATE INDEX IF NOT EXISTS idx_bugs_slug ON bugs(slug)`},
		namedSQL{"trigger bugs_updated_at", updatedAtTriggerSQL("bugs")},
	)
	return execStatements(db, stmts)
}

func ensureLegacyChangeCardsTable(db *sql.DB) error {
	exists, err := tableExists(db, "change_cards")
	if err != nil {
		return err
	}
	var stmts []namedSQL
	if !exists {
		stmts = append(stmts, namedSQL{"table change_cards", `CREATE TABLE change_cards (
			id INTEGER PRIMARY KEY AUTOINCREMENT, key TEXT NOT NULL UNIQUE,
			title TEXT NOT NULL, description TEXT,
			status TEXT NOT NULL DEFAULT 'proposed',
			priority INTEGER CHECK (priority >= 1 AND priority <= 10) DEFAULT 5,
			requested_by TEXT, assigned_to TEXT,
			epic_id INTEGER REFERENCES epics(id),
			feature_id INTEGER REFERENCES features(id),
			related_task_id INTEGER REFERENCES tasks(id),
			justification TEXT, impact_analysis TEXT, rollback_plan TEXT,
			slug TEXT, file_path TEXT,
			created_at TIMESTAMP NOT NULL DEFAULT CURRENT_TIMESTAMP,
			updated_at TIMESTAMP NOT NULL DEFAULT CURRENT_TIMESTAMP
		)`})
	}
	stmts = append(stmts, baselineChangeCardsIndexStatements()...)
	stmts = append(stmts, namedSQL{"trigger change_cards_updated_at", updatedAtTriggerSQL("change_cards")})
	return execStatements(db, stmts)
}

func migrateEntityNotesExpandEntityTypes(db *sql.DB) error {
	tableSQL, err := readTableCreateSQL(db, "entity_notes")
	if err != nil || tableSQL == "" {
		return err
	}
	if strings.Contains(tableSQL, "'bug'") {
		return nil
	}
	if !strings.Contains(tableSQL, "'epic'") && !strings.Contains(tableSQL, "'feature'") {
		return nil
	}
	return rebuildEntityNotesExpandTypes(db)
}

func rebuildEntityNotesExpandTypes(db *sql.DB) error {
	tx, err := db.Begin()
	if err != nil {
		return fmt.Errorf("failed to begin transaction: %w", err)
	}
	defer func() { _ = tx.Rollback() }()

	stmts := []namedSQL{
		{"create entity_notes_new", `CREATE TABLE entity_notes_new (
			id INTEGER PRIMARY KEY AUTOINCREMENT,
			entity_type TEXT NOT NULL CHECK (entity_type IN ('epic', 'feature', 'task', 'bug', 'change')),
			entity_id INTEGER NOT NULL,
			note_type TEXT CHECK (note_type IN (
				'comment', 'decision', 'blocker', 'solution', 'reference',
				'implementation', 'testing', 'future', 'question', 'rejection'
			)) NOT NULL,
			content TEXT NOT NULL, created_by TEXT,
			created_at TIMESTAMP NOT NULL DEFAULT CURRENT_TIMESTAMP,
			metadata TEXT
		)`},
		{"copy entity_notes", `INSERT INTO entity_notes_new SELECT * FROM entity_notes`},
		{"drop epic_display_data", `DROP VIEW IF EXISTS epic_display_data`},
		{"drop feature_display_data", `DROP VIEW IF EXISTS feature_display_data`},
		{"drop task_display_data", `DROP VIEW IF EXISTS task_display_data`},
		{"drop task trigger", `DROP TRIGGER IF EXISTS entity_notes_cascade_delete_task`},
		{"drop feature trigger", `DROP TRIGGER IF EXISTS entity_notes_cascade_delete_feature`},
		{"drop epic trigger", `DROP TRIGGER IF EXISTS entity_notes_cascade_delete_epic`},
		{"drop entity_notes", `DROP TABLE entity_notes`},
		{"rename entity_notes_new", `ALTER TABLE entity_notes_new RENAME TO entity_notes`},
		{"index idx_entity_notes_type", `CREATE INDEX IF NOT EXISTS idx_entity_notes_type ON entity_notes(note_type)`},
		{"index idx_entity_notes_created_at", `CREATE INDEX IF NOT EXISTS idx_entity_notes_created_at ON entity_notes(created_at)`},
		{"index idx_entity_notes_entity_type", `CREATE INDEX IF NOT EXISTS idx_entity_notes_entity_type ON entity_notes(entity_type, entity_id, note_type)`},
		{"index idx_entity_notes_type_entity", `CREATE INDEX IF NOT EXISTS idx_entity_notes_type_entity ON entity_notes(note_type, entity_type, entity_id)`},
	}
	stmts = append(stmts, entityNotesCascadeTriggerStmts("task", "feature", "epic", "bug", "change")...)
	if err := withStashedViewsTx(tx, func() error {
		return withPreservedSequenceTx(tx, "entity_notes", func() error {
			return execStatements(tx, stmts)
		})
	}); err != nil {
		return err
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("failed to commit entity_notes migration: %w", err)
	}
	return nil
}

func migrateBugsLinkedEntityColumns(db *sql.DB) error {
	exists, err := tableExists(db, "bugs")
	if err != nil || !exists {
		return err
	}
	return addColumnsIfMissing(db, []columnMigrationSpec{
		{"bugs", "linked_entity_type", "linked_entity_type TEXT"},
		{"bugs", "linked_entity_key", "linked_entity_key TEXT"},
		{"bugs", "context_data", "context_data TEXT"},
	})
}

func migrateChangeCardContextData(db *sql.DB) error {
	exists, err := tableExists(db, "change_cards")
	if err != nil || !exists {
		return err
	}
	return addColumnsIfMissing(db, []columnMigrationSpec{
		{"change_cards", "context_data", "context_data TEXT"},
	})
}

func migrateBugAndChangeCardDocuments(db *sql.DB) error {
	entityDocsExists, err := tableExists(db, "entity_documents")
	if err != nil || entityDocsExists {
		return err
	}
	return execStatements(db, []namedSQL{
		{"table bug_documents", `CREATE TABLE IF NOT EXISTS bug_documents (
			bug_id INTEGER NOT NULL, document_id INTEGER NOT NULL,
			created_at TIMESTAMP NOT NULL DEFAULT CURRENT_TIMESTAMP,
			PRIMARY KEY (bug_id, document_id),
			FOREIGN KEY (bug_id) REFERENCES bugs(id) ON DELETE CASCADE,
			FOREIGN KEY (document_id) REFERENCES documents(id) ON DELETE CASCADE
		)`},
		{"index idx_bug_documents_bug_id", `CREATE INDEX IF NOT EXISTS idx_bug_documents_bug_id ON bug_documents(bug_id)`},
		{"index idx_bug_documents_document_id", `CREATE INDEX IF NOT EXISTS idx_bug_documents_document_id ON bug_documents(document_id)`},
		{"table change_card_documents", `CREATE TABLE IF NOT EXISTS change_card_documents (
			change_card_id INTEGER NOT NULL, document_id INTEGER NOT NULL,
			created_at TIMESTAMP NOT NULL DEFAULT CURRENT_TIMESTAMP,
			PRIMARY KEY (change_card_id, document_id),
			FOREIGN KEY (change_card_id) REFERENCES change_cards(id) ON DELETE CASCADE,
			FOREIGN KEY (document_id) REFERENCES documents(id) ON DELETE CASCADE
		)`},
		{"index idx_change_card_documents_change_card_id", `CREATE INDEX IF NOT EXISTS idx_change_card_documents_change_card_id ON change_card_documents(change_card_id)`},
		{"index idx_change_card_documents_document_id", `CREATE INDEX IF NOT EXISTS idx_change_card_documents_document_id ON change_card_documents(document_id)`},
	})
}

func migrateTechDebtTable(db *sql.DB) error {
	exists, err := tableExists(db, "tech_debts")
	if err != nil {
		return err
	}
	var stmts []namedSQL
	if !exists {
		stmts = append(stmts, namedSQL{"table tech_debts", `CREATE TABLE tech_debts (
			id INTEGER PRIMARY KEY AUTOINCREMENT, key TEXT NOT NULL UNIQUE,
			title TEXT NOT NULL, slug TEXT, description TEXT,
			status TEXT NOT NULL DEFAULT 'identified',
			category TEXT NOT NULL CHECK (category IN (
				'code-quality', 'architecture', 'dependency', 'testing', 'performance', 'documentation'
			)) DEFAULT 'code-quality',
			severity TEXT NOT NULL CHECK (severity IN ('critical', 'high', 'medium', 'low')) DEFAULT 'medium',
			effort_estimate TEXT, context_data TEXT, file_path TEXT,
			created_at TIMESTAMP NOT NULL DEFAULT CURRENT_TIMESTAMP,
			updated_at TIMESTAMP NOT NULL DEFAULT CURRENT_TIMESTAMP
		)`})
	}
	stmts = append(stmts,
		namedSQL{"index idx_tech_debts_key", `CREATE UNIQUE INDEX IF NOT EXISTS idx_tech_debts_key ON tech_debts(key)`},
		namedSQL{"index idx_tech_debts_status", `CREATE INDEX IF NOT EXISTS idx_tech_debts_status ON tech_debts(status)`},
		namedSQL{"index idx_tech_debts_severity", `CREATE INDEX IF NOT EXISTS idx_tech_debts_severity ON tech_debts(severity)`},
		namedSQL{"index idx_tech_debts_category", `CREATE INDEX IF NOT EXISTS idx_tech_debts_category ON tech_debts(category)`},
		namedSQL{"index idx_tech_debts_slug", `CREATE INDEX IF NOT EXISTS idx_tech_debts_slug ON tech_debts(slug)`},
		namedSQL{"trigger tech_debts_updated_at", updatedAtTriggerSQL("tech_debts")},
	)
	return execStatements(db, stmts)
}
