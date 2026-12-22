package db

import (
	"database/sql"
	"encoding/json"
	"fmt"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"github.com/jwwelbor/shark-task-manager/internal/models"
	_ "modernc.org/sqlite"
)

var (
	lineCommentRE      = regexp.MustCompile(`--[^\n]*`)
	whitespaceRE       = regexp.MustCompile(`\s+`)
	ifNotExistsRE      = regexp.MustCompile(`(?i)\bIF NOT EXISTS\s+`)
	quotedCreateTblRE  = regexp.MustCompile(`(?i)^CREATE TABLE "([^"]+)"`)
	quotedIndexOnTblRE = regexp.MustCompile(`(?i)\bON "([^"]+)"`)
	spaceBeforeParenRE = regexp.MustCompile(`\s+\(`)
	spaceAfterParenRE  = regexp.MustCompile(`\(\s+`)
	spaceBeforeCloseRE = regexp.MustCompile(`\s+\)`)
	spaceBeforeCommaRE = regexp.MustCompile(`\s+,`)
)

func openRawTempSQLite(t *testing.T) *sql.DB {
	t.Helper()
	dsn := filepath.Join(t.TempDir(), "test.db") + "?_foreign_keys=on"
	sqlDB, err := sql.Open("sqlite", dsn)
	if err != nil {
		t.Fatalf("open temp sqlite: %v", err)
	}
	t.Cleanup(func() { _ = sqlDB.Close() })
	if _, err := sqlDB.Exec("PRAGMA foreign_keys = ON"); err != nil {
		t.Fatalf("enable foreign_keys: %v", err)
	}
	return sqlDB
}

func openBaselineV37DB(t *testing.T) *sql.DB {
	t.Helper()
	sqlDB := openRawTempSQLite(t)
	if err := applyBaselineV37Schema(sqlDB); err != nil {
		t.Fatalf("applyBaselineV37Schema: %v", err)
	}
	return sqlDB
}

func normalizeMasterSQL(raw string) string {
	s := lineCommentRE.ReplaceAllString(raw, "")
	s = ifNotExistsRE.ReplaceAllString(s, "")
	s = strings.TrimSpace(strings.TrimSuffix(strings.TrimSpace(s), ";"))
	s = whitespaceRE.ReplaceAllString(s, " ")
	s = quotedCreateTblRE.ReplaceAllString(s, "CREATE TABLE $1")
	s = quotedIndexOnTblRE.ReplaceAllString(s, "ON $1")
	s = spaceBeforeCommaRE.ReplaceAllString(s, ",")
	s = spaceAfterParenRE.ReplaceAllString(s, "(")
	s = spaceBeforeCloseRE.ReplaceAllString(s, ")")
	return spaceBeforeParenRE.ReplaceAllString(s, "(")
}

func readSQLiteMasterEntries(t *testing.T, sqlDB *sql.DB) map[string]string {
	t.Helper()
	rows, err := sqlDB.Query(`SELECT type, name, COALESCE(sql, '') FROM sqlite_master WHERE name NOT LIKE 'sqlite_%' AND name NOT LIKE 'entity_search_fts_%' ORDER BY type, name`)
	if err != nil {
		t.Fatalf("query sqlite_master: %v", err)
	}
	defer func() { _ = rows.Close() }()
	entries := make(map[string]string)
	for rows.Next() {
		var typ, name, raw string
		if err := rows.Scan(&typ, &name, &raw); err != nil {
			t.Fatalf("scan sqlite_master: %v", err)
		}
		entries[typ+":"+name] = normalizeMasterSQL(raw)
	}
	if err := rows.Err(); err != nil {
		t.Fatalf("iterate sqlite_master: %v", err)
	}
	return entries
}

