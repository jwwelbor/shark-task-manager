package db

import (
	"database/sql"
	"encoding/json"
	"strings"
	"testing"
)

const legacyV36ChangeCardsSQL = `CREATE TABLE change_cards (
	id INTEGER PRIMARY KEY AUTOINCREMENT,
	key TEXT NOT NULL UNIQUE,
	title TEXT NOT NULL,
	description TEXT,
	status TEXT NOT NULL DEFAULT 'proposed',
	priority INTEGER CHECK (priority >= 1 AND priority <= 10) DEFAULT 5,
	requested_by TEXT,
	assigned_to TEXT,
	epic_id INTEGER REFERENCES epics(id),
	feature_id INTEGER REFERENCES features(id),
	related_task_id INTEGER REFERENCES tasks(id),
	justification TEXT,
	impact_analysis TEXT,
	rollback_plan TEXT,
	slug TEXT,
	file_path TEXT,
	created_at TIMESTAMP NOT NULL DEFAULT CURRENT_TIMESTAMP,
	updated_at TIMESTAMP NOT NULL DEFAULT CURRENT_TIMESTAMP,
	context_data TEXT,
	size INTEGER NULL
)`

const legacyV36ViewerRelationshipsViewSQL = `CREATE VIEW viewer_task_relationships AS
SELECT
  t.id AS task_id,
  (SELECT COALESCE(json_group_array(json_object(
    'direction', CASE WHEN er.from_entity_type = 'task' AND er.from_entity_id = t.id THEN 'outgoing' ELSE 'incoming' END,
    'relationship_type', er.relationship_type,
    'entity_type', CASE WHEN er.from_entity_type = 'task' AND er.from_entity_id = t.id THEN er.to_entity_type ELSE er.from_entity_type END,
    'entity_key', CASE
      WHEN er.from_entity_type = 'task' AND er.from_entity_id = t.id THEN COALESCE(
        (SELECT key FROM tasks WHERE id = er.to_entity_id AND er.to_entity_type = 'task'),
        (SELECT key FROM change_cards WHERE id = er.to_entity_id AND er.to_entity_type = 'change_card'),
        ''
      )
      ELSE COALESCE(
        (SELECT key FROM tasks WHERE id = er.from_entity_id AND er.from_entity_type = 'task'),
        (SELECT key FROM change_cards WHERE id = er.from_entity_id AND er.from_entity_type = 'change_card'),
        ''
      )
    END
  )), '[]')
  FROM entity_relationships er
  WHERE (er.from_entity_type = 'task' AND er.from_entity_id = t.id)
     OR (er.to_entity_type = 'task' AND er.to_entity_id = t.id)
  ) AS relationships_json
FROM tasks t`

func seedLegacyV36Tables(t *testing.T, sqlDB *sql.DB) {
	t.Helper()
	stmts := []string{
		`CREATE TABLE task_notes (id INTEGER PRIMARY KEY, task_id INTEGER, note_type TEXT, content TEXT)`,
		`CREATE INDEX idx_task_notes_task_id ON task_notes(task_id)`,
		`INSERT INTO task_notes (task_id, note_type, content) VALUES (1, 'comment', 'legacy')`,
		`CREATE TABLE task_notes_backup (id INTEGER PRIMARY KEY, content TEXT)`,
		`INSERT INTO task_notes_backup (content) VALUES ('backup')`,
		`CREATE TABLE task_relationships (id INTEGER PRIMARY KEY, from_task_id INTEGER, to_task_id INTEGER, relationship_type TEXT)`,
		`CREATE INDEX idx_task_relationships_from ON task_relationships(from_task_id)`,
		`INSERT INTO task_relationships (from_task_id, to_task_id, relationship_type) VALUES (1, 2, 'depends_on')`,
		`CREATE TABLE feature_relationships (id INTEGER PRIMARY KEY, from_feature_id INTEGER, to_feature_id INTEGER, relationship_type TEXT)`,
		`INSERT INTO feature_relationships (from_feature_id, to_feature_id, relationship_type) VALUES (1, 2, 'related_to')`,
		`CREATE TABLE epic_relationships (id INTEGER PRIMARY KEY, from_epic_id INTEGER, to_epic_id INTEGER, relationship_type TEXT)`,
		`INSERT INTO epic_relationships (from_epic_id, to_epic_id, relationship_type) VALUES (1, 2, 'related_to')`,
	}
	for _, stmt := range stmts {
		if _, err := sqlDB.Exec(stmt); err != nil {
			t.Fatalf("seed legacy table (%s): %v", stmt, err)
		}
	}
}

