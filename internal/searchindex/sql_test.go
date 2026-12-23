package searchindex_test

import (
	"database/sql"
	"path/filepath"
	"strings"
	"testing"

	"github.com/jwwelbor/shark-task-manager/internal/db"
	"github.com/jwwelbor/shark-task-manager/internal/models"
	"github.com/jwwelbor/shark-task-manager/internal/searchindex"
	_ "modernc.org/sqlite"
)

type seededEntity struct {
	entityType models.EntityType
	id         int64
	token      string
}

func allSupportedTypes() []models.EntityType {
	return []models.EntityType{
		models.EntityTypeEpic,
		models.EntityTypeFeature,
		models.EntityTypeTask,
		models.EntityTypeBug,
		models.EntityTypeChange,
		models.EntityTypeTechDebt,
		models.EntityTypeIdea,
		models.EntityTypeQuestion,
	}
}

func openV37TestDB(t *testing.T) *sql.DB {
	t.Helper()
	sqlDB, err := db.InitImmediateDB(filepath.Join(t.TempDir(), "test.db"))
	if err != nil {
		t.Fatalf("InitImmediateDB() error = %v", err)
	}
	t.Cleanup(func() {
		_ = sqlDB.Close()
	})
	return sqlDB
}

func execInsertID(t *testing.T, sqlDB *sql.DB, query string, args ...any) int64 {
	t.Helper()
	res, err := sqlDB.Exec(query, args...)
	if err != nil {
		t.Fatalf("Exec(%q) error = %v", query, err)
	}
	id, err := res.LastInsertId()
	if err != nil {
		t.Fatalf("LastInsertId(%q) error = %v", query, err)
	}
	return id
}

func seedCoreEntities(t *testing.T, sqlDB *sql.DB) []seededEntity {
	t.Helper()
	epicID := execInsertID(t, sqlDB,
		`INSERT INTO epics (key, title, description, status, priority) VALUES (?, ?, ?, ?, ?)`,
		"E01", "Epic Alpha", "epictokenalpha", "draft", "high",
	)
	featureID := execInsertID(t, sqlDB,
		`INSERT INTO features (epic_id, key, title, description, status) VALUES (?, ?, ?, ?, ?)`,
		epicID, "E01-F01", "Feature Beta", "featuretokenbeta", "active",
	)
	taskID := execInsertID(t, sqlDB,
		`INSERT INTO tasks (feature_id, key, title, description, status, agent_type) VALUES (?, ?, ?, ?, ?, ?)`,
		featureID, "T-E01-F01-001", "Task Gamma", "tasktokengamma", "todo", "developer",
	)
	execInsertID(t, sqlDB,
		`INSERT INTO entity_notes (entity_type, entity_id, note_type, content) VALUES (?, ?, ?, ?)`,
		"task", taskID, "comment", "tasknotetoken",
	)
	return []seededEntity{
		{models.EntityTypeEpic, epicID, "epictokenalpha"},
		{models.EntityTypeFeature, featureID, "featuretokenbeta"},
		{models.EntityTypeTask, taskID, "tasktokengamma"},
	}
}

func seedExtendedEntities(t *testing.T, sqlDB *sql.DB) []seededEntity {
	t.Helper()
	bugID := execInsertID(t, sqlDB,
		`INSERT INTO bugs (key, title, description, status, severity, linked_entity_type, linked_entity_key) VALUES (?, ?, ?, ?, ?, ?, ?)`,
		"B001", "Bug Delta", "bugtokendelta", "reported", "critical", "task", "T-E01-F01-001",
	)
	changeID := execInsertID(t, sqlDB,
		`INSERT INTO change_cards (key, title, description, status, justification, impact_analysis, rollback_plan) VALUES (?, ?, ?, ?, ?, ?, ?)`,
		"CC-001", "Change Epsilon", "changetokenepsilon", "proposed", "whychange", "impactchange", "rollbackchange",
	)
	debtID := execInsertID(t, sqlDB,
		`INSERT INTO tech_debts (key, title, description, status, category, severity, effort_estimate) VALUES (?, ?, ?, ?, ?, ?, ?)`,
		"TD-001", "Debt Zeta", "debttokenzeta", "identified", "architecture", "high", "2d",
	)
	ideaID := execInsertID(t, sqlDB,
		`INSERT INTO ideas (key, title, description, notes, dependencies, related_docs, status, created_date) VALUES (?, ?, ?, ?, ?, ?, ?, CURRENT_TIMESTAMP)`,
		"I-2026-01-01-01", "Idea Eta", "ideatokeneta", "ideanoteeta", "depeta", "doceta", "new",
	)
	questionID := execInsertID(t, sqlDB,
		`INSERT INTO questions (key, title, description, status, summary, blocking, requester, context_data) VALUES (?, ?, ?, ?, ?, ?, ?, ?)`,
		"Q001", "Question Theta", "questiondesctheta", "open", "questiontokentheta", 1, "alice", `{"secret":"neverindexcontextdata"}`,
	)
	execInsertID(t, sqlDB,
		`INSERT INTO entity_notes (entity_type, entity_id, note_type, content) VALUES (?, ?, ?, ?)`,
		"question", questionID, "comment", "questionnotemustnotindex",
	)
	return []seededEntity{
		{models.EntityTypeBug, bugID, "bugtokendelta"},
		{models.EntityTypeChange, changeID, "changetokenepsilon"},
		{models.EntityTypeTechDebt, debtID, "debttokenzeta"},
		{models.EntityTypeIdea, ideaID, "ideatokeneta"},
		{models.EntityTypeQuestion, questionID, "questiontokentheta"},
	}
}