func assertLegacyObjectsAbsent(t *testing.T, entries map[string]string) {
	t.Helper()
	legacy := []string{
		"table:task_notes", "table:task_notes_backup", "table:task_relationships",
		"table:feature_relationships", "table:epic_relationships",
		"index:idx_task_notes_task_id", "index:idx_task_notes_type",
		"index:idx_task_notes_created_at", "index:idx_task_notes_task_type",
		"index:idx_task_notes_type_task", "index:idx_task_relationships_from",
		"index:idx_task_relationships_to", "index:idx_task_relationships_type",
		"index:idx_task_relationships_from_type", "index:idx_task_relationships_to_type",
	}
	for _, key := range legacy {
		if _, ok := entries[key]; ok {
			t.Errorf("legacy object %s must be absent in baseline v37", key)
		}
	}
}

func assertTaskHistoryAndEntityHistory(t *testing.T, sqlDB *sql.DB, entries map[string]string) {
	t.Helper()
	for _, idx := range []string{"index:idx_task_history_task_id", "index:idx_task_history_timestamp", "index:idx_task_history_rejection_reason"} {
		if _, ok := entries[idx]; !ok {
			t.Errorf("missing required index %s", idx)
		}
	}
	if rejSQL := entries["index:idx_task_history_rejection_reason"]; !strings.Contains(rejSQL, "WHERE rejection_reason IS NOT NULL") {
		t.Errorf("partial index predicate missing in %q", rejSQL)
	}
	var thCount, ehCols int
	if err := sqlDB.QueryRow(`SELECT COUNT(*) FROM task_history`).Scan(&thCount); err != nil {
		t.Fatalf("count task_history: %v", err)
	}
	if err := sqlDB.QueryRow(`SELECT COUNT(*) FROM pragma_table_info('entity_history')`).Scan(&ehCols); err != nil {
		t.Fatalf("count entity_history cols: %v", err)
	}
	if thCount != 0 || ehCols != 10 {
		t.Errorf("expected task_history=0 rows and entity_history=10 cols, got %d and %d", thCount, ehCols)
	}
}

func assertCompatViewsAndChangeCardFKs(t *testing.T, sqlDB *sql.DB, entries map[string]string) {
	t.Helper()
	for _, v := range []string{"epic_documents", "feature_documents", "task_documents", "bug_documents", "change_card_documents"} {
		for _, obj := range []string{"view:" + v, "trigger:" + v + "_insert", "trigger:" + v + "_delete"} {
			if _, ok := entries[obj]; !ok {
				t.Errorf("missing compat object %s", obj)
			}
		}
	}
	ccSQL := entries["table:change_cards"]
	if strings.Count(strings.ToUpper(ccSQL), "ON DELETE SET NULL") != 3 {
		t.Errorf("expected 3 ON DELETE SET NULL FKs on change_cards, got: %s", ccSQL)
	}
	assertIntegrityAndFKClean(t, sqlDB)
}

func assertIntegrityAndFKClean(t *testing.T, sqlDB *sql.DB) {
	t.Helper()
	var integrity string
	if err := sqlDB.QueryRow(`PRAGMA integrity_check`).Scan(&integrity); err != nil || integrity != "ok" {
		t.Errorf("integrity_check=%q err=%v", integrity, err)
	}
	var fkCount int
	if err := sqlDB.QueryRow(`SELECT COUNT(*) FROM pragma_foreign_key_check`).Scan(&fkCount); err != nil || fkCount != 0 {
		t.Errorf("foreign_key_check count=%d err=%v", fkCount, err)
	}
}