func downgradeChangeCardsAndViewToV36(t *testing.T, sqlDB *sql.DB) {
	t.Helper()
	dropViews := []string{
		`DROP VIEW IF EXISTS viewer_task_relationships`,
		`DROP VIEW IF EXISTS task_display_data`,
		`DROP VIEW IF EXISTS feature_display_data`,
		`DROP VIEW IF EXISTS epic_display_data`,
	}
	for _, stmt := range dropViews {
		if _, err := sqlDB.Exec(stmt); err != nil {
			t.Fatalf("drop view (%s): %v", stmt, err)
		}
	}
	stmts := []string{
		`DROP TABLE change_cards`,
		legacyV36ChangeCardsSQL,
		`CREATE UNIQUE INDEX idx_change_cards_key ON change_cards(key)`,
		`CREATE INDEX idx_change_cards_status ON change_cards(status)`,
		`CREATE INDEX idx_change_cards_epic_id ON change_cards(epic_id)`,
		`CREATE INDEX idx_change_cards_feature_id ON change_cards(feature_id)`,
		`CREATE INDEX idx_change_cards_slug ON change_cards(slug)`,
		epicDisplayDataViewSQL,
		featureDisplayDataViewSQL,
		taskDisplayDataViewSQL,
		legacyV36ViewerRelationshipsViewSQL,
		`INSERT INTO schema_version (version) VALUES (36)`,
	}
	for _, stmt := range stmts {
		if _, err := sqlDB.Exec(stmt); err != nil {
			t.Fatalf("downgrade to v36 (%s): %v", stmt, err)
		}
	}
}

func dropNonV36CascadeTriggers(t *testing.T, sqlDB *sql.DB) {
	t.Helper()
	rows, err := sqlDB.Query(`SELECT name FROM sqlite_master WHERE type='trigger' AND name LIKE '%_cascade_delete_%'`)
	if err != nil {
		t.Fatalf("list cascade triggers: %v", err)
	}
	var names []string
	for rows.Next() {
		var name string
		if err := rows.Scan(&name); err != nil {
			t.Fatalf("scan trigger name: %v", err)
		}
		names = append(names, name)
	}
	_ = rows.Close()
	for _, name := range names {
		if _, err := sqlDB.Exec(`DROP TRIGGER IF EXISTS ` + name); err != nil {
			t.Fatalf("drop trigger %s: %v", name, err)
		}
	}
}

// seedPopulatedV36Fixture builds a real v36-shaped SQLite database populated with
// all 9 entity types, legacy tables, bare change_cards FKs, the old 5-type
// viewer_task_relationships view, and task_history rows requiring backfill.
func seedPopulatedV36Fixture(t *testing.T, sqlDB *sql.DB) ([]seededEntity, []seededEntity) {
	t.Helper()
	if err := applyBaselineV37Schema(sqlDB); err != nil {
		t.Fatalf("apply baseline schema for v36 fixture: %v", err)
	}
	dropNonV36CascadeTriggers(t, sqlDB)
	downgradeChangeCardsAndViewToV36(t, sqlDB)
	seedLegacyV36Tables(t, sqlDB)

	docID, tagID := seedSharedDocAndTag(t, sqlDB)
	groupA, groupB := seedNineEntities(t, sqlDB, "A"), seedNineEntities(t, sqlDB, "B")
	for _, e := range groupA {
		seedChildRowsForEntity(t, sqlDB, e, docID, tagID, groupA[8].id)
	}
	for _, e := range groupB {
		seedChildRowsForEntity(t, sqlDB, e, docID, tagID, groupB[8].id)
	}
	taskID := groupA[0].id
	thStmts := []sqlQuery{
		{`INSERT INTO task_history (task_id, old_status, new_status, agent, notes, forced, rejection_reason, timestamp) VALUES (?, 'todo', 'in_progress', 'dev', 'start', 0, NULL, '2026-12-22 01:00:00')`, []any{taskID}},
		{`INSERT INTO task_history (task_id, old_status, new_status, agent, notes, forced, rejection_reason, timestamp) VALUES (?, 'in_progress', 'review', 'qa', 'needs work', 0, 'missing check', '2026-12-22 02:00:00')`, []any{taskID}},
	}
	for _, s := range thStmts {
		if _, err := sqlDB.Exec(s.q, s.args...); err != nil {
			t.Fatalf("seed task_history: %v", err)
		}
	}
	return groupA, groupB
}

