package db

import (
	"database/sql"
	"fmt"
)

func migrateAddEntityRelationships(exec sqlExecutor) error {
	return execStatements(exec, []namedSQL{
		{"table entity_relationships", `CREATE TABLE IF NOT EXISTS entity_relationships (
			id INTEGER PRIMARY KEY AUTOINCREMENT,
			from_entity_type TEXT NOT NULL CHECK(from_entity_type IN ('epic','feature','task','bug','change')),
			from_entity_id INTEGER NOT NULL,
			to_entity_type TEXT NOT NULL CHECK(to_entity_type IN ('epic','feature','task','bug','change')),
			to_entity_id INTEGER NOT NULL,
			relationship_type TEXT NOT NULL CHECK(relationship_type IN (
				'depends_on','blocks','related_to','follows',
				'spawned_from','duplicates','references','linked_to','question_blocks'
			)),
			created_at DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP,
			UNIQUE(from_entity_type, from_entity_id, to_entity_type, to_entity_id, relationship_type)
		)`},
		{"index idx_er_from", `CREATE INDEX IF NOT EXISTS idx_er_from ON entity_relationships(from_entity_type, from_entity_id)`},
		{"index idx_er_to", `CREATE INDEX IF NOT EXISTS idx_er_to ON entity_relationships(to_entity_type, to_entity_id)`},
		{"index idx_er_type", `CREATE INDEX IF NOT EXISTS idx_er_type ON entity_relationships(relationship_type)`},
	})
}

// MigrateDataToEntityRelationships migrates data from legacy relationship
// tables and columns into entity_relationships and returns per-phase counts.
func MigrateDataToEntityRelationships(db *sql.DB) (map[string]int64, error) {
	return migrateDataToEntityRelationshipsWithCounts(db)
}

func execCountIfTableExists(exec sqlExecutor, tbl, label, query string) (int64, error) {
	exists, err := tableExists(exec, tbl)
	if err != nil || !exists {
		return 0, err
	}
	res, err := exec.Exec(query)
	if err != nil {
		return 0, fmt.Errorf("%s failed: %w", label, err)
	}
	n, err := res.RowsAffected()
	if err != nil {
		return 0, fmt.Errorf("%s rows affected failed: %w", label, err)
	}
	return n, nil
}

func migrateChangeCardFKRelationships(exec sqlExecutor) (int64, error) {
	exists, err := tableExists(exec, "change_cards")
	if err != nil || !exists {
		return 0, err
	}
	queries := []struct{ label, sql string }{
		{"phase 4 (change_card -> epic)", `INSERT OR IGNORE INTO entity_relationships (from_entity_type, from_entity_id, to_entity_type, to_entity_id, relationship_type) SELECT 'change', cc.id, 'epic', cc.epic_id, 'related_to' FROM change_cards cc WHERE cc.epic_id IS NOT NULL`},
		{"phase 4 (change_card -> feature)", `INSERT OR IGNORE INTO entity_relationships (from_entity_type, from_entity_id, to_entity_type, to_entity_id, relationship_type) SELECT 'change', cc.id, 'feature', cc.feature_id, 'related_to' FROM change_cards cc WHERE cc.feature_id IS NOT NULL`},
		{"phase 4 (change_card -> task)", `INSERT OR IGNORE INTO entity_relationships (from_entity_type, from_entity_id, to_entity_type, to_entity_id, relationship_type) SELECT 'change', cc.id, 'task', cc.related_task_id, 'related_to' FROM change_cards cc WHERE cc.related_task_id IS NOT NULL`},
	}
	var total int64
	for _, q := range queries {
		res, err := exec.Exec(q.sql)
		if err != nil {
			return 0, fmt.Errorf("%s failed: %w", q.label, err)
		}
		n, err := res.RowsAffected()
		if err != nil {
			return 0, fmt.Errorf("%s rows affected failed: %w", q.label, err)
		}
		total += n
	}
	return total, nil
}