func TestTC004_BaselineV37DDLAndIndexes(t *testing.T) {
	baselineDB := openBaselineV37DB(t)
	entries := readSQLiteMasterEntries(t, baselineDB)

	assertLegacyObjectsAbsent(t, entries)
	assertTaskHistoryAndEntityHistory(t, baselineDB, entries)
	assertCompatViewsAndChangeCardFKs(t, baselineDB, entries)

	if err := applyBaselineV37Schema(baselineDB); err != nil {
		t.Fatalf("second applyBaselineV37Schema not idempotent: %v", err)
	}
	afterEntries := readSQLiteMasterEntries(t, baselineDB)
	if len(afterEntries) != len(entries) {
		t.Errorf("idempotent re-run changed object count: %d -> %d", len(entries), len(afterEntries))
	}

	v36Path := filepath.Join(t.TempDir(), "v36.db")
	v36DB, err := InitImmediateDB(v36Path)
	if err != nil {
		t.Fatalf("InitImmediateDB v36: %v", err)
	}
	t.Cleanup(func() { _ = v36DB.Close() })
	assertMatchesV36TablesAndIndexes(t, readSQLiteMasterEntries(t, v36DB), entries)
}

func assertMatchesV36TablesAndIndexes(t *testing.T, v36, v37 map[string]string) {
	t.Helper()
	skip := map[string]bool{
		"table:task_notes_backup": true, "table:change_cards": true,
		"index:idx_task_notes_task_id": true, "index:idx_task_notes_type": true,
		"index:idx_task_notes_created_at": true, "index:idx_task_notes_task_type": true,
		"index:idx_task_notes_type_task": true, "view:viewer_task_relationships": true,
	}
	for k, v36SQL := range v36 {
		if skip[k] || strings.HasPrefix(k, "trigger:") {
			continue
		}
		if v37SQL, ok := v37[k]; !ok {
			t.Errorf("v36 object %s missing in baseline v37", k)
		} else if v37SQL != v36SQL {
			t.Errorf("SQL mismatch for %s:\nv36: %s\nv37: %s", k, v36SQL, v37SQL)
		}
	}
}

type seededEntity struct {
	entityType       string
	sprintEntityType string
	table            string
	id               int64
	key              string
}

func seedNineEntities(t *testing.T, sqlDB *sql.DB, suffix string) []seededEntity {
	t.Helper()
	exec := func(q string, args ...any) int64 {
		res, err := sqlDB.Exec(q, args...)
		if err != nil {
			t.Fatalf("seed %s: %v", q, err)
		}
		id, _ := res.LastInsertId()
		return id
	}
	qNum := "901"
	if suffix == "B" {
		qNum = "902"
	}
	epicID := exec(`INSERT INTO epics (key, title, status, priority) VALUES (?, 'T', 'draft', 'medium')`, "E99-"+suffix)
	featID := exec(`INSERT INTO features (epic_id, key, title, status) VALUES (?, ?, 'T', 'draft')`, epicID, "E99-F01-"+suffix)
	taskID := exec(`INSERT INTO tasks (feature_id, key, title, status) VALUES (?, ?, 'T', 'todo')`, featID, "T-E99-F01-001-"+suffix)
	bugID := exec(`INSERT INTO bugs (key, title, status, severity) VALUES (?, 'T', 'reported', 'low')`, "B901-"+suffix)
	ccID := exec(`INSERT INTO change_cards (key, title, status) VALUES (?, 'T', 'proposed')`, "CC-901-"+suffix)
	ideaID := exec(`INSERT INTO ideas (key, title, created_date, status) VALUES (?, 'T', '2026-12-22', 'new')`, "I-2026-12-22-"+suffix)
	tdID := exec(`INSERT INTO tech_debts (key, title, status) VALUES (?, 'T', 'identified')`, "TD-901-"+suffix)
	qID := exec(`INSERT INTO questions (key, title, status, summary, requester) VALUES (?, 'T', 'open', 's', 'r')`, "Q"+qNum)
	sprintID := exec(`INSERT INTO sprints (key, name, start_date, end_date) VALUES (?, 'S', '2026-01-01', '2026-01-14')`, "S901-"+suffix)
	return []seededEntity{
		{"task", "task", "tasks", taskID, "T-E99-F01-001-" + suffix},
		{"bug", "bug", "bugs", bugID, "B901-" + suffix},
		{"change", "change_card", "change_cards", ccID, "CC-901-" + suffix},
		{"idea", "idea", "ideas", ideaID, "I-2026-12-22-" + suffix},
		{"tech_debt", "tech_debt", "tech_debts", tdID, "TD-901-" + suffix},
		{"question", "question", "questions", qID, "Q" + qNum},
		{"feature", "feature", "features", featID, "E99-F01-" + suffix},
		{"epic", "epic", "epics", epicID, "E99-" + suffix},
		{"sprint", "", "sprints", sprintID, "S901-" + suffix},
	}
}