func runMigrateV37Tx(t *testing.T, sqlDB *sql.DB) error {
	t.Helper()
	return runMigrationV37WithFKOff(sqlDB)
}

type fkTarget struct {
	epicID        int64
	featureID     int64
	relatedTaskID int64
}

func seedChangeCardIsolationRows(t *testing.T, sqlDB *sql.DB) (fkTarget, fkTarget) {
	t.Helper()
	execID := func(q string, args ...any) int64 {
		res, err := sqlDB.Exec(q, args...)
		if err != nil {
			t.Fatalf("seed isolation (%s): %v", q, err)
		}
		id, _ := res.LastInsertId()
		return id
	}
	t1 := fkTarget{
		epicID: execID(`INSERT INTO epics (key, title, status, priority) VALUES ('E50', 'E50', 'draft', 'medium')`),
	}
	t1.featureID = execID(`INSERT INTO features (epic_id, key, title, status) VALUES (?, 'E50-F01', 'F50', 'draft')`, t1.epicID)
	t1.relatedTaskID = execID(`INSERT INTO tasks (feature_id, key, title, status) VALUES (?, 'T-E50-F01-001', 'T50', 'todo')`, t1.featureID)

	t2 := fkTarget{
		epicID: execID(`INSERT INTO epics (key, title, status, priority) VALUES ('E51', 'E51', 'draft', 'medium')`),
	}
	t2.featureID = execID(`INSERT INTO features (epic_id, key, title, status) VALUES (?, 'E51-F01', 'F51', 'draft')`, t2.epicID)

	rows := []sqlQuery{
		{`INSERT INTO change_cards (key, title, epic_id, feature_id, related_task_id, slug, context_data, size, created_at) VALUES ('CC-ISO-TASK', 'Task FK', ?, ?, ?, 'cc-iso-task', '{"k":"v"}', 3, '2026-12-01 00:00:00')`, []any{t1.epicID, t1.featureID, t1.relatedTaskID}},
		{`INSERT INTO change_cards (key, title, epic_id, feature_id, related_task_id, slug, context_data, size, created_at) VALUES ('CC-ISO-FEAT', 'Feat FK', ?, ?, NULL, 'cc-iso-feat', '{"k":"f"}', 5, '2026-12-02 00:00:00')`, []any{t1.epicID, t2.featureID}},
		{`INSERT INTO change_cards (key, title, epic_id, feature_id, related_task_id, slug, context_data, size, created_at) VALUES ('CC-ISO-EPIC', 'Epic FK', ?, NULL, NULL, 'cc-iso-epic', '{"k":"e"}', 8, '2026-12-03 00:00:00')`, []any{t2.epicID}},
		{`INSERT INTO change_cards (key, title, epic_id, feature_id, related_task_id, slug) VALUES ('CC-ISO-NULL', 'All Null', NULL, NULL, NULL, 'cc-iso-null')`, nil},
	}
	for _, r := range rows {
		execID(r.q, r.args...)
	}
	return t1, t2
}

func assertChangeCardFKs(t *testing.T, sqlDB *sql.DB, key string, wantEpic, wantFeat, wantTask bool) {
	t.Helper()
	var epicID, featID, taskID sql.NullInt64
	err := sqlDB.QueryRow(`SELECT epic_id, feature_id, related_task_id FROM change_cards WHERE key = ?`, key).Scan(&epicID, &featID, &taskID)
	if err != nil {
		t.Fatalf("query change_card %s: %v", key, err)
	}
	if epicID.Valid != wantEpic || featID.Valid != wantFeat || taskID.Valid != wantTask {
		t.Errorf("%s FKs valid=(%v,%v,%v), want (%v,%v,%v)", key, epicID.Valid, featID.Valid, taskID.Valid, wantEpic, wantFeat, wantTask)
	}
}