func verifyPhase4ChangeCardRelationships(exec sqlExecutor) error {
	exists, err := tableExists(exec, "change_cards")
	if err != nil || !exists {
		return err
	}
	cols, err := readTableColumnSet(exec, "change_cards")
	if err != nil {
		return err
	}
	specs := []struct{ col, toType string }{
		{"epic_id", "epic"},
		{"feature_id", "feature"},
		{"related_task_id", "task"},
	}
	for _, s := range specs {
		if !cols[s.col] {
			continue
		}
		qCol := quoteSQLiteIdent(s.col)
		var missing int
		q := fmt.Sprintf(
			`SELECT COUNT(*) FROM change_cards cc
			 WHERE cc.%s IS NOT NULL
			   AND NOT EXISTS (
				SELECT 1 FROM entity_relationships er
				WHERE er.from_entity_type = 'change' AND er.from_entity_id = cc.id
				  AND er.to_entity_type = ? AND er.to_entity_id = cc.%s
				  AND er.relationship_type = 'related_to'
			   )`, qCol, qCol,
		)
		if err := exec.QueryRow(q, s.toType).Scan(&missing); err != nil {
			return fmt.Errorf("verify phase 4 change_cards.%s: %w", s.col, err)
		}
		if missing > 0 {
			return fmt.Errorf("phase 4 verification failed: %d change_cards.%s relationship(s) missing", missing, s.col)
		}
	}
	return nil
}

func migratePhase2DependsOnRelationships(exec sqlExecutor) (int64, error) {
	exists, err := tableExists(exec, "tasks")
	if err != nil || !exists {
		return 0, err
	}
	cols, err := readTableColumnSet(exec, "tasks")
	if err != nil {
		return 0, err
	}
	if !cols["depends_on"] {
		return 0, nil
	}
	res, err := exec.Exec(`INSERT OR IGNORE INTO entity_relationships (from_entity_type, from_entity_id, to_entity_type, to_entity_id, relationship_type)
		 SELECT 'task', t.id, 'task', dep_t.id, 'depends_on' FROM tasks t
		 CROSS JOIN json_each(t.depends_on) AS je JOIN tasks dep_t ON dep_t.key = je.value
		 WHERE t.depends_on IS NOT NULL AND TRIM(t.depends_on) != '' AND t.depends_on != '[]' AND t.depends_on != 'null'`)
	if err != nil {
		return 0, fmt.Errorf("phase 2 (depends_on JSON) failed: %w", err)
	}
	n, err := res.RowsAffected()
	if err != nil {
		return 0, fmt.Errorf("phase 2 (depends_on JSON) rows affected failed: %w", err)
	}
	return n, verifyPhase2DependsOnRelationships(exec)
}

func verifyPhase2DependsOnRelationships(exec sqlExecutor) error {
	exists, err := tableExists(exec, "tasks")
	if err != nil || !exists {
		return err
	}
	cols, err := readTableColumnSet(exec, "tasks")
	if err != nil {
		return err
	}
	if !cols["depends_on"] {
		return nil
	}
	var missing int
	q := `SELECT COUNT(*) FROM tasks t
		CROSS JOIN json_each(t.depends_on) AS je
		JOIN tasks dep_t ON dep_t.key = je.value
		WHERE t.depends_on IS NOT NULL AND TRIM(t.depends_on) != '' AND t.depends_on != '[]' AND t.depends_on != 'null'
		  AND NOT EXISTS (
			SELECT 1 FROM entity_relationships er
			WHERE er.from_entity_type = 'task' AND er.from_entity_id = t.id
			  AND er.to_entity_type = 'task' AND er.to_entity_id = dep_t.id
			  AND er.relationship_type = 'depends_on'
		  )`
	if err := exec.QueryRow(q).Scan(&missing); err != nil {
		return fmt.Errorf("verify phase 2 depends_on: %w", err)
	}
	if missing > 0 {
		return fmt.Errorf("phase 2 verification failed: %d depends_on relationship(s) missing", missing)
	}
	return nil
}