func seedSearchEntities(t *testing.T, sqlDB *sql.DB) []seededEntity {
	t.Helper()
	return append(seedCoreEntities(t, sqlDB), seedExtendedEntities(t, sqlDB)...)
}

func countFTSMatches(t *testing.T, sqlDB *sql.DB, query string) int {
	t.Helper()
	var count int
	if err := sqlDB.QueryRow(`SELECT COUNT(*) FROM entity_search_fts WHERE entity_search_fts MATCH ?`, query).Scan(&count); err != nil {
		t.Fatalf("MATCH %q error = %v", query, err)
	}
	return count
}

func countFTSRows(t *testing.T, sqlDB *sql.DB) int {
	t.Helper()
	var count int
	if err := sqlDB.QueryRow(`SELECT COUNT(*) FROM entity_search_fts`).Scan(&count); err != nil {
		t.Fatalf("COUNT entity_search_fts error = %v", err)
	}
	return count
}

func mustExec(t *testing.T, sqlDB *sql.DB, query string, args ...any) {
	t.Helper()
	if _, err := sqlDB.Exec(query, args...); err != nil {
		t.Fatalf("Exec(%q) error = %v", query, err)
	}
}

func assertColumns(t *testing.T) {
	t.Helper()
	wantCols := []string{
		"entity_type", "entity_id", "key", "title", "body",
		"note_text", "metadata_text", "status", "severity",
	}
	for _, col := range wantCols {
		if !strings.Contains(searchindex.Columns, col) {
			t.Errorf("Columns missing %q: %s", col, searchindex.Columns)
		}
	}
}

func assertSupportedEntities(t *testing.T) {
	t.Helper()
	for _, et := range allSupportedTypes() {
		if !searchindex.SupportsEntity(et) {
			t.Errorf("SupportsEntity(%q) = false, want true", et)
		}
		stmt, ok := searchindex.InsertSQL(et)
		if !ok || stmt == "" || !strings.Contains(stmt, ".id = ?") {
			t.Errorf("InsertSQL(%q) = (%q, %v), want non-empty WHERE <alias>.id = ? SQL", et, stmt, ok)
		}
	}
}

func assertUnsupportedEntities(t *testing.T) {
	t.Helper()
	for _, unsupported := range []models.EntityType{models.EntityTypeSprint, models.EntityType("unknown")} {
		if searchindex.SupportsEntity(unsupported) {
			t.Errorf("SupportsEntity(%q) = true, want false", unsupported)
		}
		if stmt, ok := searchindex.InsertSQL(unsupported); ok || stmt != "" {
			t.Errorf("InsertSQL(%q) = (%q, %v), want (\"\", false)", unsupported, stmt, ok)
		}
	}
}

func assertCreateTableOnBlankDB(t *testing.T) {
	t.Helper()
	blankDB, err := sql.Open("sqlite", filepath.Join(t.TempDir(), "blank.db"))
	if err != nil {
		t.Fatalf("sql.Open(blank.db) error = %v", err)
	}
	defer func() {
		_ = blankDB.Close()
	}()
	mustExec(t, blankDB, searchindex.CreateTableSQL())
	if got := countFTSRows(t, blankDB); got != 0 {
		t.Fatalf("blank DB entity_search_fts count = %d, want 0", got)
	}
}

