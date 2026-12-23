package repository

import (
	"context"
	"testing"

	"github.com/jwwelbor/shark-task-manager/internal/models"
	"github.com/jwwelbor/shark-task-manager/internal/test"
)

// TestCreateTaskNote tests creating a task note via EntityNoteRepository
func TestCreateTaskNote(t *testing.T) {
	ctx := context.Background()
	database := test.GetTestDB()
	db := NewDB(database)
	noteRepo := NewEntityNoteRepository(db)

	_, _ = test.SeedTestData()

	// Get a task to add note to
	var taskID int64
	err := database.QueryRowContext(ctx, "SELECT id FROM tasks WHERE key = 'T-E99-F99-001'").Scan(&taskID)
	if err != nil {
		t.Fatalf("Failed to get test task: %v", err)
	}

	// Create an entity note for the task
	createdBy := "test-agent"
	note := &models.EntityNote{
		EntityType: models.EntityTypeTask,
		EntityID:   taskID,
		NoteType:   models.NoteTypeDecision,
		Content:    "Decided to use SQLite for persistence",
		CreatedBy:  &createdBy,
	}

	err = noteRepo.Create(ctx, note)
	if err != nil {
		t.Fatalf("Failed to create entity note: %v", err)
	}

	if note.ID == 0 {
		t.Error("Expected note ID to be set after creation")
	}

	// Verify note was created in database
	var count int
	err = database.QueryRowContext(ctx, "SELECT COUNT(*) FROM entity_notes WHERE id = ?", note.ID).Scan(&count)
	if err != nil {
		t.Fatalf("Failed to query entity notes: %v", err)
	}
	if count != 1 {
		t.Errorf("Expected 1 note in database, got %d", count)
	}
}

// TestCreateTaskNoteValidation tests validation during note creation
func TestCreateTaskNoteValidation(t *testing.T) {
	ctx := context.Background()
	database := test.GetTestDB()
	db := NewDB(database)
	noteRepo := NewEntityNoteRepository(db)

	for _, tt := range taskNoteValidationCases() {
		t.Run(tt.name, func(t *testing.T) {
			err := noteRepo.Create(ctx, tt.note)
			if tt.expectError && err == nil {
				t.Error("Expected validation error, got nil")
			}
			if !tt.expectError && err != nil {
				t.Errorf("Expected no error, got %v", err)
			}
		})
	}
}

// TestGetTaskNoteByID tests retrieving a task note by ID
func TestGetTaskNoteByID(t *testing.T) {
	ctx := context.Background()
	database := test.GetTestDB()
	db := NewDB(database)
	noteRepo := NewEntityNoteRepository(db)

	_, _ = test.SeedTestData()
	taskID := getTaskIDByKey(t, ctx, database, "T-E99-F99-001")

	createdBy := "test-agent"
	note := &models.EntityNote{
		EntityType: models.EntityTypeTask,
		EntityID:   taskID,
		NoteType:   models.NoteTypeSolution,
		Content:    "Fixed bug by adding null check",
		CreatedBy:  &createdBy,
	}
	if err := noteRepo.Create(ctx, note); err != nil {
		t.Fatalf("Failed to create note: %v", err)
	}

	retrieved, err := noteRepo.GetByID(ctx, note.ID)
	if err != nil {
		t.Fatalf("Failed to get note by ID: %v", err)
	}
	assertEntityNoteFields(t, retrieved, note, "test-agent")
}