type sqlQuery struct {
	q    string
	args []any
}

func seedChildRowsForEntity(t *testing.T, sqlDB *sql.DB, e seededEntity, docID, tagID, sprintID int64) {
	t.Helper()
	stmts := []sqlQuery{
		{`INSERT INTO entity_notes (entity_type, entity_id, note_type, content) VALUES (?, ?, 'comment', 'n')`, []any{e.entityType, e.id}},
		{`INSERT INTO entity_tags (entity_type, entity_id, tag_id) VALUES (?, ?, ?)`, []any{e.entityType, e.id, tagID}},
		{`INSERT INTO entity_documents (entity_type, entity_id, document_id) VALUES (?, ?, ?)`, []any{e.entityType, e.id, docID}},
		{`INSERT INTO entity_history (entity_type, entity_id, to_status) VALUES (?, ?, 'done')`, []any{e.entityType, e.id}},
		{`INSERT INTO advance_guard_consumptions (entity_type, entity_id, session_id, from_status, outcome) VALUES (?, ?, 's1', 'a', 'ok')`, []any{e.entityType, e.id}},
		{`INSERT INTO entity_relationships (from_entity_type, from_entity_id, to_entity_type, to_entity_id, relationship_type) VALUES (?, ?, 'epic', 99999, 'related_to')`, []any{e.entityType, e.id}},
		{`INSERT INTO entity_relationships (from_entity_type, from_entity_id, to_entity_type, to_entity_id, relationship_type) VALUES ('epic', 99999, ?, ?, 'references')`, []any{e.entityType, e.id}},
		{`INSERT INTO entity_claims (entity_type, entity_key, claimed_by, session_id) VALUES (?, ?, 'agent', 's1')`, []any{e.entityType, e.key}},
		{`INSERT INTO work_sessions (entity_type, entity_key, started_at) VALUES (?, ?, '2026-12-22 00:00:00')`, []any{e.entityType, e.key}},
	}
	if e.sprintEntityType != "" {
		stmts = append(stmts, sqlQuery{`INSERT INTO sprint_assignments (sprint_id, entity_type, entity_id) VALUES (?, ?, ?)`, []any{sprintID, e.sprintEntityType, e.id}})
	}
	for _, s := range stmts {
		if _, err := sqlDB.Exec(s.q, s.args...); err != nil {
			t.Fatalf("seed child for %s (%s): %v", e.entityType, s.q, err)
		}
	}
}