func assertChangeCardsSchemaAndViews(t *testing.T, sqlDB *sql.DB) {
	t.Helper()
	entries := readSQLiteMasterEntries(t, sqlDB)
	indexes := []string{"idx_change_cards_key", "idx_change_cards_status", "idx_change_cards_epic_id", "idx_change_cards_feature_id", "idx_change_cards_slug"}
	for _, idx := range indexes {
		if _, ok := entries["index:"+idx]; !ok {
			t.Errorf("missing change_cards index %s", idx)
		}
	}
	if _, ok := entries["trigger:change_cards_updated_at"]; !ok {
		t.Errorf("missing change_cards_updated_at trigger")
	}
	views := []string{"epic_display_data", "feature_display_data", "task_display_data", "viewer_task_relationships", "custom_cc_view"}
	for _, v := range views {
		if _, ok := entries["view:"+v]; !ok {
			t.Errorf("missing view %s after rebuild", v)
		}
		var n int
		if err := sqlDB.QueryRow(`SELECT COUNT(*) FROM ` + v).Scan(&n); err != nil {
			t.Errorf("view %s not queryable: %v", v, err)
		}
	}
	assertLegacyObjectsAbsent(t, entries)
	assertIntegrityAndFKClean(t, sqlDB)
}

func assertChangeCardFKDeleteIsolation(t *testing.T, sqlDB *sql.DB, t1, t2 fkTarget) {
	t.Helper()
	if _, err := sqlDB.Exec(`DELETE FROM tasks WHERE id = ?`, t1.relatedTaskID); err != nil {
		t.Fatalf("delete task1: %v", err)
	}
	assertChangeCardFKs(t, sqlDB, "CC-ISO-TASK", true, true, false)

	if _, err := sqlDB.Exec(`DELETE FROM features WHERE id = ?`, t2.featureID); err != nil {
		t.Fatalf("delete feature2: %v", err)
	}
	assertChangeCardFKs(t, sqlDB, "CC-ISO-FEAT", true, false, false)

	if _, err := sqlDB.Exec(`DELETE FROM epics WHERE id = ?`, t2.epicID); err != nil {
		t.Fatalf("delete epic2: %v", err)
	}
	assertChangeCardFKs(t, sqlDB, "CC-ISO-EPIC", false, false, false)
	assertChangeCardFKs(t, sqlDB, "CC-ISO-NULL", false, false, false)

	var ctxData, slug, createdAt string
	var size int
	err := sqlDB.QueryRow(`SELECT context_data, slug, size, CAST(created_at AS TEXT) FROM change_cards WHERE key = 'CC-ISO-TASK'`).Scan(&ctxData, &slug, &size, &createdAt)
	if err != nil || ctxData != `{"k":"v"}` || slug != "cc-iso-task" || size != 3 || createdAt != "2026-12-01 00:00:00" {
		t.Errorf("CC-ISO-TASK metadata altered: ctx=%q slug=%q size=%d created=%q err=%v", ctxData, slug, size, createdAt, err)
	}
	if _, err := sqlDB.Exec(`INSERT INTO change_cards (key, title) VALUES ('CC-ISO-NULL', 'dup')`); err == nil {
		t.Errorf("expected UNIQUE constraint error for duplicate change_cards key")
	}
}

func TestV37_ChangeCardsFKRebuild_OnDeleteSetNull(t *testing.T) {
	sqlDB := openRawTempSQLite(t)
	seedPopulatedV36Fixture(t, sqlDB)
	t1, t2 := seedChangeCardIsolationRows(t, sqlDB)
	if _, err := sqlDB.Exec(`CREATE VIEW custom_cc_view AS SELECT id, key FROM change_cards`); err != nil {
		t.Fatalf("create custom_cc_view: %v", err)
	}

	if err := runMigrateV37Tx(t, sqlDB); err != nil {
		t.Fatalf("TC-006a migrateV37 failed: %v", err)
	}
	assertChangeCardsSchemaAndViews(t, sqlDB)
	assertChangeCardFKDeleteIsolation(t, sqlDB, t1, t2)

	var thCount, backfilled int
	_ = sqlDB.QueryRow(`SELECT COUNT(*) FROM task_history`).Scan(&thCount)
	_ = sqlDB.QueryRow(`SELECT COUNT(*) FROM entity_history WHERE entity_type='task' AND rejection_reason='missing check'`).Scan(&backfilled)
	if thCount != 2 || backfilled != 1 {
		t.Errorf("expected task_history=2 (preserved) and backfilled rejection_reason=1, got %d and %d", thCount, backfilled)
	}

	// Skip check: second run must NOT drop/rename change_cards (rootpage unchanged).
	var rootBefore, rootAfter int
	if err := sqlDB.QueryRow(`SELECT rootpage FROM sqlite_master WHERE type='table' AND name='change_cards'`).Scan(&rootBefore); err != nil {
		t.Fatalf("read rootpage before: %v", err)
	}
	if err := runMigrateV37Tx(t, sqlDB); err != nil {
		t.Fatalf("second migrateV37 failed: %v", err)
	}
	if err := sqlDB.QueryRow(`SELECT rootpage FROM sqlite_master WHERE type='table' AND name='change_cards'`).Scan(&rootAfter); err != nil {
		t.Fatalf("read rootpage after: %v", err)
	}
	if rootBefore != rootAfter {
		t.Errorf("expected skip-check to preserve change_cards rootpage %d, got %d", rootBefore, rootAfter)
	}
}

