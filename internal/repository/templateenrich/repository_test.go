package templateenrich

import (
	"context"
	"database/sql"
	"testing"

	"github.com/jwwelbor/shark-task-manager/internal/config"
	"github.com/jwwelbor/shark-task-manager/internal/repository/dbconn"
	"github.com/jwwelbor/shark-task-manager/internal/test"
)

func mustInsertID(t *testing.T, ctx context.Context, db *sql.DB, table, query string, args ...any) int64 {
	t.Helper()
	res, err := db.ExecContext(ctx, query, args...)
	if err != nil {
		t.Fatalf("Failed to insert into %s: %v", table, err)
	}
	id, _ := res.LastInsertId()
	t.Cleanup(func() { _, _ = db.ExecContext(ctx, "DELETE FROM "+table+" WHERE id = ?", id) })
	return id
}

func mustExecEnrich(t *testing.T, ctx context.Context, db *sql.DB, msg, query string, args ...any) {
	t.Helper()
	if _, err := db.ExecContext(ctx, query, args...); err != nil {
		t.Fatalf("%s: %v", msg, err)
	}
}

func assertEnrichmentEqual(t *testing.T, got, want config.TemplateEnrichmentData) {
	t.Helper()
	if got != want {
		t.Errorf("enrichment mismatch:\n got: %+v\nwant: %+v", got, want)
	}
}

func seedTaskEnrichmentFullData(t *testing.T, ctx context.Context, db *sql.DB) int64 {
	t.Helper()
	// Clean up any existing test data
	_, _ = db.ExecContext(ctx, "DELETE FROM entity_history WHERE entity_type = 'task' AND entity_id IN (SELECT id FROM tasks WHERE key LIKE 'TEST-ENRICH-%')")
	_, _ = db.ExecContext(ctx, "DELETE FROM task_history WHERE task_id IN (SELECT id FROM tasks WHERE key LIKE 'TEST-ENRICH-%')")
	_, _ = db.ExecContext(ctx, "DELETE FROM entity_notes WHERE entity_type = 'task' AND entity_id IN (SELECT id FROM tasks WHERE key LIKE 'TEST-ENRICH-%')")
	_, _ = db.ExecContext(ctx, "DELETE FROM tasks WHERE key LIKE 'TEST-ENRICH-%'")
	_, _ = db.ExecContext(ctx, "DELETE FROM features WHERE key LIKE 'TEST-ENRICH-%'")
	_, _ = db.ExecContext(ctx, "DELETE FROM epics WHERE key LIKE 'TEST-ENRICH-%'")

	epicID := mustInsertID(t, ctx, db, "epics",
		"INSERT INTO epics (key, title, status, priority) VALUES ('TEST-ENRICH-E01', 'Test Epic', 'active', 'medium')")
	featureID := mustInsertID(t, ctx, db, "features",
		"INSERT INTO features (key, title, status, epic_id, context_data) VALUES ('TEST-ENRICH-E01-F01', 'Test Feature', 'active', ?, '{\"metadata\":{\"complexity_tier\":\"SIMPLE\"}}')", epicID)
	taskID := mustInsertID(t, ctx, db, "tasks",
		"INSERT INTO tasks (key, title, status, feature_id) VALUES ('TEST-ENRICH-E01-F01-001', 'Test Task', 'in_development', ?)", featureID)
	mustInsertID(t, ctx, db, "tasks",
		"INSERT INTO tasks (key, title, status, feature_id) VALUES ('TEST-ENRICH-E01-F01-002', 'Completed Task', 'completed', ?)", featureID)
	mustInsertID(t, ctx, db, "tasks",
		"INSERT INTO tasks (key, title, status, feature_id) VALUES ('TEST-ENRICH-E01-F01-003', 'Blocked Task', 'blocked', ?)", featureID)

	// Seed entity_history (leaving task_history empty per REQ-F-003 / TC-F02-008)
	// Two rows sharing the same changed_at verify deterministic id DESC tie-breaking.
	mustExecEnrich(t, ctx, db, "Failed to create entity history",
		"INSERT INTO entity_history (entity_type, entity_id, from_status, to_status, changed_at) VALUES ('task', ?, 'draft', 'development', '2026-01-01 00:00:00.000000000+00:00')", taskID)
	mustExecEnrich(t, ctx, db, "Failed to create entity history",
		"INSERT INTO entity_history (entity_type, entity_id, from_status, to_status, changed_at) VALUES ('task', ?, 'development', 'review', '2026-01-01 00:00:00.000000000+00:00')", taskID)
	// Noise row for a different entity_type sharing the same numeric ID must be ignored.
	mustExecEnrich(t, ctx, db, "Failed to create bug entity history noise row",
		"INSERT INTO entity_history (entity_type, entity_id, from_status, to_status, changed_at) VALUES ('bug', ?, 'noise', 'closed', '2027-01-01 00:00:00.000000000+00:00')", taskID)
	t.Cleanup(func() {
		_, _ = db.ExecContext(ctx, "DELETE FROM entity_history WHERE entity_id = ? AND entity_type IN ('task', 'bug')", taskID)
	})

	mustExecEnrich(t, ctx, db, "Failed to create note",
		"INSERT INTO entity_notes (entity_type, entity_id, note_type, content, created_at) VALUES ('task', ?, 'comment', 'First comment', datetime('now', '-1 hour'))", taskID)
	mustExecEnrich(t, ctx, db, "Failed to create rejection note",
		"INSERT INTO entity_notes (entity_type, entity_id, note_type, content, created_at) VALUES ('task', ?, 'rejection', 'Needs rework', datetime('now'))", taskID)
	t.Cleanup(func() {
		_, _ = db.ExecContext(ctx, "DELETE FROM entity_notes WHERE entity_type = 'task' AND entity_id = ?", taskID)
	})

	return taskID
}

