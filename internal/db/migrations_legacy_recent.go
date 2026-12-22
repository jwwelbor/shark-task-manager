package db

import (
	"database/sql"
	"fmt"
	"strings"

	"github.com/jwwelbor/shark-task-manager/internal/models"
	"github.com/jwwelbor/shark-task-manager/internal/searchindex"
)

func migrateEntityClaimsTable(exec sqlExecutor) error {
	return execStatements(exec, []namedSQL{
		{"table entity_claims", `CREATE TABLE IF NOT EXISTS entity_claims (
			id INTEGER PRIMARY KEY AUTOINCREMENT, entity_type TEXT NOT NULL,
			entity_key TEXT NOT NULL, claimed_by TEXT NOT NULL, session_id TEXT NOT NULL,
			claimed_at TIMESTAMP NOT NULL DEFAULT CURRENT_TIMESTAMP,
			last_heartbeat TIMESTAMP NOT NULL DEFAULT CURRENT_TIMESTAMP,
			progress REAL, note TEXT, UNIQUE(entity_type, entity_key)
		)`},
		{"index idx_entity_claims_key", `CREATE INDEX IF NOT EXISTS idx_entity_claims_key ON entity_claims(entity_type, entity_key)`},
		{"index idx_entity_claims_heartbeat", `CREATE INDEX IF NOT EXISTS idx_entity_claims_heartbeat ON entity_claims(last_heartbeat)`},
	})
}

func migrateEntityClaimsAddHarness(exec sqlExecutor) error {
	return addColumnsIfMissing(exec, []columnMigrationSpec{
		{"entity_claims", "harness", "harness TEXT"},
		{"entity_claims", "harness_version", "harness_version TEXT"},
		{"entity_claims", "harness_model", "harness_model TEXT"},
	})
}

func migrateSearchFTS(db *sql.DB) error {
	return withMigrationTx(db, func(tx *sql.Tx) error {
		return migrateSearchFTSExec(tx)
	})
}

func migrateSearchFTSExec(exec sqlExecutor) error {
	if _, err := exec.Exec(`DROP TABLE IF EXISTS task_search_fts`); err != nil {
		return fmt.Errorf("failed to drop legacy task_search_fts table: %w", err)
	}
	tableSQL, err := readTableCreateSQL(exec, "entity_search_fts")
	if err != nil {
		return fmt.Errorf("failed to inspect entity_search_fts schema: %w", err)
	}
	if tableSQL != "" && normalizeCanonicalMasterSQL(tableSQL) != normalizeCanonicalMasterSQL(searchindex.CreateTableSQL()) {
		if _, err := exec.Exec(`DROP TABLE entity_search_fts`); err != nil {
			return fmt.Errorf("failed to replace entity_search_fts with canonical schema: %w", err)
		}
		tableSQL = ""
	}
	if tableSQL == "" {
		if _, err := exec.Exec(searchindex.CreateTableSQL()); err != nil {
			return fmt.Errorf("failed to create entity_search_fts: %w", err)
		}
	}
	return execStatements(exec, []namedSQL{
		{"clear entity_search_fts", `DELETE FROM entity_search_fts`},
		{"backfill entity_search_fts", searchindex.RebuildSQL()},
	})
}

// ensureSearchFTSRebuiltIfMissing creates and repopulates entity_search_fts
// whenever it is absent or uses the stale "key unindexed" schema.
func ensureSearchFTSRebuiltIfMissing(exec sqlExecutor) error {
	if _, err := exec.Exec(`DROP TABLE IF EXISTS task_search_fts`); err != nil {
		return fmt.Errorf("failed to drop legacy task_search_fts table: %w", err)
	}
	tableSQL, err := readTableCreateSQL(exec, "entity_search_fts")
	if err != nil {
		return fmt.Errorf("failed to inspect entity_search_fts schema: %w", err)
	}
	if tableSQL == "" || normalizeCanonicalMasterSQL(tableSQL) != normalizeCanonicalMasterSQL(searchindex.CreateTableSQL()) {
		return migrateSearchFTSExec(exec)
	}
	return nil
}

func workSessionsIndexStatements() []namedSQL {
	return []namedSQL{
		{"index idx_work_sessions_task_id", `CREATE INDEX IF NOT EXISTS idx_work_sessions_task_id ON work_sessions(task_id)`},
		{"index idx_work_sessions_agent_id", `CREATE INDEX IF NOT EXISTS idx_work_sessions_agent_id ON work_sessions(agent_id)`},
		{"index idx_work_sessions_started_at", `CREATE INDEX IF NOT EXISTS idx_work_sessions_started_at ON work_sessions(started_at)`},
		{"index idx_work_sessions_entity", `CREATE INDEX IF NOT EXISTS idx_work_sessions_entity ON work_sessions(entity_type, entity_key)`},
		{"index idx_work_sessions_active", `CREATE INDEX IF NOT EXISTS idx_work_sessions_active ON work_sessions(entity_type, entity_key, ended_at) WHERE ended_at IS NULL`},
	}
}