func verifyPhase3BugLinkedRelationships(exec sqlExecutor) error {
	exists, err := tableExists(exec, "bugs")
	if err != nil || !exists {
		return err
	}
	cols, err := readTableColumnSet(exec, "bugs")
	if err != nil {
		return err
	}
	if !cols["linked_entity_type"] || !cols["linked_entity_key"] {
		return nil
	}
	var missing int
	q := `SELECT COUNT(*) FROM (
		SELECT b.id AS bug_id, b.linked_entity_type AS to_type,
			CASE b.linked_entity_type WHEN 'epic' THEN e.id WHEN 'feature' THEN f.id WHEN 'task' THEN t.id END AS to_id
		FROM bugs b
		LEFT JOIN epics e ON b.linked_entity_type = 'epic' AND e.key = b.linked_entity_key
		LEFT JOIN features f ON b.linked_entity_type = 'feature' AND f.key = b.linked_entity_key
		LEFT JOIN tasks t ON b.linked_entity_type = 'task' AND t.key = b.linked_entity_key
		WHERE b.linked_entity_type IS NOT NULL AND b.linked_entity_key IS NOT NULL
	) src
	WHERE src.to_id IS NOT NULL
	  AND NOT EXISTS (
		SELECT 1 FROM entity_relationships er
		WHERE er.from_entity_type = 'bug' AND er.from_entity_id = src.bug_id
		  AND er.to_entity_type = src.to_type AND er.to_entity_id = src.to_id
		  AND er.relationship_type = 'related_to'
	  )`
	if err := exec.QueryRow(q).Scan(&missing); err != nil {
		return fmt.Errorf("verify phase 3 bug links: %w", err)
	}
	if missing > 0 {
		return fmt.Errorf("phase 3 verification failed: %d bug linked_entity relationship(s) missing", missing)
	}
	return nil
}

func migratePhase3BugLinkedRelationships(exec sqlExecutor) (int64, error) {
	exists, err := tableExists(exec, "bugs")
	if err != nil || !exists {
		return 0, err
	}
	cols, err := readTableColumnSet(exec, "bugs")
	if err != nil {
		return 0, err
	}
	if !cols["linked_entity_type"] || !cols["linked_entity_key"] {
		return 0, nil
	}
	n, err := execCountIfTableExists(exec, "bugs", "phase 3 (bug linked_entity)",
		`INSERT OR IGNORE INTO entity_relationships (from_entity_type, from_entity_id, to_entity_type, to_entity_id, relationship_type)
		 SELECT 'bug', b.id, b.linked_entity_type,
		   CASE b.linked_entity_type WHEN 'epic' THEN e.id WHEN 'feature' THEN f.id WHEN 'task' THEN t.id END,
		   'related_to'
		 FROM bugs b
		 LEFT JOIN epics e ON b.linked_entity_type = 'epic' AND e.key = b.linked_entity_key
		 LEFT JOIN features f ON b.linked_entity_type = 'feature' AND f.key = b.linked_entity_key
		 LEFT JOIN tasks t ON b.linked_entity_type = 'task' AND t.key = b.linked_entity_key
		 WHERE b.linked_entity_type IS NOT NULL AND b.linked_entity_key IS NOT NULL`)
	if err != nil {
		return n, err
	}
	return n, verifyPhase3BugLinkedRelationships(exec)
}

func migrateChangeCardFKRelationshipsAndVerify(exec sqlExecutor) (int64, error) {
	n, err := migrateChangeCardFKRelationships(exec)
	if err != nil {
		return n, err
	}
	return n, verifyPhase4ChangeCardRelationships(exec)
}

// migrateDataToEntityRelationshipsWithCounts uses sqlExecutor (the active tx)
// for every existence check so callers never need MaxOpenConns(0).
func migrateDataToEntityRelationshipsTx(tx *sql.Tx) error {
	counts := newEntityRelMigrationCounts()
	return runEntityRelationshipPhases(tx, counts)
}

func newEntityRelMigrationCounts() map[string]int64 {
	return map[string]int64{
		"phase1_task_relationships": 0,
		"phase2_depends_on_json":    0,
		"phase3_bug_linked_entity":  0,
		"phase4_change_card_fks":    0,
		"phase5_epic_feature_rels":  0,
	}
}