func countChildRows(t *testing.T, sqlDB *sql.DB, e seededEntity) map[string]int {
	t.Helper()
	queries := map[string]sqlQuery{
		"entity_notes":               {`SELECT COUNT(*) FROM entity_notes WHERE entity_type=? AND entity_id=?`, []any{e.entityType, e.id}},
		"entity_tags":                {`SELECT COUNT(*) FROM entity_tags WHERE entity_type=? AND entity_id=?`, []any{e.entityType, e.id}},
		"entity_documents":           {`SELECT COUNT(*) FROM entity_documents WHERE entity_type=? AND entity_id=?`, []any{e.entityType, e.id}},
		"entity_history":             {`SELECT COUNT(*) FROM entity_history WHERE entity_type=? AND entity_id=?`, []any{e.entityType, e.id}},
		"advance_guard_consumptions": {`SELECT COUNT(*) FROM advance_guard_consumptions WHERE entity_type=? AND entity_id=?`, []any{e.entityType, e.id}},
		"entity_relationships_from":  {`SELECT COUNT(*) FROM entity_relationships WHERE from_entity_type=? AND from_entity_id=?`, []any{e.entityType, e.id}},
		"entity_relationships_to":    {`SELECT COUNT(*) FROM entity_relationships WHERE to_entity_type=? AND to_entity_id=?`, []any{e.entityType, e.id}},
		"entity_claims":              {`SELECT COUNT(*) FROM entity_claims WHERE entity_type=? AND entity_key=?`, []any{e.entityType, e.key}},
		"work_sessions":              {`SELECT COUNT(*) FROM work_sessions WHERE entity_type=? AND entity_key=?`, []any{e.entityType, e.key}},
	}
	if e.sprintEntityType != "" {
		queries["sprint_assignments"] = sqlQuery{`SELECT COUNT(*) FROM sprint_assignments WHERE entity_type=? AND entity_id=?`, []any{e.sprintEntityType, e.id}}
	}
	out := make(map[string]int, len(queries))
	for name, q := range queries {
		var c int
		if err := sqlDB.QueryRow(q.q, q.args...).Scan(&c); err != nil {
			t.Fatalf("count %s for %s: %v", name, e.entityType, err)
		}
		out[name] = c
	}
	return out
}

func assertControlAndStraySurvive(t *testing.T, sqlDB *sql.DB, ccID int64, groupB []seededEntity) {
	t.Helper()
	var stray int
	if err := sqlDB.QueryRow(`SELECT COUNT(*) FROM entity_notes WHERE entity_type='task' AND entity_id=? AND content='stray'`, ccID).Scan(&stray); err != nil || stray != 1 {
		t.Errorf("expected stray task note at change_card id=%d to survive, got %d err=%v", ccID, stray, err)
	}
	for _, e := range groupB {
		for tbl, c := range countChildRows(t, sqlDB, e) {
			if c != 1 {
				t.Errorf("control %s lost row in %s: count=%d", e.entityType, tbl, c)
			}
		}
	}
}

func deleteAndVerifyCascades(t *testing.T, sqlDB *sql.DB, groupA, groupB []seededEntity) {
	t.Helper()
	ccID := groupA[2].id
	for _, e := range groupA {
		if _, err := sqlDB.Exec(fmt.Sprintf("DELETE FROM %s WHERE id = ?", e.table), e.id); err != nil {
			t.Fatalf("delete %s id=%d: %v", e.table, e.id, err)
		}
		for tbl, c := range countChildRows(t, sqlDB, e) {
			if c != 0 {
				t.Errorf("after deleting %s, orphan rows remain in %s: %d", e.entityType, tbl, c)
			}
		}
		if e.entityType == "task" {
			// Same numeric ID as change_card A under a different entity_type must survive change_card delete.
			if _, err := sqlDB.Exec(`INSERT INTO entity_notes (entity_type, entity_id, note_type, content) VALUES ('task', ?, 'comment', 'stray')`, ccID); err != nil {
				t.Fatalf("seed stray note: %v", err)
			}
		}
	}
	assertControlAndStraySurvive(t, sqlDB, ccID, groupB)
}

func TestTC005_V37BaselinePolymorphicCascadeDeletes_AllNineTypes(t *testing.T) {
	sqlDB := openBaselineV37DB(t)
	var trigCount, ccSprintTrig int
	if err := sqlDB.QueryRow(`SELECT COUNT(*) FROM sqlite_master WHERE type='trigger' AND name LIKE '%_cascade_delete_%'`).Scan(&trigCount); err != nil || trigCount != 80 {
		t.Fatalf("expected 80 polymorphic cascade triggers, got %d (err=%v)", trigCount, err)
	}
	_ = sqlDB.QueryRow(`SELECT COUNT(*) FROM sqlite_master WHERE type='trigger' AND name='sprint_assignments_cascade_delete_change_card'`).Scan(&ccSprintTrig)
	if ccSprintTrig != 1 {
		t.Errorf("expected sprint_assignments_cascade_delete_change_card trigger")
	}

	docID, tagID := seedSharedDocAndTag(t, sqlDB)
	groupA, groupB := seedNineEntities(t, sqlDB, "A"), seedNineEntities(t, sqlDB, "B")
	for _, e := range groupA {
		seedChildRowsForEntity(t, sqlDB, e, docID, tagID, groupA[8].id)
	}
	for _, e := range groupB {
		seedChildRowsForEntity(t, sqlDB, e, docID, tagID, groupB[8].id)
	}
	deleteAndVerifyCascades(t, sqlDB, groupA, groupB)
}