func migrateWorkSessionsEntityGenericTx(tx *sql.Tx) error {
	exists, err := tableExists(tx, "work_sessions")
	if err != nil || !exists {
		return err
	}
	hasEntityKey, err := columnExists(tx, "work_sessions", "entity_key")
	if err != nil {
		return err
	}
	if hasEntityKey {
		// Backfill missing entity_key rows left by an interrupted legacy copy
		// (R4-F4 destination-existence sibling sweep).
		if _, err := tx.Exec(`UPDATE work_sessions SET entity_key = (SELECT t.key FROM tasks t WHERE t.id = work_sessions.task_id) WHERE entity_type = 'task' AND entity_key IS NULL AND task_id IS NOT NULL`); err != nil {
			return fmt.Errorf("backfill missing work_sessions.entity_key: %w", err)
		}
		return execStatements(tx, workSessionsIndexStatements())
	}
	return rebuildWorkSessionsEntityGenericTx(tx)
}

func rebuildWorkSessionsEntityGenericTx(tx *sql.Tx) error {
	stmts := []namedSQL{
		{"create work_sessions_new", `CREATE TABLE work_sessions_new (
			id INTEGER PRIMARY KEY AUTOINCREMENT, entity_type TEXT NOT NULL DEFAULT 'task',
			entity_key TEXT, task_id INTEGER, agent_id TEXT, session_id TEXT,
			started_at TIMESTAMP NOT NULL, ended_at TIMESTAMP, outcome TEXT,
			session_notes TEXT, context_snapshot TEXT,
			created_at TIMESTAMP DEFAULT CURRENT_TIMESTAMP,
			FOREIGN KEY (task_id) REFERENCES tasks(id) ON DELETE CASCADE
		)`},
		{"copy work_sessions", `INSERT INTO work_sessions_new (
			id, entity_type, entity_key, task_id, agent_id,
			started_at, ended_at, outcome, session_notes, context_snapshot, created_at
		) SELECT ws.id, 'task', t.key, ws.task_id, ws.agent_id,
			ws.started_at, ws.ended_at, ws.outcome, ws.session_notes, ws.context_snapshot, ws.created_at
		FROM work_sessions ws LEFT JOIN tasks t ON t.id = ws.task_id`},
		{"drop work_sessions", `DROP TABLE work_sessions`},
		{"rename work_sessions_new", `ALTER TABLE work_sessions_new RENAME TO work_sessions`},
		{"index idx_work_sessions_task_id", `CREATE INDEX IF NOT EXISTS idx_work_sessions_task_id ON work_sessions(task_id)`},
		{"index idx_work_sessions_agent_id", `CREATE INDEX IF NOT EXISTS idx_work_sessions_agent_id ON work_sessions(agent_id)`},
		{"index idx_work_sessions_started_at", `CREATE INDEX IF NOT EXISTS idx_work_sessions_started_at ON work_sessions(started_at)`},
		{"index idx_work_sessions_entity", `CREATE INDEX IF NOT EXISTS idx_work_sessions_entity ON work_sessions(entity_type, entity_key)`},
		{"index idx_work_sessions_active", `CREATE INDEX IF NOT EXISTS idx_work_sessions_active ON work_sessions(entity_type, entity_key, ended_at) WHERE ended_at IS NULL`},
	}
	return withStashedViewsTx(tx, func() error {
		if err := dropFourDisplayViews(tx); err != nil {
			return err
		}
		if err := withPreservedSequenceTx(tx, "work_sessions", func() error {
			return execStatements(tx, stmts)
		}); err != nil {
			return err
		}
		return recreateFourDisplayViews(tx)
	})
}

func migrateEntityNotesDropNoteTypeCheckTx(tx *sql.Tx) error {
	tableSQL, err := readTableCreateSQL(tx, "entity_notes")
	if err != nil || tableSQL == "" || !strings.Contains(tableSQL, "note_type IN") {
		return err
	}
	return rebuildEntityNotesTableWithDDLTx(tx, `CREATE TABLE entity_notes_new (
		id INTEGER PRIMARY KEY AUTOINCREMENT, entity_type TEXT NOT NULL,
		entity_id INTEGER NOT NULL, note_type TEXT NOT NULL, content TEXT NOT NULL,
		created_by TEXT, created_at TIMESTAMP NOT NULL DEFAULT CURRENT_TIMESTAMP, metadata TEXT
	)`)
}

func migrateAdvanceGuardConsumptions(exec sqlExecutor) error {
	return execStatements(exec, []namedSQL{
		{"table advance_guard_consumptions", `CREATE TABLE IF NOT EXISTS advance_guard_consumptions (
			id INTEGER PRIMARY KEY AUTOINCREMENT, entity_type TEXT NOT NULL,
			entity_id INTEGER NOT NULL, session_id TEXT NOT NULL,
			from_status TEXT NOT NULL, outcome TEXT NOT NULL,
			consumed_at DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP,
			UNIQUE(entity_type, entity_id, session_id, from_status, outcome)
		)`},
		{"index idx_advance_guard_lookup", `CREATE INDEX IF NOT EXISTS idx_advance_guard_lookup ON advance_guard_consumptions(entity_type, entity_id, session_id, from_status, outcome)`},
	})
}