func assertMetadataAndSeverity(t *testing.T, sqlDB *sql.DB) {
	t.Helper()
	var severity, metadata string
	if err := sqlDB.QueryRow(`SELECT severity FROM entity_search_fts WHERE entity_type = 'bug'`).Scan(&severity); err != nil {
		t.Fatalf("scan bug severity: %v", err)
	}
	if severity != "critical" {
		t.Errorf("bug severity = %q, want critical", severity)
	}
	if err := sqlDB.QueryRow(`SELECT metadata_text FROM entity_search_fts WHERE entity_type = 'question'`).Scan(&metadata); err != nil {
		t.Fatalf("scan question metadata_text: %v", err)
	}
	if !strings.Contains(metadata, "blocking") || !strings.Contains(metadata, "alice") {
		t.Errorf("question metadata_text = %q, want requester and blocking marker", metadata)
	}
}

func assertIndexedFields(t *testing.T, sqlDB *sql.DB, entities []seededEntity) {
	t.Helper()
	if got := countFTSRows(t, sqlDB); got != len(entities) {
		t.Fatalf("entity_search_fts row count = %d, want %d", got, len(entities))
	}
	for _, e := range entities {
		if got := countFTSMatches(t, sqlDB, e.token); got != 1 {
			t.Errorf("MATCH %q for %s = %d, want 1", e.token, e.entityType, got)
		}
	}
	if got := countFTSMatches(t, sqlDB, "tasknotetoken"); got != 1 {
		t.Errorf("MATCH tasknotetoken = %d, want 1", got)
	}
	if got := countFTSMatches(t, sqlDB, "neverindexcontextdata"); got != 0 {
		t.Errorf("question context_data leaked into FTS5: got %d matches, want 0", got)
	}
	if got := countFTSMatches(t, sqlDB, "questionnotemustnotindex"); got != 0 {
		t.Errorf("question note_text leaked into FTS5: got %d matches, want 0", got)
	}
	assertMetadataAndSeverity(t, sqlDB)
}

func assertReinsertAndDelete(t *testing.T, sqlDB *sql.DB, entities []seededEntity) {
	t.Helper()
	task := entities[2]
	mustExec(t, sqlDB, `UPDATE tasks SET title = ? WHERE id = ?`, "Task Gamma Updated updatedtasktoken", task.id)
	for _, e := range entities {
		mustExec(t, sqlDB, `DELETE FROM entity_search_fts WHERE entity_type = ? AND entity_id = ?`, string(e.entityType), e.id)
		insertSQL, ok := searchindex.InsertSQL(e.entityType)
		if !ok {
			t.Fatalf("InsertSQL(%q) ok = false, want true", e.entityType)
		}
		mustExec(t, sqlDB, insertSQL, e.id)
	}
	if got := countFTSMatches(t, sqlDB, "updatedtasktoken"); got != 1 {
		t.Errorf("MATCH updatedtasktoken after re-insert = %d, want 1", got)
	}
	if got := countFTSRows(t, sqlDB); got != len(entities) {
		t.Errorf("row count after per-entity re-insert = %d, want %d", got, len(entities))
	}
	mustExec(t, sqlDB, `DELETE FROM entity_search_fts WHERE entity_type = ? AND entity_id = ?`, string(task.entityType), task.id)
	if got := countFTSMatches(t, sqlDB, "updatedtasktoken"); got != 0 {
		t.Errorf("MATCH updatedtasktoken after delete = %d, want 0", got)
	}
	if got := countFTSRows(t, sqlDB); got != len(entities)-1 {
		t.Errorf("row count after delete = %d, want %d", got, len(entities)-1)
	}
}

func TestSearchIndex_RebuildAndInsertOnV37DB(t *testing.T) {
	assertColumns(t)
	assertSupportedEntities(t)
	assertUnsupportedEntities(t)
	assertCreateTableOnBlankDB(t)

	sqlDB := openV37TestDB(t)
	entities := seedSearchEntities(t, sqlDB)

	mustExec(t, sqlDB, `DELETE FROM entity_search_fts`)
	mustExec(t, sqlDB, searchindex.RebuildSQL())
	assertIndexedFields(t, sqlDB, entities)
	assertReinsertAndDelete(t, sqlDB, entities)
}
