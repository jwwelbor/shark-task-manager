package repository

import (
	"context"
	"database/sql"
	"fmt"
	"testing"

	"github.com/jwwelbor/shark-task-manager/internal/config"
	"github.com/jwwelbor/shark-task-manager/internal/models"
	"github.com/jwwelbor/shark-task-manager/internal/test"
	"github.com/stretchr/testify/require"
)

func createAutoUnblockTask(
	t *testing.T,
	ctx context.Context,
	taskRepo *TaskRepository,
	featureID int64,
	key, title, status string,
	dependsOn *string,
) *models.Task {
	t.Helper()
	task := &models.Task{
		BaseEntity: models.BaseEntity{
			Key:         key,
			Title:       title,
			Description: stringPtr(""),
		},
		FeatureID: featureID,
		Status:    models.TaskStatus(status),
		Priority:  5,
		DependsOn: dependsOn,
	}
	require.NoError(t, taskRepo.Create(ctx, task))
	return task
}

func addTaskDependsOnRelationship(t *testing.T, ctx context.Context, database *sql.DB, fromTaskID, toTaskID int64) {
	t.Helper()
	_, err := database.ExecContext(ctx,
		"INSERT INTO entity_relationships (from_entity_type, from_entity_id, to_entity_type, to_entity_id, relationship_type) VALUES ('task', ?, 'task', ?, 'depends_on')",
		fromTaskID, toTaskID)
	require.NoError(t, err)
}

func setTaskBlockedReason(t *testing.T, ctx context.Context, database *sql.DB, taskID int64, reason string) {
	t.Helper()
	_, err := database.ExecContext(ctx,
		"UPDATE tasks SET blocked_reason = ?, blocked_at = CURRENT_TIMESTAMP WHERE id = ?",
		reason, taskID)
	require.NoError(t, err)
}

func runAutoUnblockTx(t *testing.T, ctx context.Context, db *DB, taskRepo *TaskRepository, taskKey string, terminalStatuses []string) []string {
	t.Helper()
	tx, err := db.BeginTxContext(ctx)
	require.NoError(t, err)
	defer func() { _ = tx.Rollback() }()

	unblocked, err := taskRepo.AutoUnblockDependents(ctx, tx, taskKey, terminalStatuses)
	require.NoError(t, err)
	require.NoError(t, tx.Commit())
	return unblocked
}

func runCallerTerminalStatusCase(t *testing.T, depStatus string, terminalStatuses []string) []string {
	t.Helper()
	ctx := context.Background()
	database := test.GetTestDB()
	db := NewDB(database)
	taskRepo := NewTaskRepository(db)

	_, featureID, cleanup := setupAutoUnblockTest(t)
	defer cleanup()

	createAutoUnblockTask(t, ctx, taskRepo, featureID, "T-E97-F01-001", "Prerequisite", depStatus, nil)
	dependent := createAutoUnblockTask(t, ctx, taskRepo, featureID, "T-E97-F01-002", "Dependent", "blocked", stringPtr(`["T-E97-F01-001"]`))
	setTaskBlockedReason(t, ctx, database, dependent.ID, "Prerequisite task T-E97-F01-001 was reopened")
	return runAutoUnblockTx(t, ctx, db, taskRepo, "T-E97-F01-001", terminalStatuses)
}

func mustGetResetTask(t *testing.T, ctx context.Context, database *sql.DB, taskRepo *TaskRepository, key string, status models.TaskStatus) *models.Task {
	t.Helper()
	task, err := taskRepo.GetByKey(ctx, key)
	if err != nil {
		t.Fatalf("Failed to get test task: %v", err)
	}
	_, _ = database.ExecContext(ctx, "UPDATE tasks SET status = ? WHERE id = ?", status, task.ID)
	return task
}

func assertTaskStatusEquals(t *testing.T, ctx context.Context, taskRepo *TaskRepository, taskID int64, want models.TaskStatus) *models.Task {
	t.Helper()
	updated, _ := taskRepo.GetByID(ctx, taskID)
	if updated.Status != want {
		t.Errorf("Expected status %s, got %s", want, updated.Status)
	}
	return updated
}