// TestGetTaskNoteByTaskID tests retrieving all notes for a task
func TestGetTaskNoteByTaskID(t *testing.T) {
	ctx := context.Background()
	database := test.GetTestDB()
	db := NewDB(database)
	noteRepo := NewEntityNoteRepository(db)

	_, _ = test.SeedTestData()
	taskID := getTaskIDByKey(t, ctx, database, "T-E99-F99-002")

	createdBy := "test-agent"
	notes := []*models.EntityNote{
		{EntityType: models.EntityTypeTask, EntityID: taskID, NoteType: models.NoteTypeDecision, Content: "Decision 1", CreatedBy: &createdBy},
		{EntityType: models.EntityTypeTask, EntityID: taskID, NoteType: models.NoteTypeImplementation, Content: "Implementation note", CreatedBy: &createdBy},
		{EntityType: models.EntityTypeTask, EntityID: taskID, NoteType: models.NoteTypeTesting, Content: "Testing note", CreatedBy: &createdBy},
	}
	createTestTaskNotes(t, ctx, noteRepo, notes)

	retrieved, err := noteRepo.GetByEntity(ctx, models.EntityTypeTask, taskID)
	if err != nil {
		t.Fatalf("Failed to get notes by entity: %v", err)
	}
	if len(retrieved) < 3 {
		t.Errorf("Expected at least 3 notes, got %d", len(retrieved))
	}
	assertNotesOrderedByCreatedAt(t, retrieved)
}

// TestGetTaskNoteByTaskIDAndType tests filtering notes by type
func TestGetTaskNoteByTaskIDAndType(t *testing.T) {
	ctx := context.Background()
	database := test.GetTestDB()
	db := NewDB(database)
	noteRepo := NewEntityNoteRepository(db)

	_, _ = test.SeedTestData()
	taskID := getTaskIDByKey(t, ctx, database, "T-E99-F99-003")

	createdBy := "test-agent"
	notes := []*models.EntityNote{
		{EntityType: models.EntityTypeTask, EntityID: taskID, NoteType: models.NoteTypeDecision, Content: "Decision 1", CreatedBy: &createdBy},
		{EntityType: models.EntityTypeTask, EntityID: taskID, NoteType: models.NoteTypeDecision, Content: "Decision 2", CreatedBy: &createdBy},
		{EntityType: models.EntityTypeTask, EntityID: taskID, NoteType: models.NoteTypeBlocker, Content: "Blocker 1", CreatedBy: &createdBy},
		{EntityType: models.EntityTypeTask, EntityID: taskID, NoteType: models.NoteTypeSolution, Content: "Solution 1", CreatedBy: &createdBy},
	}
	createTestTaskNotes(t, ctx, noteRepo, notes)

	decisions, err := noteRepo.GetByEntityAndType(ctx, models.EntityTypeTask, taskID, []string{"decision"})
	if err != nil {
		t.Fatalf("Failed to get decision notes: %v", err)
	}
	if len(decisions) < 2 {
		t.Errorf("Expected at least 2 decision notes, got %d", len(decisions))
	}
	assertNotesHaveTypes(t, decisions, "Expected all notes to be decision type", models.NoteTypeDecision)

	filtered, err := noteRepo.GetByEntityAndType(ctx, models.EntityTypeTask, taskID, []string{"decision", "solution"})
	if err != nil {
		t.Fatalf("Failed to get filtered notes: %v", err)
	}
	if len(filtered) < 3 {
		t.Errorf("Expected at least 3 notes (2 decision + 1 solution), got %d", len(filtered))
	}
	assertNotesHaveTypes(t, filtered, "Expected decision or solution type", models.NoteTypeDecision, models.NoteTypeSolution)

	all, err := noteRepo.GetByEntityAndType(ctx, models.EntityTypeTask, taskID, []string{})
	if err != nil {
		t.Fatalf("Failed to get all notes: %v", err)
	}
	if len(all) < 4 {
		t.Errorf("Expected at least 4 notes, got %d", len(all))
	}
}