func seedSharedDocAndTag(t *testing.T, sqlDB *sql.DB) (int64, int64) {
	t.Helper()
	docRes, err := sqlDB.Exec(`INSERT INTO documents (title, file_path) VALUES ('d', 'd.md')`)
	if err != nil {
		t.Fatalf("seed doc: %v", err)
	}
	docID, _ := docRes.LastInsertId()
	tagRes, err := sqlDB.Exec(`INSERT INTO tags (name) VALUES ('t')`)
	if err != nil {
		t.Fatalf("seed tag: %v", err)
	}
	tagID, _ := tagRes.LastInsertId()
	return docID, tagID
}

func TestTC016_BaselineViewAndTriggerExhaustivenessGuards(t *testing.T) {
	if len(taskDisplayRelationshipEntities) != 7 {
		t.Errorf("taskDisplayRelationshipEntities must remain at 7, got %d", len(taskDisplayRelationshipEntities))
	}
	assertEntityMapMatchesValid(t, "viewerTaskRelationshipEntities", viewerEntityTypes())
	assertEntityMapMatchesValid(t, "polymorphicCascadeEntities", cascadeEntityTypes())

	seen := make(map[string]bool)
	for _, stmt := range baselineCascadeTriggerStatements() {
		if seen[stmt.name] {
			t.Errorf("duplicate trigger statement %s", stmt.name)
		}
		seen[stmt.name] = true
	}
	if len(seen) != 80 {
		t.Errorf("expected 80 unique cascade trigger statements, got %d", len(seen))
	}
	if strings.Contains(baselineViewerTaskRelationshipsViewSQL, "'change_card'") {
		t.Errorf("viewer_task_relationships must use 'change', not 'change_card'")
	}
	assertViewerViewResolvesAllNineTypes(t)
}

func viewerEntityTypes() map[models.EntityType]bool {
	m := make(map[models.EntityType]bool, len(viewerTaskRelationshipEntities))
	for _, e := range viewerTaskRelationshipEntities {
		m[e.entityType] = true
	}
	return m
}

func cascadeEntityTypes() map[models.EntityType]bool {
	m := make(map[models.EntityType]bool, len(polymorphicCascadeEntities))
	for _, e := range polymorphicCascadeEntities {
		m[e.entityType] = true
	}
	return m
}

func assertEntityMapMatchesValid(t *testing.T, label string, got map[models.EntityType]bool) {
	t.Helper()
	for et := range models.ValidEntityTypes {
		if !got[et] {
			t.Errorf("%s missing ValidEntityType %q", label, et)
		}
	}
	for et := range got {
		if !models.ValidEntityTypes[et] {
			t.Errorf("%s contains unknown EntityType %q", label, et)
		}
	}
}