func TestTC006a_MigrateV37RollbackOnInjectedFailure(t *testing.T) {
	sqlDB := openRawTempSQLite(t)
	seedPopulatedV36Fixture(t, sqlDB)
	if _, err := sqlDB.Exec(`CREATE TRIGGER abort_eh_backfill BEFORE INSERT ON entity_history BEGIN SELECT RAISE(ABORT, 'injected backfill failure'); END`); err != nil {
		t.Fatalf("seed abort trigger: %v", err)
	}
	if err := migrateV37(nil); err == nil {
		t.Fatalf("expected error when migrateV37 called with nil tx")
	}
	fkTx, txErr := sqlDB.Begin()
	if txErr != nil {
		t.Fatalf("begin fk-on tx: %v", txErr)
	}
	fkErr := migrateV37(fkTx)
	_ = fkTx.Rollback()
	if fkErr == nil || !strings.Contains(fkErr.Error(), "PRAGMA foreign_keys = 1") {
		t.Fatalf("expected fail-closed error when PRAGMA foreign_keys = 1, got: %v", fkErr)
	}
	err := runMigrateV37Tx(t, sqlDB)
	if err == nil || !strings.Contains(err.Error(), "migration v37") || !strings.Contains(err.Error(), "injected backfill failure") {
		t.Fatalf("expected wrapped migration v37 error on injected failure, got: %v", err)
	}
	assertRollbackStatePreserved(t, sqlDB)
}

func assertRollbackStatePreserved(t *testing.T, sqlDB *sql.DB) {
	t.Helper()
	var maxVer, legacyExists int
	_ = sqlDB.QueryRow(`SELECT MAX(version) FROM schema_version`).Scan(&maxVer)
	_ = sqlDB.QueryRow(`SELECT COUNT(*) FROM sqlite_master WHERE type='table' AND name='task_notes_backup'`).Scan(&legacyExists)
	if maxVer != 36 || legacyExists != 1 {
		t.Errorf("expected full rollback to v36 with task_notes_backup intact, got version=%d legacyExists=%d", maxVer, legacyExists)
	}
	var viewSQL string
	if err := sqlDB.QueryRow(`SELECT sql FROM sqlite_master WHERE type='view' AND name='viewer_task_relationships'`).Scan(&viewSQL); err != nil {
		t.Fatalf("read viewer_task_relationships sql: %v", err)
	}
	if !strings.Contains(viewSQL, "'change_card'") {
		t.Errorf("expected pre-v37 viewer_task_relationships SQL after rollback, got: %s", viewSQL)
	}
	hasSetNull, fkErr := changeCardsHasAllSetNullFKs(sqlDB)
	if fkErr != nil || hasSetNull {
		t.Errorf("expected pre-v37 bare change_cards FKs after rollback, got hasSetNull=%v err=%v", hasSetNull, fkErr)
	}
}

func TestV37_PolymorphicCascadeDeletes_AllNineTypes(t *testing.T) {
	sqlDB := openRawTempSQLite(t)
	groupA, groupB := seedPopulatedV36Fixture(t, sqlDB)

	if err := runMigrateV37Tx(t, sqlDB); err != nil {
		t.Fatalf("TC-005 migrateV37 failed: %v", err)
	}

	var trigCount, ccSprintTrig int
	if err := sqlDB.QueryRow(`SELECT COUNT(*) FROM sqlite_master WHERE type='trigger' AND name LIKE '%_cascade_delete_%'`).Scan(&trigCount); err != nil || trigCount != 80 {
		t.Fatalf("expected 80 cascade triggers after v37 upgrade, got %d (err=%v)", trigCount, err)
	}
	_ = sqlDB.QueryRow(`SELECT COUNT(*) FROM sqlite_master WHERE type='trigger' AND name='sprint_assignments_cascade_delete_change_card'`).Scan(&ccSprintTrig)
	if ccSprintTrig != 1 {
		t.Errorf("expected sprint_assignments_cascade_delete_change_card trigger")
	}

	deleteAndVerifyCascades(t, sqlDB, groupA, groupB)
	assertUpgradedViewerViewResolvesNineTypes(t, sqlDB, groupB)
	assertIntegrityAndFKClean(t, sqlDB)
}