func migrateDataToEntityRelationshipsWithCounts(db *sql.DB) (map[string]int64, error) {
	counts := newEntityRelMigrationCounts()
	tx, err := db.Begin()
	if err != nil {
		return nil, fmt.Errorf("failed to begin transaction: %w", err)
	}
	defer func() { _ = tx.Rollback() }()

	if err := runEntityRelationshipPhases(tx, counts); err != nil {
		return nil, err
	}
	if err := tx.Commit(); err != nil {
		return nil, fmt.Errorf("failed to commit data migration transaction: %w", err)
	}
	return counts, nil
}

func runEntityRelationshipPhases(exec sqlExecutor, counts map[string]int64) error {
	var err error
	counts["phase1_task_relationships"], err = execCountIfTableExists(exec, "task_relationships", "phase 1 (task_relationships)",
		`INSERT OR IGNORE INTO entity_relationships (from_entity_type, from_entity_id, to_entity_type, to_entity_id, relationship_type, created_at)
		 SELECT 'task', from_task_id, 'task', to_task_id, relationship_type, created_at FROM task_relationships`)
	if err != nil {
		return err
	}
	counts["phase2_depends_on_json"], err = migratePhase2DependsOnRelationships(exec)
	if err != nil {
		return err
	}
	counts["phase3_bug_linked_entity"], err = migratePhase3BugLinkedRelationships(exec)
	if err != nil {
		return err
	}
	counts["phase4_change_card_fks"], err = migrateChangeCardFKRelationshipsAndVerify(exec)
	if err != nil {
		return err
	}
	eCount, err := execCountIfTableExists(exec, "epic_relationships", "phase 5 (epic_relationships)",
		`INSERT OR IGNORE INTO entity_relationships (from_entity_type, from_entity_id, to_entity_type, to_entity_id, relationship_type, created_at)
		 SELECT 'epic', from_epic_id, 'epic', to_epic_id, relationship_type, created_at FROM epic_relationships`)
	if err != nil {
		return err
	}
	fCount, err := execCountIfTableExists(exec, "feature_relationships", "phase 5 (feature_relationships)",
		`INSERT OR IGNORE INTO entity_relationships (from_entity_type, from_entity_id, to_entity_type, to_entity_id, relationship_type, created_at)
		 SELECT 'feature', from_feature_id, 'feature', to_feature_id, relationship_type, created_at FROM feature_relationships`)
	if err != nil {
		return err
	}
	counts["phase5_epic_feature_rels"] = eCount + fCount
	return nil
}

type legacyRelationshipTableSpec struct {
	kind    string
	table   string
	fromCol string
	toCol   string
}

var legacyRelationshipTableSpecs = []legacyRelationshipTableSpec{
	{"task", "task_relationships", "from_task_id", "to_task_id"},
	{"feature", "feature_relationships", "from_feature_id", "to_feature_id"},
	{"epic", "epic_relationships", "from_epic_id", "to_epic_id"},
}

func validateLegacyRelTableShape(exec sqlExecutor, spec legacyRelationshipTableSpec) (bool, error) {
	cols, err := readTableColumnSet(exec, spec.table)
	if err != nil {
		return false, err
	}
	if !cols[spec.fromCol] || !cols[spec.toCol] || !cols["relationship_type"] {
		return false, fmt.Errorf("legacy %s missing required relationship columns (%s, %s, relationship_type)", spec.table, spec.fromCol, spec.toCol)
	}
	hasTarget, err := tableExists(exec, "entity_relationships")
	if err != nil {
		return false, err
	}
	if !hasTarget {
		return false, fmt.Errorf("entity_relationships table missing while reconciling %s", spec.table)
	}
	return cols["created_at"], nil
}