// TestSearchTaskNotes tests searching across all notes
func TestSearchTaskNotes(t *testing.T) {
	ctx := context.Background()
	database := test.GetTestDB()
	db := NewDB(database)
	noteRepo := NewEntityNoteRepository(db)

	_, _ = test.SeedTestData()
	task1ID := getTaskIDByKey(t, ctx, database, "T-E99-F99-001")
	task2ID := getTaskIDByKey(t, ctx, database, "T-E99-F99-002")

	createdBy := "test-agent"
	notes := []*models.EntityNote{
		{EntityType: models.EntityTypeTask, EntityID: task1ID, NoteType: models.NoteTypeDecision, Content: "Used singleton pattern for state management", CreatedBy: &createdBy},
		{EntityType: models.EntityTypeTask, EntityID: task2ID, NoteType: models.NoteTypeDecision, Content: "Considered singleton pattern but chose factory pattern", CreatedBy: &createdBy},
		{EntityType: models.EntityTypeTask, EntityID: task1ID, NoteType: models.NoteTypeSolution, Content: "Fixed Safari flash issue by moving script", CreatedBy: &createdBy},
	}
	createTestTaskNotes(t, ctx, noteRepo, notes)

	searchTaskNotesExpectMin(t, ctx, noteRepo, "singleton pattern", []string{}, 2, "results for 'singleton pattern'")
	decisionResults := searchTaskNotesExpectMin(t, ctx, noteRepo, "singleton", []string{"decision"}, 2, "decision notes for 'singleton'")
	assertNotesHaveTypes(t, decisionResults, "Expected decision type", models.NoteTypeDecision)
	searchTaskNotesExpectMin(t, ctx, noteRepo, "SAFARI", []string{}, 1, "result for 'SAFARI' (case-insensitive)")
}

// TestSearchTaskNotesWithFilters tests search with epic and feature filters
func TestSearchTaskNotesWithFilters(t *testing.T) {
	ctx := context.Background()
	database := test.GetTestDB()
	db := NewDB(database)
	noteRepo := NewEntityNoteRepository(db)

	_, _ = test.SeedTestData()

	// Get task
	var taskID int64
	err := database.QueryRowContext(ctx, "SELECT id FROM tasks WHERE key = 'T-E99-F99-001'").Scan(&taskID)
	if err != nil {
		t.Fatalf("Failed to get test task: %v", err)
	}

	// Create note
	createdBy := "test-agent"
	note := &models.EntityNote{
		EntityType: models.EntityTypeTask,
		EntityID:   taskID,
		NoteType:   models.NoteTypeReference,
		Content:    "Referenced external API documentation",
		CreatedBy:  &createdBy,
	}
	err = noteRepo.Create(ctx, note)
	if err != nil {
		t.Fatalf("Failed to create note: %v", err)
	}

	// Search with epic filter
	results, err := noteRepo.Search(ctx, "API", []string{}, nil, "E99", "")
	if err != nil {
		t.Fatalf("Failed to search with epic filter: %v", err)
	}

	if len(results) < 1 {
		t.Errorf("Expected at least 1 result in epic E99, got %d", len(results))
	}

	// Search with feature filter
	results, err = noteRepo.Search(ctx, "API", []string{}, nil, "", "E99-F99")
	if err != nil {
		t.Fatalf("Failed to search with feature filter: %v", err)
	}

	if len(results) < 1 {
		t.Errorf("Expected at least 1 result in feature E99-F99, got %d", len(results))
	}
}

// TestDeleteTaskNote tests deleting a task note
func TestDeleteTaskNote(t *testing.T) {
	ctx := context.Background()
	database := test.GetTestDB()
	db := NewDB(database)
	noteRepo := NewEntityNoteRepository(db)

	_, _ = test.SeedTestData()

	// Get a task
	var taskID int64
	err := database.QueryRowContext(ctx, "SELECT id FROM tasks WHERE key = 'T-E99-F99-001'").Scan(&taskID)
	if err != nil {
		t.Fatalf("Failed to get test task: %v", err)
	}

	// Create a note
	createdBy := "test-agent"
	note := &models.EntityNote{
		EntityType: models.EntityTypeTask,
		EntityID:   taskID,
		NoteType:   models.NoteTypeComment,
		Content:    "Temporary note to be deleted",
		CreatedBy:  &createdBy,
	}
	err = noteRepo.Create(ctx, note)
	if err != nil {
		t.Fatalf("Failed to create note: %v", err)
	}

	// Delete the note
	err = noteRepo.Delete(ctx, note.ID)
	if err != nil {
		t.Fatalf("Failed to delete note: %v", err)
	}

	// Verify note is deleted
	_, err = noteRepo.GetByID(ctx, note.ID)
	if err == nil {
		t.Error("Expected error when getting deleted note, got nil")
	}

	// Test deleting non-existent note
	err = noteRepo.Delete(ctx, 999999)
	if err == nil {
		t.Error("Expected error when deleting non-existent note, got nil")
	}
}