// TestTemplateEnrichmentRepository_GetTaskEnrichment_FullData tests task enrichment
// with all data present: history, notes, siblings.
func TestTemplateEnrichmentRepository_GetTaskEnrichment_FullData(t *testing.T) {
	ctx := context.Background()
	database := test.GetTestDB()
	repo := NewTemplateEnrichmentRepository(dbconn.NewDB(database))

	taskID := seedTaskEnrichmentFullData(t, ctx, database)

	data, err := repo.GetTaskEnrichment(ctx, taskID)
	if err != nil {
		t.Fatalf("GetTaskEnrichment() error = %v", err)
	}

	assertEnrichmentEqual(t, *data, config.TemplateEnrichmentData{
		PreviousStatus:    "development",
		ParentTitle:       "Test Feature",
		GrandparentTitle:  "Test Epic",
		ParentContextData: `{"metadata":{"complexity_tier":"SIMPLE"}}`,
		LatestNoteContent: "Needs rework",
		LatestNoteType:    "rejection",
		NotesCount:        2,
		RejectionCount:    1,
		SiblingTotal:      3,
		SiblingCompleted:  1,
		SiblingBlocked:    1,
	})
}

// TestTemplateEnrichmentRepository_GetTaskEnrichment_EmptyHistory tests task with no history.
func TestTemplateEnrichmentRepository_GetTaskEnrichment_EmptyHistory(t *testing.T) {
	ctx := context.Background()
	database := test.GetTestDB()
	repo := NewTemplateEnrichmentRepository(dbconn.NewDB(database))

	// Clean up
	_, _ = database.ExecContext(ctx, "DELETE FROM tasks WHERE key = 'TEST-ENRICH-NOHIST-001'")
	_, _ = database.ExecContext(ctx, "DELETE FROM features WHERE key = 'TEST-ENRICH-NOHIST-F01'")
	_, _ = database.ExecContext(ctx, "DELETE FROM epics WHERE key = 'TEST-ENRICH-NOHIST-E01'")

	epicID := mustInsertID(t, ctx, database, "epics",
		"INSERT INTO epics (key, title, status, priority) VALUES ('TEST-ENRICH-NOHIST-E01', 'Epic', 'active', 'medium')")
	featureID := mustInsertID(t, ctx, database, "features",
		"INSERT INTO features (key, title, status, epic_id) VALUES ('TEST-ENRICH-NOHIST-F01', 'Feature', 'active', ?)", epicID)
	taskID := mustInsertID(t, ctx, database, "tasks",
		"INSERT INTO tasks (key, title, status, feature_id) VALUES ('TEST-ENRICH-NOHIST-001', 'Task', 'todo', ?)", featureID)

	data, err := repo.GetTaskEnrichment(ctx, taskID)
	if err != nil {
		t.Fatalf("GetTaskEnrichment() error = %v", err)
	}

	if data.PreviousStatus != "" {
		t.Errorf("PreviousStatus = %q, want empty string", data.PreviousStatus)
	}
}