func assertTaskHistoryMinCount(t *testing.T, ctx context.Context, database *sql.DB, taskID int64, minCount int) {
	t.Helper()
	var historyCount int
	err := database.QueryRowContext(ctx, "SELECT COUNT(*) FROM entity_history WHERE entity_type = 'task' AND entity_id = ?", taskID).Scan(&historyCount)
	if err != nil {
		t.Fatalf("Failed to query history: %v", err)
	}
	if historyCount < minCount {
		t.Errorf("Expected at least %d history records, got %d", minCount, historyCount)
	}
}

type taskNoteValidationCase struct {
	name        string
	note        *models.EntityNote
	expectError bool
}

func taskNoteValidationCases() []taskNoteValidationCase {
	return []taskNoteValidationCase{
		{
			name: "invalid entity ID",
			note: &models.EntityNote{
				EntityType: models.EntityTypeTask,
				EntityID:   0,
				NoteType:   models.NoteTypeComment,
				Content:    "Test",
			},
			expectError: true,
		},
		{
			name: "invalid note type",
			note: &models.EntityNote{
				EntityType: models.EntityTypeTask,
				EntityID:   1,
				NoteType:   "invalid_type",
				Content:    "Test",
			},
			expectError: true,
		},
		{
			name: "empty content",
			note: &models.EntityNote{
				EntityType: models.EntityTypeTask,
				EntityID:   1,
				NoteType:   models.NoteTypeComment,
				Content:    "",
			},
			expectError: true,
		},
	}
}

func getTaskIDByKey(t *testing.T, ctx context.Context, database *sql.DB, key string) int64 {
	t.Helper()
	var taskID int64
	if err := database.QueryRowContext(ctx, "SELECT id FROM tasks WHERE key = ?", key).Scan(&taskID); err != nil {
		t.Fatalf("Failed to get test task %s: %v", key, err)
	}
	return taskID
}

func assertEntityNoteFields(t *testing.T, retrieved, want *models.EntityNote, wantCreatedBy string) {
	t.Helper()
	if retrieved.ID != want.ID {
		t.Errorf("Expected ID %d, got %d", want.ID, retrieved.ID)
	}
	if retrieved.EntityID != want.EntityID {
		t.Errorf("Expected EntityID %d, got %d", want.EntityID, retrieved.EntityID)
	}
	if retrieved.EntityType != want.EntityType {
		t.Errorf("Expected EntityType %s, got %s", want.EntityType, retrieved.EntityType)
	}
	if retrieved.NoteType != want.NoteType {
		t.Errorf("Expected NoteType %s, got %s", want.NoteType, retrieved.NoteType)
	}
	if retrieved.Content != want.Content {
		t.Errorf("Expected Content %s, got %s", want.Content, retrieved.Content)
	}
	if retrieved.CreatedBy == nil || *retrieved.CreatedBy != wantCreatedBy {
		t.Errorf("Expected CreatedBy to be '%s'", wantCreatedBy)
	}
}

func createTestTaskNotes(t *testing.T, ctx context.Context, noteRepo *EntityNoteRepository, notes []*models.EntityNote) {
	t.Helper()
	for _, note := range notes {
		if err := noteRepo.Create(ctx, note); err != nil {
			t.Fatalf("Failed to create note: %v", err)
		}
	}
}

func assertNotesOrderedByCreatedAt(t *testing.T, notes []*models.EntityNote) {
	t.Helper()
	for i := 1; i < len(notes); i++ {
		if notes[i].CreatedAt.Before(notes[i-1].CreatedAt) {
			t.Error("Notes should be ordered by created_at ascending")
		}
	}
}

func assertNotesHaveTypes(t *testing.T, notes []*models.EntityNote, msg string, allowed ...models.NoteType) {
	t.Helper()
	allowedSet := make(map[models.NoteType]bool, len(allowed))
	for _, nt := range allowed {
		allowedSet[nt] = true
	}
	for _, note := range notes {
		if !allowedSet[note.NoteType] {
			t.Errorf("%s, got %s", msg, note.NoteType)
		}
	}
}