func reconcileOneLegacyRelTableExec(exec sqlExecutor, spec legacyRelationshipTableSpec) error {
	exists, err := tableExists(exec, spec.table)
	if err != nil || !exists {
		return err
	}
	qTbl := quoteSQLiteIdent(spec.table)
	var rowCount int
	if err := exec.QueryRow(`SELECT COUNT(*) FROM ` + qTbl).Scan(&rowCount); err != nil {
		return fmt.Errorf("count legacy %s rows: %w", spec.table, err)
	}
	if rowCount == 0 {
		return nil
	}
	hasCreatedAt, err := validateLegacyRelTableShape(exec, spec)
	if err != nil {
		return err
	}
	return copyAndVerifyLegacyRelRowsExec(exec, spec, qTbl, hasCreatedAt)
}

func copyAndVerifyLegacyRelRowsExec(exec sqlExecutor, spec legacyRelationshipTableSpec, qTbl string, hasCreatedAt bool) error {
	qFrom := quoteSQLiteIdent(spec.fromCol)
	qTo := quoteSQLiteIdent(spec.toCol)
	var nullCount int
	nullQ := fmt.Sprintf(`SELECT COUNT(*) FROM %s WHERE %s IS NULL OR %s IS NULL OR "relationship_type" IS NULL`, qTbl, qFrom, qTo)
	if err := exec.QueryRow(nullQ).Scan(&nullCount); err != nil {
		return fmt.Errorf("check legacy %s nulls: %w", spec.table, err)
	}
	if nullCount > 0 {
		return fmt.Errorf("legacy %s contains %d row(s) with NULL required relationship columns", spec.table, nullCount)
	}
	createdAtExpr := "CURRENT_TIMESTAMP"
	if hasCreatedAt {
		createdAtExpr = `COALESCE(r."created_at", CURRENT_TIMESTAMP)`
	}
	insertQ := fmt.Sprintf(
		`INSERT OR IGNORE INTO entity_relationships (from_entity_type, from_entity_id, to_entity_type, to_entity_id, relationship_type, created_at) SELECT ?, r.%s, ?, r.%s, r."relationship_type", %s FROM %s r`,
		qFrom, qTo, createdAtExpr, qTbl,
	)
	if _, err := exec.Exec(insertQ, spec.kind, spec.kind); err != nil {
		return fmt.Errorf("reconcile legacy %s into entity_relationships: %w", spec.table, err)
	}
	verifyQ := fmt.Sprintf(
		`SELECT COUNT(*) FROM %s r WHERE NOT EXISTS (SELECT 1 FROM entity_relationships er WHERE er.from_entity_type = ? AND er.from_entity_id = r.%s AND er.to_entity_type = ? AND er.to_entity_id = r.%s AND er.relationship_type = r."relationship_type")`,
		qTbl, qFrom, qTo,
	)
	var missing int
	if err := exec.QueryRow(verifyQ, spec.kind, spec.kind).Scan(&missing); err != nil {
		return fmt.Errorf("verify legacy %s reconciliation: %w", spec.table, err)
	}
	if missing > 0 {
		return fmt.Errorf("legacy %s reconciliation failed: %d row(s) could not be migrated into entity_relationships", spec.table, missing)
	}
	return nil
}

// reconcileLegacyRelationshipTablesExec copies any surviving rows from legacy
// task/feature/epic relationship tables into entity_relationships and verifies
// completeness before destructive drops run (fail-closed on unknown shape).
func reconcileLegacyRelationshipTablesExec(exec sqlExecutor) error {
	for _, spec := range legacyRelationshipTableSpecs {
		if err := reconcileOneLegacyRelTableExec(exec, spec); err != nil {
			return err
		}
	}
	return nil
}

func migrateDropLegacyRelationshipTablesTx(tx *sql.Tx) error {
	if err := reconcileLegacyRelationshipTablesExec(tx); err != nil {
		return err
	}
	return execStatements(tx, []namedSQL{
		{"drop task_relationships", `DROP TABLE IF EXISTS task_relationships`},
		{"drop feature_relationships", `DROP TABLE IF EXISTS feature_relationships`},
		{"drop epic_relationships", `DROP TABLE IF EXISTS epic_relationships`},
	})
}

func migrateDropLegacyRelationshipTables(db *sql.DB) error {
	return withMigrationTx(db, migrateDropLegacyRelationshipTablesTx)
}