func seedBidirectionalTaskRelationships(t *testing.T, sqlDB *sql.DB, hubTaskID int64, entities []seededEntity) {
	t.Helper()
	for _, e := range entities {
		if _, err := sqlDB.Exec(`INSERT INTO entity_relationships (from_entity_type, from_entity_id, to_entity_type, to_entity_id, relationship_type) VALUES ('task', ?, ?, ?, 'depends_on')`, hubTaskID, e.entityType, e.id); err != nil {
			t.Fatalf("seed outgoing rel %s: %v", e.entityType, err)
		}
		if _, err := sqlDB.Exec(`INSERT INTO entity_relationships (from_entity_type, from_entity_id, to_entity_type, to_entity_id, relationship_type) VALUES (?, ?, 'task', ?, 'blocks')`, e.entityType, e.id, hubTaskID); err != nil {
			t.Fatalf("seed incoming rel %s: %v", e.entityType, err)
		}
	}
}

func insertViewerHubTask(t *testing.T, sqlDB *sql.DB, entities []seededEntity) int64 {
	t.Helper()
	var featureID int64
	for _, e := range entities {
		if e.entityType == "feature" {
			featureID = e.id
			break
		}
	}
	if featureID == 0 {
		t.Fatalf("missing feature entity in fixture")
	}
	res, err := sqlDB.Exec(`INSERT INTO tasks (feature_id, key, title, status) VALUES (?, 'T-VIEWER-HUB-9TYPES', 'Viewer Hub', 'todo')`, featureID)
	if err != nil {
		t.Fatalf("insert viewer hub task: %v", err)
	}
	id, err := res.LastInsertId()
	if err != nil {
		t.Fatalf("viewer hub task id: %v", err)
	}
	return id
}

func assertUpgradedViewerViewResolvesNineTypes(t *testing.T, sqlDB *sql.DB, entities []seededEntity) {
	t.Helper()
	hubTaskID := insertViewerHubTask(t, sqlDB, entities)
	seedBidirectionalTaskRelationships(t, sqlDB, hubTaskID, entities)
	var raw string
	if err := sqlDB.QueryRow(`SELECT relationships_json FROM viewer_task_relationships WHERE task_id = ?`, hubTaskID).Scan(&raw); err != nil {
		t.Fatalf("query upgraded viewer_task_relationships: %v", err)
	}
	var rels []map[string]string
	if err := json.Unmarshal([]byte(raw), &rels); err != nil {
		t.Fatalf("unmarshal relationships_json: %v (%s)", err, raw)
	}
	if len(rels) != 18 {
		t.Fatalf("expected exactly 18 relationships on upgraded view, got %d: %s", len(rels), raw)
	}
	assertAllNineDirectionalKeysResolved(t, rels, entities)
}

func expectedEntityKeys(entities []seededEntity) map[string]string {
	keys := make(map[string]string, len(entities))
	for _, e := range entities {
		keys[e.entityType] = e.key
	}
	return keys
}

func assertAllNineDirectionalKeysResolved(t *testing.T, rels []map[string]string, entities []seededEntity) {
	t.Helper()
	expectedKeys := expectedEntityKeys(entities)
	seen := map[string]map[string]bool{"outgoing": {}, "incoming": {}}
	for _, r := range rels {
		et, ek := r["entity_type"], r["entity_key"]
		if ek == "" {
			t.Errorf("empty entity_key on upgraded viewer_task_relationships: %+v", r)
			continue
		}
		if dirMap, ok := seen[r["direction"]]; ok && ek == expectedKeys[et] {
			dirMap[et] = true
		}
	}
	for et, key := range expectedKeys {
		if !seen["outgoing"][et] || !seen["incoming"][et] {
			t.Errorf("entity_type %s (key=%s) missing resolved directional key (out=%v in=%v)", et, key, seen["outgoing"][et], seen["incoming"][et])
		}
	}
}