func searchTaskNotesExpectMin(t *testing.T, ctx context.Context, noteRepo *EntityNoteRepository, query string, types []string, minCount int, desc string) []*models.EntityNote {
	t.Helper()
	results, err := noteRepo.Search(ctx, query, types, nil, "", "")
	if err != nil {
		t.Fatalf("Failed to search %s: %v", desc, err)
	}
	if len(results) < minCount {
		t.Errorf("Expected at least %d %s, got %d", minCount, desc, len(results))
	}
	return results
}

func setupRejectionHistoryTask(t *testing.T, ctx context.Context, database *sql.DB, key, title string, cleanHistory bool) (*EntityNoteRepository, *models.Task, func()) {
	t.Helper()
	db := NewDB(database)
	noteRepo := NewEntityNoteRepository(db)

	_, _ = database.ExecContext(ctx, "DELETE FROM entity_notes WHERE note_type = ? AND entity_type = 'task' AND entity_id IN (SELECT id FROM tasks WHERE key LIKE 'T-E99-F99-%')", "rejection")
	if cleanHistory {
		_, _ = database.ExecContext(ctx, "DELETE FROM entity_history WHERE entity_type = 'task' AND entity_id IN (SELECT id FROM tasks WHERE key LIKE 'T-E99-F99-%')")
	}
	_, _ = database.ExecContext(ctx, "DELETE FROM tasks WHERE key LIKE 'T-E99-F99-%'")

	_, featureID := test.SeedTestData()
	taskRepo := NewTaskRepository(db)
	task := &models.Task{
		BaseEntity: models.BaseEntity{Key: key, Title: title},
		Status:     models.TaskStatus("todo"),
		FeatureID:  featureID,
		Priority:   5,
	}
	if err := taskRepo.Create(ctx, task); err != nil {
		t.Fatalf("Failed to create test task: %v", err)
	}
	cleanup := func() {
		_, _ = database.ExecContext(ctx, "DELETE FROM tasks WHERE id = ?", task.ID)
	}
	return noteRepo, task, cleanup
}

func assertRejectionEntry(t *testing.T, entry *RejectionHistoryEntry, wantBy, wantFrom, wantTo string, wantDoc *string) {
	t.Helper()
	if entry.RejectedBy != wantBy {
		t.Errorf("Expected rejection from %s, got %s", wantBy, entry.RejectedBy)
	}
	if entry.FromStatus != wantFrom {
		t.Errorf("Expected from_status '%s', got %s", wantFrom, entry.FromStatus)
	}
	if entry.ToStatus != wantTo {
		t.Errorf("Expected to_status '%s', got %s", wantTo, entry.ToStatus)
	}
	assertRejectionDocPath(t, entry.ReasonDocument, wantDoc)
}

func assertRejectionDocPath(t *testing.T, got, want *string) {
	t.Helper()
	if want == nil {
		if got != nil {
			t.Errorf("Expected no document for rejection, got %v", *got)
		}
		return
	}
	if got == nil {
		t.Errorf("Expected document path %s, got nil", *want)
	} else if *got != *want {
		t.Errorf("Expected document path %s, got %s", *want, *got)
	}
}

func createSequentialRejectionNotes(t *testing.T, ctx context.Context, noteRepo *EntityNoteRepository, taskID int64, count int) {
	t.Helper()
	for i := 1; i <= count; i++ {
		rejectedBy := fmt.Sprintf("reviewer-%d", i)
		_, err := noteRepo.CreateRejectionNote(
			ctx,
			models.EntityTypeTask,
			taskID,
			int64(2000+i),
			"ready_for_code_review",
			"in_development",
			fmt.Sprintf("Issue %d: Add validation", i),
			rejectedBy,
			nil,
		)
		if err != nil {
			t.Fatalf("Failed to create rejection note %d: %v", i, err)
		}
	}
}