// TestTaskNoteCascadeDelete tests that notes are deleted when task is deleted
func TestTaskNoteCascadeDelete(t *testing.T) {
	ctx := context.Background()
	database := test.GetTestDB()
	db := NewDB(database)
	noteRepo := NewEntityNoteRepository(db)
	taskRepo := NewTaskRepository(db)

	test.SeedTestData()

	// Get an existing task
	task, err := taskRepo.GetByKey(ctx, "T-E99-F99-004")
	if err != nil {
		t.Fatalf("Failed to get test task: %v", err)
	}
	taskIDToDelete := task.ID

	// Create notes for the task
	createdBy := "test-agent"
	for i := 0; i < 3; i++ {
		note := &models.EntityNote{
			EntityType: models.EntityTypeTask,
			EntityID:   taskIDToDelete,
			NoteType:   models.NoteTypeComment,
			Content:    "Test note",
			CreatedBy:  &createdBy,
		}
		err = noteRepo.Create(ctx, note)
		if err != nil {
			t.Fatalf("Failed to create note: %v", err)
		}
	}

	// Verify notes exist
	notes, err := noteRepo.GetByEntity(ctx, models.EntityTypeTask, taskIDToDelete)
	if err != nil {
		t.Fatalf("Failed to get notes: %v", err)
	}
	if len(notes) != 3 {
		t.Errorf("Expected 3 notes, got %d", len(notes))
	}

	// Delete the task
	_, err = database.ExecContext(ctx, "DELETE FROM tasks WHERE id = ?", taskIDToDelete)
	if err != nil {
		t.Fatalf("Failed to delete task: %v", err)
	}

	// Verify notes are cascade deleted
	notes, err = noteRepo.GetByEntity(ctx, models.EntityTypeTask, taskIDToDelete)
	if err != nil {
		t.Fatalf("Failed to get notes after task deletion: %v", err)
	}
	if len(notes) != 0 {
		t.Errorf("Expected 0 notes after task deletion, got %d", len(notes))
	}
}

// TestCreateTaskNoteWithMetadata tests creating a task note with metadata
func TestCreateTaskNoteWithMetadata(t *testing.T) {
	ctx := context.Background()
	database := test.GetTestDB()
	db := NewDB(database)
	noteRepo := NewEntityNoteRepository(db)

	_, _ = test.SeedTestData()

	// Get a task to add note to
	var taskID int64
	err := database.QueryRowContext(ctx, "SELECT id FROM tasks WHERE key = 'T-E99-F99-001'").Scan(&taskID)
	if err != nil {
		t.Fatalf("Failed to get test task: %v", err)
	}

	// Create a task note with metadata
	createdBy := "test-agent"
	metadata := `{"history_id": 123, "from_status": "draft", "to_status": "in_progress"}`
	note := &models.EntityNote{
		EntityType: models.EntityTypeTask,
		EntityID:   taskID,
		NoteType:   models.NoteTypeDecision,
		Content:    "Rejection reason",
		CreatedBy:  &createdBy,
		Metadata:   &metadata,
	}

	err = noteRepo.Create(ctx, note)
	if err != nil {
		t.Fatalf("Failed to create entity note with metadata: %v", err)
	}

	if note.ID == 0 {
		t.Error("Expected note ID to be set after creation")
	}

	// Retrieve the note and verify metadata
	retrieved, err := noteRepo.GetByID(ctx, note.ID)
	if err != nil {
		t.Fatalf("Failed to get note: %v", err)
	}

	if retrieved.Metadata == nil {
		t.Error("Expected metadata to be set")
	} else if *retrieved.Metadata != metadata {
		t.Errorf("Expected metadata %q, got %q", metadata, *retrieved.Metadata)
	}
}