func migrateQuestionsTable(exec sqlExecutor) error {
	stmts := []namedSQL{
		{"create questions table", `CREATE TABLE IF NOT EXISTS questions (
			id INTEGER PRIMARY KEY AUTOINCREMENT,
			key TEXT NOT NULL UNIQUE CHECK (key GLOB 'Q[0-9][0-9][0-9]' AND key <> 'Q000'),
			title TEXT NOT NULL, slug TEXT, description TEXT, status TEXT NOT NULL,
			summary TEXT NOT NULL, blocking INTEGER NOT NULL DEFAULT 0 CHECK (blocking IN (0, 1)),
			requester TEXT NOT NULL, context_data TEXT, file_path TEXT, size INTEGER,
			created_at TIMESTAMP NOT NULL DEFAULT CURRENT_TIMESTAMP,
			updated_at TIMESTAMP NOT NULL DEFAULT CURRENT_TIMESTAMP
		)`},
		{"create questions unique key index", `CREATE UNIQUE INDEX IF NOT EXISTS idx_questions_key_unique ON questions(key)`},
		{"create questions key lookup index", `CREATE INDEX IF NOT EXISTS idx_questions_key_lookup ON questions(key)`},
		{"create questions bounded list index", `CREATE INDEX IF NOT EXISTS idx_questions_status_requester_blocking_key ON questions(status, requester, blocking, key)`},
		{"create questions updated_at trigger", updatedAtTriggerSQL("questions")},
	}
	stmts = append(stmts, cascadeTriggerStatementsForEntity(cascadeEntityDef{models.EntityTypeQuestion, "questions", ""})...)
	return execStatements(exec, stmts)
}

func migrateQuestionDraftsToOpen(exec sqlExecutor) error {
	ids, err := findConfiguredQuestionDraftIDs(exec)
	if err != nil {
		return err
	}
	for _, id := range ids {
		if _, err := exec.Exec(`UPDATE questions SET status = 'open' WHERE id = ?`, id); err != nil {
			return fmt.Errorf("convert Question draft record %d to open: %w", id, err)
		}
	}
	return nil
}

func findConfiguredQuestionDraftIDs(exec sqlExecutor) ([]int64, error) {
	rows, err := exec.Query(`SELECT id, context_data FROM questions WHERE status = 'draft'`)
	if err != nil {
		return nil, fmt.Errorf("find predecessor Question draft records: %w", err)
	}
	defer func() { _ = rows.Close() }()

	var ids []int64
	for rows.Next() {
		var id int64
		var cd sql.NullString
		if err := rows.Scan(&id, &cd); err != nil {
			return nil, fmt.Errorf("scan predecessor Question draft record: %w", err)
		}
		var ptr *string
		if cd.Valid {
			ptr = &cd.String
		}
		if state, decodeErr := models.DecodeQuestionState(ptr); decodeErr == nil && state != nil {
			ids = append(ids, id)
		}
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate predecessor Question draft records: %w", err)
	}
	return ids, nil
}

func migrateQuestionBlocksRelationshipTypeTx(tx *sql.Tx) error {
	schema, err := readTableCreateSQL(tx, "entity_relationships")
	if err != nil {
		return fmt.Errorf("read entity_relationships schema: %w", err)
	}
	if strings.Contains(schema, "'question_blocks'") {
		return nil
	}
	return withStashedViewsTx(tx, func() error {
		return rebuildQuestionBlocksRelationshipTx(tx)
	})
}

func rebuildQuestionBlocksRelationshipTx(tx *sql.Tx) error {
	if err := dropFourDisplayViews(tx); err != nil {
		return fmt.Errorf("drop dependent view: %w", err)
	}
	if _, err := tx.Exec(`DROP TRIGGER IF EXISTS entity_relationships_cascade_delete_question`); err != nil {
		return fmt.Errorf("drop dependent trigger: %w", err)
	}
	if err := rebuildEntityRelationshipsTx(tx); err != nil {
		return fmt.Errorf("rebuild entity_relationships: %w", err)
	}
	if err := recreateFourDisplayViews(tx); err != nil {
		return fmt.Errorf("recreate dependent view: %w", err)
	}
	qTrig := singleCascadeTrigger(
		"entity_relationships_cascade_delete_question", "questions",
		`DELETE FROM entity_relationships WHERE (from_entity_type = 'question' AND from_entity_id = OLD.id) OR (to_entity_type = 'question' AND to_entity_id = OLD.id);`,
	)
	if _, err := tx.Exec(qTrig.sql); err != nil {
		return fmt.Errorf("recreate question trigger: %w", err)
	}
	return nil
}