func newStrictWorkflowConfig(withMetadata bool) *config.WorkflowConfig {
	cfg := &config.WorkflowConfig{
		Version: "1.0",
		StatusFlow: map[string][]string{
			"todo":             {"in_progress"},
			"in_progress":      {"completed"},
			"completed":        {},
			"blocked":          {},
			"ready_for_review": {},
		},
		SpecialStatuses: map[string][]string{
			config.StartStatusKey:    {"todo"},
			config.CompleteStatusKey: {"completed"},
		},
	}
	if withMetadata {
		cfg.StatusMetadata = map[string]config.StatusMetadata{
			"todo":             {ProgressWeight: 0, Phase: "planning"},
			"in_progress":      {ProgressWeight: 50, Phase: "development"},
			"completed":        {ProgressWeight: 100, Phase: "done"},
			"blocked":          {ProgressWeight: 25, Phase: "planning"},
			"ready_for_review": {ProgressWeight: 75, Phase: "review"},
		}
	}
	return cfg
}

func assertLatestHistoryForced(t *testing.T, ctx context.Context, database *sql.DB, taskID int64, toStatus models.TaskStatus, wantForced bool) {
	t.Helper()
	var forced bool
	err := database.QueryRowContext(ctx,
		"SELECT forced FROM entity_history WHERE entity_type = 'task' AND entity_id = ? AND to_status = ? ORDER BY changed_at DESC LIMIT 1",
		taskID, toStatus).Scan(&forced)
	if err != nil {
		t.Fatalf("Failed to query history: %v", err)
	}
	if forced != wantForced {
		t.Errorf("Expected history record to have forced=%t, got %t", wantForced, forced)
	}
}

func newE2EWorkflowConfig() *config.WorkflowConfig {
	return &config.WorkflowConfig{
		Version: "1.0",
		StatusFlow: map[string][]string{
			"todo":             {"in_progress", "blocked"},
			"in_progress":      {"ready_for_review", "blocked"},
			"ready_for_review": {"completed", "in_progress"},
			"completed":        {},
			"blocked":          {"todo"},
		},
		StatusMetadata: map[string]config.StatusMetadata{
			"todo":             {Color: "gray", Description: "Task ready to start", Phase: "planning", AgentTypes: []string{"developer"}},
			"in_progress":      {Color: "blue", Description: "Actively being worked on", Phase: "development", AgentTypes: []string{"developer", "backend"}},
			"ready_for_review": {Color: "yellow", Description: "Awaiting code review", Phase: "review", AgentTypes: []string{"tech-lead"}},
			"completed":        {Color: "green", Description: "Approved and merged", Phase: "done", AgentTypes: []string{}},
			"blocked":          {Color: "red", Description: "Blocked by external dependency", Phase: "blocked", AgentTypes: []string{"project-manager"}},
		},
		SpecialStatuses: map[string][]string{
			config.StartStatusKey:    {"todo"},
			config.CompleteStatusKey: {"completed"},
		},
	}
}

func runE2EHappyPath(t *testing.T, ctx context.Context, database *sql.DB, repo *TaskRepository, taskID int64, developer, techLead string) {
	t.Helper()
	if err := repo.UpdateStatus(ctx, taskID, models.TaskStatus("in_progress"), &developer, nil); err != nil {
		t.Fatalf("Failed to start task: %v", err)
	}
	notes := "Implementation complete, tests passing"
	if err := repo.UpdateStatus(ctx, taskID, models.TaskStatus("ready_for_review"), &developer, &notes); err != nil {
		t.Fatalf("Failed to submit for review: %v", err)
	}
	approvalNotes := "LGTM, merging"
	if err := repo.UpdateStatus(ctx, taskID, models.TaskStatus("completed"), &techLead, &approvalNotes); err != nil {
		t.Fatalf("Failed to approve: %v", err)
	}
	assertTaskStatusEquals(t, ctx, repo, taskID, models.TaskStatus("completed"))
	var historyCount int
	_ = database.QueryRowContext(ctx, "SELECT COUNT(*) FROM entity_history WHERE entity_type = 'task' AND entity_id = ?", taskID).Scan(&historyCount)
	if historyCount != 3 {
		t.Errorf("Expected 3 history records, got %d", historyCount)
	}
}