// TestCreateTaskNoteWithoutMetadata tests creating a task note without metadata
func TestCreateTaskNoteWithoutMetadata(t *testing.T) {
	ctx := context.Background()
	database := test.GetTestDB()
	db := NewDB(database)
	noteRepo := NewEntityNoteRepository(db)

	_, _ = test.SeedTestData()

	// Get a task
	var taskID int64
	err := database.QueryRowContext(ctx, "SELECT id FROM tasks WHERE key = 'T-E99-F99-002'").Scan(&taskID)
	if err != nil {
		t.Fatalf("Failed to get test task: %v", err)
	}

	// Create a note without metadata (should be NULL)
	createdBy := "test-agent"
	note := &models.EntityNote{
		EntityType: models.EntityTypeTask,
		EntityID:   taskID,
		NoteType:   models.NoteTypeComment,
		Content:    "Simple comment",
		CreatedBy:  &createdBy,
		Metadata:   nil,
	}

	err = noteRepo.Create(ctx, note)
	if err != nil {
		t.Fatalf("Failed to create entity note: %v", err)
	}

	// Verify note was created with NULL metadata
	retrieved, err := noteRepo.GetByID(ctx, note.ID)
	if err != nil {
		t.Fatalf("Failed to get note: %v", err)
	}

	if retrieved.Metadata != nil {
		t.Errorf("Expected metadata to be NULL, got %v", retrieved.Metadata)
	}
}

// TestIndexOnNoteTypeAndTaskID tests that the entity_notes index exists for performance
func TestIndexOnNoteTypeAndTaskID(t *testing.T) {
	ctx := context.Background()
	database := test.GetTestDB()

	// Check that entity_notes indexes exist
	query := `
		SELECT name FROM sqlite_master
		WHERE type = 'index'
		AND name LIKE 'idx_entity_notes%'
	`

	rows, err := database.QueryContext(ctx, query)
	if err != nil {
		t.Fatalf("Failed to query indexes: %v", err)
	}
	defer rows.Close()

	var indexNames []string
	for rows.Next() {
		var name string
		if err := rows.Scan(&name); err != nil {
			t.Fatalf("Failed to scan index name: %v", err)
		}
		indexNames = append(indexNames, name)
	}

	if len(indexNames) == 0 {
		t.Error("Expected at least one entity_notes index to exist")
	}
}

// TestMetadataColumnExists tests that metadata column exists in entity_notes table
func TestMetadataColumnExists(t *testing.T) {
	ctx := context.Background()
	database := test.GetTestDB()

	// Check that metadata column exists in entity_notes
	var columnCount int
	err := database.QueryRowContext(ctx, `
		SELECT COUNT(*) FROM pragma_table_info('entity_notes') WHERE name = 'metadata'
	`).Scan(&columnCount)
	if err != nil {
		t.Fatalf("Failed to check metadata column: %v", err)
	}

	if columnCount != 1 {
		t.Errorf("Expected metadata column to exist in entity_notes, got count %d", columnCount)
	}
}

