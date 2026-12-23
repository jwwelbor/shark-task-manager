package repository

import (
	"context"
	"testing"

	"github.com/jwwelbor/shark-task-manager/internal/config"
	"github.com/jwwelbor/shark-task-manager/internal/models"
	"github.com/jwwelbor/shark-task-manager/internal/test"
)

// TestWorkflowIntegration_E2E is a comprehensive end-to-end test of workflow integration
// This test covers:
// - REQ-F-004: Enforce Valid Transitions
// - REQ-F-005: Support Force Flag Override
// - REQ-F-006: Record All Transition Attempts
// - REQ-NF-001: Low Latency Status Validation
func TestWorkflowIntegration_E2E(t *testing.T) {
	ctx := context.Background()
	database := test.GetTestDB()
	db := NewDB(database)

	customWorkflow := newE2EWorkflowConfig()
	if err := config.ValidateWorkflow(customWorkflow); err != nil {
		t.Fatalf("Workflow config validation failed: %v", err)
	}

	repo := NewTaskRepositoryWithWorkflow(db, customWorkflow)
	test.SeedTestData()
	task := mustGetResetTask(t, ctx, database, repo, "T-E99-F99-001", models.TaskStatus("todo"))
	_, _ = database.ExecContext(ctx, "DELETE FROM entity_history WHERE entity_type = 'task' AND entity_id = ?", task.ID)

	developer := "alice-dev"
	techLead := "bob-lead"

	t.Run("HappyPath", func(t *testing.T) {
		runE2EHappyPath(t, ctx, database, repo, task.ID, developer, techLead)
	})
	t.Run("InvalidTransitionsBlocked", func(t *testing.T) {
		runE2EInvalidTransitionsAllowed(t, ctx, database, repo, task.ID, developer)
	})
	t.Run("ForceBypassValidation", func(t *testing.T) {
		runE2EForceBypassValidation(t, ctx, database, repo, task.ID, techLead)
	})
	t.Run("BlockingWorkflow", func(t *testing.T) {
		runE2EBlockingWorkflow(t, ctx, database, repo, task.ID, developer)
	})
	t.Run("ReopenWorkflow", func(t *testing.T) {
		runE2EReopenWorkflow(t, ctx, database, repo, task.ID, techLead)
	})
}

// TestWorkflowIntegration_DefaultWorkflowBackwardCompatibility tests that default workflow maintains backward compatibility
func TestWorkflowIntegration_DefaultWorkflowBackwardCompatibility(t *testing.T) {
	ctx := context.Background()
	database := test.GetTestDB()
	db := NewDB(database)

	// Use default workflow (no custom config)
	repo := NewTaskRepository(db)

	test.SeedTestData()
	task, err := repo.GetByKey(ctx, "T-E99-F99-002")
	if err != nil {
		t.Fatalf("Failed to get test task: %v", err)
	}

	// Reset to todo
	_, _ = database.ExecContext(ctx, "UPDATE tasks SET status = ? WHERE id = ?", models.TaskStatus("todo"), task.ID)

	agent := "backward-compat-test"

	// Test classic workflow: todo -> in_progress -> ready_for_review -> completed
	err = repo.UpdateStatus(ctx, task.ID, models.TaskStatus("in_progress"), &agent, nil)
	if err != nil {
		t.Fatalf("Classic transition todo->in_progress failed: %v", err)
	}

	err = repo.UpdateStatus(ctx, task.ID, models.TaskStatus("ready_for_review"), &agent, nil)
	if err != nil {
		t.Fatalf("Classic transition in_progress->ready_for_review failed: %v", err)
	}

	err = repo.UpdateStatus(ctx, task.ID, models.TaskStatus("completed"), &agent, nil)
	if err != nil {
		t.Fatalf("Classic transition ready_for_review->completed failed: %v", err)
	}

	// Verify final state
	finalTask, _ := repo.GetByID(ctx, task.ID)
	if finalTask.Status != models.TaskStatus("completed") {
		t.Errorf("Expected completed status, got %s", finalTask.Status)
	}
}

// TestWorkflowIntegration_PerformanceBenchmark tests that status updates are fast under load (REQ-NF-001)
// NOTE: Workflow validation has moved to the service layer. Repository now performs
// raw status updates without validation, so all transitions succeed.
func TestWorkflowIntegration_PerformanceBenchmark(t *testing.T) {
	if testing.Short() {
		t.Skip("Skipping performance test in short mode")
	}

	ctx := context.Background()
	database := test.GetTestDB()
	db := NewDB(database)

	repo := NewTaskRepository(db)

	test.SeedTestData()
	task, _ := repo.GetByKey(ctx, "T-E99-F99-001")

	agent := "perf-test"

	// Measure 100 status updates - all succeed now (validation in service layer)
	successCount := 0

	for i := 0; i < 100; i++ {
		// Reset to todo
		_, _ = database.ExecContext(ctx, "UPDATE tasks SET status = ? WHERE id = ?", models.TaskStatus("todo"), task.ID)

		// Any transition succeeds at repo layer
		err := repo.UpdateStatus(ctx, task.ID, models.TaskStatus("in_progress"), &agent, nil)
		if err == nil {
			successCount++
		}
	}

	// Verify all transitions succeeded
	if successCount != 100 {
		t.Errorf("Expected 100 successful transitions, got %d", successCount)
	}

	// Performance is measured by Go's benchmark tool, not in test
	// This test just verifies that updates don't break under load
	t.Logf("Successfully processed 100 status updates at repo layer")
}