func runE2EInvalidTransitionsAllowed(t *testing.T, ctx context.Context, database *sql.DB, repo *TaskRepository, taskID int64, developer string) {
	t.Helper()
	// NOTE: Workflow validation has moved to the service layer.
	_, _ = database.ExecContext(ctx, "UPDATE tasks SET status = ? WHERE id = ?", models.TaskStatus("in_progress"), taskID)
	if err := repo.UpdateStatus(ctx, taskID, models.TaskStatus("completed"), &developer, nil); err != nil {
		t.Errorf("Repo should allow any transition (validation moved to service): %v", err)
	}
	assertTaskStatusEquals(t, ctx, repo, taskID, models.TaskStatus("completed"))
	_, _ = database.ExecContext(ctx, "UPDATE tasks SET status = ? WHERE id = ?", models.TaskStatus("in_progress"), taskID)
}

func runE2EForceBypassValidation(t *testing.T, ctx context.Context, database *sql.DB, repo *TaskRepository, taskID int64, techLead string) {
	t.Helper()
	_, _ = database.ExecContext(ctx, "DELETE FROM entity_history WHERE entity_type = 'task' AND entity_id = ?", taskID)
	_, _ = database.ExecContext(ctx, "UPDATE tasks SET status = ? WHERE id = ?", models.TaskStatus("todo"), taskID)
	emergencyNotes := "Emergency hotfix deployment"
	if err := repo.UpdateStatusForced(ctx, taskID, models.TaskStatus("completed"), &techLead, &emergencyNotes, nil, nil, true); err != nil {
		t.Fatalf("Forced transition should succeed: %v", err)
	}
	assertTaskStatusEquals(t, ctx, repo, taskID, models.TaskStatus("completed"))
	var forced bool
	_ = database.QueryRowContext(ctx,
		"SELECT forced FROM entity_history WHERE entity_type = 'task' AND entity_id = ? ORDER BY changed_at DESC LIMIT 1",
		taskID).Scan(&forced)
	if !forced {
		t.Error("Expected forced transition to have forced=true in history")
	}
}

func runE2EBlockingWorkflow(t *testing.T, ctx context.Context, database *sql.DB, repo *TaskRepository, taskID int64, developer string) {
	t.Helper()
	_, _ = database.ExecContext(ctx, "UPDATE tasks SET status = ? WHERE id = ?", models.TaskStatus("in_progress"), taskID)
	blockReason := "Waiting for API specification"
	if err := repo.UpdateStatusForced(ctx, taskID, models.TaskStatus("blocked"), &developer, &blockReason, nil, nil, false); err != nil {
		t.Fatalf("Failed to block task: %v", err)
	}
	assertTaskStatusEquals(t, ctx, repo, taskID, models.TaskStatus("blocked"))
	if err := repo.UpdateStatusForced(ctx, taskID, models.TaskStatus("todo"), &developer, nil, nil, nil, false); err != nil {
		t.Fatalf("Failed to unblock task: %v", err)
	}
	assertTaskStatusEquals(t, ctx, repo, taskID, models.TaskStatus("todo"))
}

func runE2EReopenWorkflow(t *testing.T, ctx context.Context, database *sql.DB, repo *TaskRepository, taskID int64, techLead string) {
	t.Helper()
	_, _ = database.ExecContext(ctx, "UPDATE tasks SET status = ? WHERE id = ?", models.TaskStatus("ready_for_review"), taskID)
	reopenNotes := "Found bug in edge case handling, please fix"
	if err := repo.UpdateStatusForced(ctx, taskID, models.TaskStatus("in_progress"), &techLead, &reopenNotes, nil, nil, false); err != nil {
		t.Fatalf("Failed to reopen task: %v", err)
	}
	assertTaskStatusEquals(t, ctx, repo, taskID, models.TaskStatus("in_progress"))
}