// TestTemplateEnrichmentRepository_GetFeatureEnrichment_FullData tests feature enrichment.
func TestTemplateEnrichmentRepository_GetFeatureEnrichment_FullData(t *testing.T) {
	ctx := context.Background()
	database := test.GetTestDB()
	repo := NewTemplateEnrichmentRepository(dbconn.NewDB(database))

	// Clean up
	_, _ = database.ExecContext(ctx, "DELETE FROM entity_notes WHERE entity_type = 'feature' AND entity_id IN (SELECT id FROM features WHERE key LIKE 'TEST-ENRICH-FE-%')")
	_, _ = database.ExecContext(ctx, "DELETE FROM tasks WHERE key LIKE 'TEST-ENRICH-FE-%'")
	_, _ = database.ExecContext(ctx, "DELETE FROM features WHERE key LIKE 'TEST-ENRICH-FE-%'")
	_, _ = database.ExecContext(ctx, "DELETE FROM epics WHERE key LIKE 'TEST-ENRICH-FE-%'")

	epicID := mustInsertID(t, ctx, database, "epics",
		"INSERT INTO epics (key, title, status, priority) VALUES ('TEST-ENRICH-FE-E01', 'Feature Test Epic', 'active', 'medium')")
	featureID := mustInsertID(t, ctx, database, "features",
		"INSERT INTO features (key, title, status, epic_id) VALUES ('TEST-ENRICH-FE-F01', 'Test Feature', 'active', ?)", epicID)
	mustInsertID(t, ctx, database, "tasks",
		"INSERT INTO tasks (key, title, status, feature_id) VALUES ('TEST-ENRICH-FE-001', 'T1', 'completed', ?)", featureID)
	mustInsertID(t, ctx, database, "tasks",
		"INSERT INTO tasks (key, title, status, feature_id) VALUES ('TEST-ENRICH-FE-002', 'T2', 'blocked', ?)", featureID)
	mustInsertID(t, ctx, database, "tasks",
		"INSERT INTO tasks (key, title, status, feature_id) VALUES ('TEST-ENRICH-FE-003', 'T3', 'in_development', ?)", featureID)

	data, err := repo.GetFeatureEnrichment(ctx, featureID)
	if err != nil {
		t.Fatalf("GetFeatureEnrichment() error = %v", err)
	}

	assertEnrichmentEqual(t, *data, config.TemplateEnrichmentData{
		ParentTitle:      "Feature Test Epic",
		SiblingTotal:     3,
		SiblingCompleted: 1,
		SiblingBlocked:   1,
	})
}

// TestTemplateEnrichmentRepository_GetEpicEnrichment_FullData tests epic enrichment.
func TestTemplateEnrichmentRepository_GetEpicEnrichment_FullData(t *testing.T) {
	ctx := context.Background()
	database := test.GetTestDB()
	repo := NewTemplateEnrichmentRepository(dbconn.NewDB(database))

	// Clean up
	_, _ = database.ExecContext(ctx, "DELETE FROM entity_notes WHERE entity_type = 'epic' AND entity_id IN (SELECT id FROM epics WHERE key LIKE 'TEST-ENRICH-EP-%')")
	_, _ = database.ExecContext(ctx, "DELETE FROM features WHERE key LIKE 'TEST-ENRICH-EP-%'")
	_, _ = database.ExecContext(ctx, "DELETE FROM epics WHERE key LIKE 'TEST-ENRICH-EP-%'")

	epicID := mustInsertID(t, ctx, database, "epics",
		"INSERT INTO epics (key, title, status, priority) VALUES ('TEST-ENRICH-EP-E01', 'Epic Test', 'active', 'medium')")
	mustInsertID(t, ctx, database, "features",
		"INSERT INTO features (key, title, status, epic_id) VALUES ('TEST-ENRICH-EP-F01', 'F1', 'completed', ?)", epicID)
	mustInsertID(t, ctx, database, "features",
		"INSERT INTO features (key, title, status, epic_id) VALUES ('TEST-ENRICH-EP-F02', 'F2', 'blocked', ?)", epicID)
	mustInsertID(t, ctx, database, "features",
		"INSERT INTO features (key, title, status, epic_id) VALUES ('TEST-ENRICH-EP-F03', 'F3', 'active', ?)", epicID)

	_, _ = database.ExecContext(ctx, "INSERT INTO entity_notes (entity_type, entity_id, note_type, content, created_at) VALUES ('epic', ?, 'comment', 'Epic note', datetime('now'))", epicID)
	t.Cleanup(func() {
		_, _ = database.ExecContext(ctx, "DELETE FROM entity_notes WHERE entity_type = 'epic' AND entity_id = ?", epicID)
	})

	data, err := repo.GetEpicEnrichment(ctx, epicID)
	if err != nil {
		t.Fatalf("GetEpicEnrichment() error = %v", err)
	}

	assertEnrichmentEqual(t, *data, config.TemplateEnrichmentData{
		LatestNoteContent: "Epic note",
		LatestNoteType:    "comment",
		NotesCount:        1,
		SiblingTotal:      3,
		SiblingCompleted:  1,
		SiblingBlocked:    1,
	})
}