// TestGetRejectionHistory tests retrieving rejection history for a task
func TestGetRejectionHistory(t *testing.T) {
	ctx := context.Background()
	database := test.GetTestDB()
	noteRepo, task, cleanup := setupRejectionHistoryTask(t, ctx, database, "T-E99-F99-010", "Test Task for Rejection History", true)
	defer cleanup()

	rejectedBy1 := "reviewer-agent-001"
	docPath := "docs/plan/bugs/BUG-2026-046.md"
	note1, err := noteRepo.CreateRejectionNote(ctx, models.EntityTypeTask, task.ID, 1001, "ready_for_code_review", "in_development",
		"Missing error handling for database.Query() on line 67. Add null check.", rejectedBy1, &docPath)
	if err != nil {
		t.Fatalf("Failed to create first rejection note: %v", err)
	}
	defer func() { _, _ = database.ExecContext(ctx, "DELETE FROM entity_notes WHERE id = ?", note1.ID) }()

	rejectedBy2 := "qa-agent-003"
	note2, err := noteRepo.CreateRejectionNote(ctx, models.EntityTypeTask, task.ID, 1002, "ready_for_qa", "in_development",
		"Tests fail on edge case: empty user input. Add validation.", rejectedBy2, nil)
	if err != nil {
		t.Fatalf("Failed to create second rejection note: %v", err)
	}
	defer func() { _, _ = database.ExecContext(ctx, "DELETE FROM entity_notes WHERE id = ?", note2.ID) }()

	history, err := noteRepo.GetRejectionHistory(ctx, models.EntityTypeTask, task.ID)
	if err != nil {
		t.Fatalf("GetRejectionHistory() error = %v", err)
	}
	if len(history) != 2 {
		t.Fatalf("Expected 2 rejections, got %d", len(history))
	}

	// Verify most recent first (note2 was created after note1)
	assertRejectionEntry(t, history[0], rejectedBy2, "ready_for_qa", "in_development", nil)
	// Verify first rejection has document
	assertRejectionEntry(t, history[1], rejectedBy1, "ready_for_code_review", "in_development", &docPath)
}

// TestGetRejectionHistory_EmptyList tests GetRejectionHistory returns empty list when no rejections
func TestGetRejectionHistory_EmptyList(t *testing.T) {
	ctx := context.Background()
	database := test.GetTestDB()
	db := NewDB(database)
	noteRepo := NewEntityNoteRepository(db)

	// Clean up
	_, _ = database.ExecContext(ctx, "DELETE FROM tasks WHERE key LIKE 'T-E99-F99-%'")

	// Seed test data
	_, featureID := test.SeedTestData()

	// Create a test task with no rejections
	taskRepo := NewTaskRepository(db)
	task := &models.Task{BaseEntity: models.BaseEntity{Key: "T-E99-F99-011",
		Title: "Test Task No Rejections"}, Status: models.TaskStatus("todo"),
		FeatureID: featureID,
		Priority:  5,
	}

	err := taskRepo.Create(ctx, task)
	if err != nil {
		t.Fatalf("Failed to create test task: %v", err)
	}
	defer func() {
		_, _ = database.ExecContext(ctx, "DELETE FROM tasks WHERE id = ?", task.ID)
	}()

	// Get rejection history - should be empty
	history, err := noteRepo.GetRejectionHistory(ctx, models.EntityTypeTask, task.ID)
	if err != nil {
		t.Fatalf("GetRejectionHistory() error = %v", err)
	}

	if len(history) != 0 {
		t.Errorf("Expected empty rejection history, got %d entries", len(history))
	}
}

// TestGetRejectionHistory_MultipleRejections tests ordering with multiple rejections
func TestGetRejectionHistory_MultipleRejections(t *testing.T) {
	ctx := context.Background()
	database := test.GetTestDB()
	noteRepo, task, cleanup := setupRejectionHistoryTask(t, ctx, database, "T-E99-F99-012", "Test Task Multiple Rejections", false)
	defer cleanup()

	createSequentialRejectionNotes(t, ctx, noteRepo, task.ID, 3)

	history, err := noteRepo.GetRejectionHistory(ctx, models.EntityTypeTask, task.ID)
	if err != nil {
		t.Fatalf("GetRejectionHistory() error = %v", err)
	}
	if len(history) != 3 {
		t.Errorf("Expected 3 rejections, got %d", len(history))
	}
	// Verify they're ordered most recent first (reverse chronological)
	if len(history) >= 1 && history[0].RejectedBy != "reviewer-3" {
		t.Errorf("Expected most recent from reviewer-3, got %s", history[0].RejectedBy)
	}
	if len(history) >= 3 && history[2].RejectedBy != "reviewer-1" {
		t.Errorf("Expected oldest from reviewer-1, got %s", history[2].RejectedBy)
	}

	_, _ = database.ExecContext(ctx, "DELETE FROM entity_notes WHERE entity_type = 'task' AND entity_id = ?", task.ID)
}