func assertViewerViewResolvesAllNineTypes(t *testing.T) {
	t.Helper()
	sqlDB := openBaselineV37DB(t)
	entities := seedNineEntities(t, sqlDB, "A")
	hubTaskID := entities[0].id
	for _, e := range entities {
		if _, err := sqlDB.Exec(`INSERT INTO entity_relationships (from_entity_type, from_entity_id, to_entity_type, to_entity_id, relationship_type) VALUES ('task', ?, ?, ?, 'related_to')`, hubTaskID, e.entityType, e.id); err != nil {
			t.Fatalf("seed outgoing rel %s: %v", e.entityType, err)
		}
		if _, err := sqlDB.Exec(`INSERT INTO entity_relationships (from_entity_type, from_entity_id, to_entity_type, to_entity_id, relationship_type) VALUES (?, ?, 'task', ?, 'references')`, e.entityType, e.id, hubTaskID); err != nil {
			t.Fatalf("seed incoming rel %s: %v", e.entityType, err)
		}
	}
	var raw string
	if err := sqlDB.QueryRow(`SELECT relationships_json FROM viewer_task_relationships WHERE task_id = ?`, hubTaskID).Scan(&raw); err != nil {
		t.Fatalf("query viewer_task_relationships: %v", err)
	}
	var rels []map[string]string
	if err := json.Unmarshal([]byte(raw), &rels); err != nil || len(rels) != 18 {
		t.Fatalf("expected 18 resolved relationships (err=%v), got %d: %s", err, len(rels), raw)
	}
	for _, r := range rels {
		if r["entity_key"] == "" {
			t.Errorf("empty entity_key resolved for %+v", r)
		}
	}
}

func TestTC014_BaselineCascadeDeleteSQLMetacharacters(t *testing.T) {
	sqlDB := openBaselineV37DB(t)
	epicID, featID := seedMetaHierarchy(t, sqlDB)
	evilKey := `T-META-' OR 1=1 --"; DROP TABLE tasks; --%_\\`
	evilNote := `note '; DELETE FROM epics; -- %_\\`
	res, err := sqlDB.Exec(`INSERT INTO tasks (feature_id, key, title, status) VALUES (?, ?, 'meta', 'todo')`, featID, evilKey)
	if err != nil {
		t.Fatalf("insert meta task: %v", err)
	}
	taskID, _ := res.LastInsertId()
	if _, err := sqlDB.Exec(`INSERT INTO entity_notes (entity_type, entity_id, note_type, content) VALUES ('task', ?, 'comment', ?)`, taskID, evilNote); err != nil {
		t.Fatalf("insert meta note: %v", err)
	}
	if _, err := sqlDB.Exec(`INSERT INTO entity_claims (entity_type, entity_key, claimed_by, session_id) VALUES ('task', ?, 'agent', 's1')`, evilKey); err != nil {
		t.Fatalf("insert meta claim: %v", err)
	}
	var gotNote string
	if err := sqlDB.QueryRow(`SELECT content FROM entity_notes WHERE entity_type='task' AND entity_id=?`, taskID).Scan(&gotNote); err != nil || gotNote != evilNote {
		t.Fatalf("round-trip note=%q err=%v", gotNote, err)
	}
	if _, err := sqlDB.Exec(`DELETE FROM tasks WHERE id = ?`, taskID); err != nil {
		t.Fatalf("delete meta task: %v", err)
	}
	var claims, epics int
	_ = sqlDB.QueryRow(`SELECT COUNT(*) FROM entity_claims WHERE entity_key = ?`, evilKey).Scan(&claims)
	_ = sqlDB.QueryRow(`SELECT COUNT(*) FROM epics WHERE id = ?`, epicID).Scan(&epics)
	if claims != 0 || epics != 1 {
		t.Errorf("expected claims=0 epics=1 after cascade delete, got %d and %d", claims, epics)
	}
}

func seedMetaHierarchy(t *testing.T, sqlDB *sql.DB) (int64, int64) {
	t.Helper()
	eRes, err := sqlDB.Exec(`INSERT INTO epics (key, title, status, priority) VALUES ('E98', 'E', 'draft', 'low')`)
	if err != nil {
		t.Fatalf("seed epic: %v", err)
	}
	epicID, _ := eRes.LastInsertId()
	fRes, err := sqlDB.Exec(`INSERT INTO features (epic_id, key, title, status) VALUES (?, 'E98-F01', 'F', 'draft')`, epicID)
	if err != nil {
		t.Fatalf("seed feature: %v", err)
	}
	featID, _ := fRes.LastInsertId()
	return epicID, featID
}