// TestTemplateEnrichmentRepository_NonExistentEntity tests non-existent entity.
func TestTemplateEnrichmentRepository_NonExistentEntity(t *testing.T) {
	ctx := context.Background()
	database := test.GetTestDB()
	repo := NewTemplateEnrichmentRepository(dbconn.NewDB(database))

	// Non-existent task
	data, err := repo.GetTaskEnrichment(ctx, 999999)
	if err != nil {
		t.Fatalf("GetTaskEnrichment() for non-existent should not error, got %v", err)
	}
	if data.PreviousStatus != "" || data.ParentTitle != "" || data.SiblingTotal != 0 {
		t.Errorf("Expected zero-valued struct for non-existent entity, got %+v", data)
	}

	// Non-existent feature
	fData, fErr := repo.GetFeatureEnrichment(ctx, 999999)
	if fErr != nil {
		t.Fatalf("GetFeatureEnrichment() for non-existent should not error, got %v", fErr)
	}
	if fData.SiblingTotal != 0 {
		t.Errorf("Expected zero-valued struct for non-existent feature, got sibling_total=%d", fData.SiblingTotal)
	}

	// Non-existent epic
	eData, eErr := repo.GetEpicEnrichment(ctx, 999999)
	if eErr != nil {
		t.Fatalf("GetEpicEnrichment() for non-existent should not error, got %v", eErr)
	}
	if eData.SiblingTotal != 0 {
		t.Errorf("Expected zero-valued struct for non-existent epic, got sibling_total=%d", eData.SiblingTotal)
	}
}

func TestTemplateEnrichmentRepository_MixedTimestampOrder(t *testing.T) {
	ctx := context.Background()
	database := test.GetTestDB()
	repo := NewTemplateEnrichmentRepository(dbconn.NewDB(database))

	epicID := mustInsertID(t, ctx, database, "epics", `INSERT INTO epics (key, title, status, priority) VALUES ('E-MIX', 'Mix', 'active', 'medium')`)
	featureID := mustInsertID(t, ctx, database, "features", `INSERT INTO features (epic_id, key, title, status) VALUES (?, 'E-MIX-F01', 'F', 'active')`, epicID)
	taskID := mustInsertID(t, ctx, database, "tasks", `INSERT INTO tasks (feature_id, key, title, status, priority) VALUES (?, 'T-E-MIX-F01-001', 'T', 'review', 5)`, featureID)
	t.Cleanup(func() {
		_, _ = database.ExecContext(ctx, `DELETE FROM entity_history WHERE entity_type='task' AND entity_id=?`, taskID)
	})

	// Canonical reconciled id order with a same-second whole-second N-1 rollback row
	// (18:05:05) after sub-second rows (18:05:05.100/.200/.300). Sorting by changed_at
	// would wrongly select 'development'; sorting by id DESC selects 'blocked'.
	mustExecEnrich(t, ctx, database, "seed mixed entity_history", `INSERT INTO entity_history (entity_type, entity_id, from_status, to_status, changed_at) VALUES
		('task', ?, NULL, 'created', '2026-12-22 18:05:05.100+00:00'),
		('task', ?, 'created', 'development', '2026-12-22 18:05:05.200+00:00'),
		('task', ?, 'development', 'blocked', '2026-12-22 18:05:05.300+00:00'),
		('task', ?, 'blocked', 'completed', '2026-12-22 18:05:05')`, taskID, taskID, taskID, taskID)

	data, err := repo.GetTaskEnrichment(ctx, taskID)
	if err != nil {
		t.Fatalf("GetTaskEnrichment() error = %v", err)
	}
	if data.PreviousStatus != "blocked" {
		t.Fatalf("PreviousStatus = %q, want %q (reconciled id DESC order)", data.PreviousStatus, "blocked")
	}
}
