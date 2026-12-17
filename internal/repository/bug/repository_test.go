package bug

import (
	"context"
	"github.com/stretchr/testify/require"
	"strings"
	"testing"

	"github.com/jwwelbor/shark-task-manager/internal/models"
	"github.com/jwwelbor/shark-task-manager/internal/test"

	"github.com/jwwelbor/shark-task-manager/internal/repository/dbconn"
)

func bugTestSetup(t *testing.T) (*BugRepository, func()) {
	t.Helper()
	ctx := context.Background()
	database := test.GetTestDB()
	db := dbconn.NewDB(database)
	repo := NewBugRepository(db)

	// Clean up existing test bugs before test
	_, _ = database.ExecContext(ctx, "DELETE FROM bugs WHERE key LIKE 'B9%'")

	cleanup := func() {
		_, _ = database.ExecContext(ctx, "DELETE FROM bugs WHERE key LIKE 'B9%'")
	}

	return repo, cleanup
}

func newTestBug(key, title, status string, severity models.BugSeverity) *models.Bug {
	return &models.Bug{BaseEntity: models.BaseEntity{Key: key,
		Title: title}, Status: models.BugStatus(status),
		Severity: severity,
	}
}

func TestBugRepository_Create(t *testing.T) {
	ctx := context.Background()
	repo, cleanup := bugTestSetup(t)
	defer cleanup()

	bug := newTestBug("B901", "Test bug for create", "reported", models.BugSeverityHigh)

	err := repo.Create(ctx, bug)
	if err != nil {
		t.Fatalf("Create() error = %v", err)
	}

	if bug.ID == 0 {
		t.Error("expected bug.ID to be set after Create()")
	}
}

func TestBugRepository_Create_ValidationFailure(t *testing.T) {
	ctx := context.Background()
	repo, cleanup := bugTestSetup(t)
	defer cleanup()

	// Bug with empty title should fail validation
	bug := &models.Bug{BaseEntity: models.BaseEntity{Key: "B902",
		Title: ""}, Status: models.BugStatus("reported"),
		Severity: models.BugSeverityHigh,
	}

	err := repo.Create(ctx, bug)
	if err == nil {
		t.Fatal("Create() should have returned error for empty title")
	}
}

func TestBugRepository_Create_DuplicateKey(t *testing.T) {
	ctx := context.Background()
	repo, cleanup := bugTestSetup(t)
	defer cleanup()

	bug1 := newTestBug("B903", "First bug", "reported", models.BugSeverityHigh)
	if err := repo.Create(ctx, bug1); err != nil {
		t.Fatalf("Create() first bug error = %v", err)
	}

	bug2 := newTestBug("B903", "Duplicate key bug", "reported", models.BugSeverityMedium)
	err := repo.Create(ctx, bug2)
	if err == nil {
		t.Fatal("Create() should have returned error for duplicate key")
	}
	if !strings.Contains(strings.ToUpper(err.Error()), "UNIQUE") {
		t.Errorf("expected UNIQUE constraint error, got: %v", err)
	}
}

func TestBugRepository_GetByKey(t *testing.T) {
	ctx := context.Background()
	repo, cleanup := bugTestSetup(t)
	defer cleanup()

	// Create a bug first
	original := newTestBug("B910", "Bug for GetByKey test", "reported", models.BugSeverityCritical)
	if err := repo.Create(ctx, original); err != nil {
		t.Fatalf("Create() error = %v", err)
	}

	t.Run("exact key match", func(t *testing.T) {
		bug, err := repo.GetByKey(ctx, "B910")
		if err != nil {
			t.Fatalf("GetByKey() error = %v", err)
		}
		if bug.Key != "B910" {
			t.Errorf("GetByKey() key = %q, want %q", bug.Key, "B910")
		}
		if bug.Title != "Bug for GetByKey test" {
			t.Errorf("GetByKey() title = %q, want %q", bug.Title, "Bug for GetByKey test")
		}
		if bug.Severity != models.BugSeverityCritical {
			t.Errorf("GetByKey() severity = %q, want %q", bug.Severity, models.BugSeverityCritical)
		}
	})

	t.Run("case insensitive", func(t *testing.T) {
		bug, err := repo.GetByKey(ctx, "b910")
		if err != nil {
			t.Fatalf("GetByKey(lowercase) error = %v", err)
		}
		if bug.Key != "B910" {
			t.Errorf("GetByKey(lowercase) key = %q, want %q", bug.Key, "B910")
		}
	})

	t.Run("not found", func(t *testing.T) {
		_, err := repo.GetByKey(ctx, "B999")
		if err == nil {
			t.Fatal("GetByKey() should have returned error for non-existent key")
		}
		if !strings.Contains(err.Error(), "not found") {
			t.Errorf("GetByKey() error = %q, expected 'not found'", err.Error())
		}
	})
}

func TestBugRepository_GetByID(t *testing.T) {
	ctx := context.Background()
	repo, cleanup := bugTestSetup(t)
	defer cleanup()

	original := newTestBug("B911", "Bug for GetByID test", "reported", models.BugSeverityMedium)
	if err := repo.Create(ctx, original); err != nil {
		t.Fatalf("Create() error = %v", err)
	}

	t.Run("found by ID", func(t *testing.T) {
		bug, err := repo.GetByID(ctx, original.ID)
		if err != nil {
			t.Fatalf("GetByID() error = %v", err)
		}
		if bug.ID != original.ID {
			t.Errorf("GetByID() ID = %d, want %d", bug.ID, original.ID)
		}
		if bug.Key != "B911" {
			t.Errorf("GetByID() key = %q, want %q", bug.Key, "B911")
		}
	})

	t.Run("not found", func(t *testing.T) {
		_, err := repo.GetByID(ctx, 999999)
		if err == nil {
			t.Fatal("GetByID() should have returned error for non-existent ID")
		}
		if !strings.Contains(err.Error(), "not found") {
			t.Errorf("GetByID() error = %q, expected 'not found'", err.Error())
		}
	})
}

func TestBugRepository_Update(t *testing.T) {
	ctx := context.Background()
	repo, cleanup := bugTestSetup(t)
	defer cleanup()

	bug := newTestBug("B920", "Original title", "reported", models.BugSeverityLow)
	if err := repo.Create(ctx, bug); err != nil {
		t.Fatalf("Create() error = %v", err)
	}

	bug.Title = "Updated title"
	bug.Severity = models.BugSeverityCritical

	if err := repo.Update(ctx, bug); err != nil {
		t.Fatalf("Update() error = %v", err)
	}

	// Verify update persisted
	updated, err := repo.GetByKey(ctx, "B920")
	if err != nil {
		t.Fatalf("GetByKey() after Update() error = %v", err)
	}
	if updated.Title != "Updated title" {
		t.Errorf("Update() title = %q, want %q", updated.Title, "Updated title")
	}
	if updated.Severity != models.BugSeverityCritical {
		t.Errorf("Update() severity = %q, want %q", updated.Severity, models.BugSeverityCritical)
	}
}

func TestBugRepository_UpdateIfStatusPreservesConcurrentTransition(t *testing.T) {
	ctx := context.Background()
	repo, cleanup := bugTestSetup(t)
	defer cleanup()
	bug := newTestBug("B922", "Original", "code_review", models.BugSeverityMedium)
	require.NoError(t, repo.Create(ctx, bug))
	require.NoError(t, repo.UpdateStatus(ctx, bug.ID, "development"))
	bug.Title = "Stale update"
	updated, err := repo.UpdateIfStatus(ctx, bug, "code_review")
	require.NoError(t, err)
	require.False(t, updated)
	got, err := repo.GetByKey(ctx, bug.Key)
	require.NoError(t, err)
	require.Equal(t, models.BugStatus("development"), got.Status)
	require.Equal(t, "Original", got.Title)
}

func TestBugRepository_Update_NotFound(t *testing.T) {
	ctx := context.Background()
	repo, cleanup := bugTestSetup(t)
	defer cleanup()

	bug := newTestBug("B921", "Non-existent bug", "reported", models.BugSeverityHigh)
	bug.ID = 999999 // Non-existent ID

	err := repo.Update(ctx, bug)
	if err == nil {
		t.Fatal("Update() should have returned error for non-existent ID")
	}
	if !strings.Contains(err.Error(), "not found") {
		t.Errorf("Update() error = %q, expected 'not found'", err.Error())
	}
}

func TestBugRepository_Delete(t *testing.T) {
	ctx := context.Background()
	repo, cleanup := bugTestSetup(t)
	defer cleanup()

	bug := newTestBug("B930", "Bug to delete", "reported", models.BugSeverityMedium)
	if err := repo.Create(ctx, bug); err != nil {
		t.Fatalf("Create() error = %v", err)
	}

	if err := repo.Delete(ctx, bug.ID); err != nil {
		t.Fatalf("Delete() error = %v", err)
	}

	// Verify deletion
	_, err := repo.GetByKey(ctx, "B930")
	if err == nil {
		t.Fatal("GetByKey() should have returned error for deleted bug")
	}
}

func TestBugRepository_Delete_NotFound(t *testing.T) {
	ctx := context.Background()
	repo, cleanup := bugTestSetup(t)
	defer cleanup()

	err := repo.Delete(ctx, 999999)
	if err == nil {
		t.Fatal("Delete() should have returned error for non-existent ID")
	}
	if !strings.Contains(err.Error(), "not found") {
		t.Errorf("Delete() error = %q, expected 'not found'", err.Error())
	}
}

func TestBugRepository_UpdateStatus(t *testing.T) {
	ctx := context.Background()
	repo, cleanup := bugTestSetup(t)
	defer cleanup()

	bug := newTestBug("B940", "Bug to update status", "reported", models.BugSeverityHigh)
	if err := repo.Create(ctx, bug); err != nil {
		t.Fatalf("Create() error = %v", err)
	}

	newStatus := models.BugStatus("triaged")
	if err := repo.UpdateStatus(ctx, bug.ID, newStatus); err != nil {
		t.Fatalf("UpdateStatus() error = %v", err)
	}

	// Verify status changed
	updated, err := repo.GetByKey(ctx, "B940")
	if err != nil {
		t.Fatalf("GetByKey() after UpdateStatus() error = %v", err)
	}
	if updated.Status != newStatus {
		t.Errorf("UpdateStatus() status = %q, want %q", updated.Status, newStatus)
	}
}

func TestBugRepository_UpdateStatus_NotFound(t *testing.T) {
	ctx := context.Background()
	repo, cleanup := bugTestSetup(t)
	defer cleanup()

	err := repo.UpdateStatus(ctx, 999999, models.BugStatus("triaged"))
	if err == nil {
		t.Fatal("UpdateStatus() should have returned error for non-existent ID")
	}
	if !strings.Contains(err.Error(), "not found") {
		t.Errorf("UpdateStatus() error = %q, expected 'not found'", err.Error())
	}
}

func TestBugRepository_GetNextKey(t *testing.T) {
	ctx := context.Background()
	database := test.GetTestDB()
	db := dbconn.NewDB(database)
	repo := NewBugRepository(db)

	// Clean all test bugs to have a controlled state
	_, _ = database.ExecContext(ctx, "DELETE FROM bugs WHERE key LIKE 'B9%'")

	// Get next key before any bugs with B9xx exist
	key1, err := repo.GetNextKey(ctx)
	if err != nil {
		t.Fatalf("GetNextKey() error = %v", err)
	}
	if len(key1) != 4 || key1[0] != 'B' {
		t.Errorf("GetNextKey() = %q, expected format B###", key1)
	}

	// Create a bug and verify next key increments
	bug := newTestBug(key1, "Bug for GetNextKey test", "reported", models.BugSeverityLow)
	if err := repo.Create(ctx, bug); err != nil {
		t.Fatalf("Create() error = %v", err)
	}
	defer database.ExecContext(ctx, "DELETE FROM bugs WHERE id = ?", bug.ID)

	key2, err := repo.GetNextKey(ctx)
	if err != nil {
		t.Fatalf("GetNextKey() second call error = %v", err)
	}
	if key2 == key1 {
		t.Errorf("GetNextKey() should return different key after creating bug, got same key %q", key2)
	}
}

func TestBugRepository_List(t *testing.T) {
	ctx := context.Background()
	database := test.GetTestDB()
	db := dbconn.NewDB(database)
	repo := NewBugRepository(db)

	// Clean up test bugs
	_, _ = database.ExecContext(ctx, "DELETE FROM bugs WHERE key IN ('B950','B951','B952')")

	// Create test bugs with different statuses/severities
	bugs := []*models.Bug{
		newTestBug("B950", "Critical reported bug", "reported", models.BugSeverityCritical),
		newTestBug("B951", "High triaged bug", "triaged", models.BugSeverityHigh),
		newTestBug("B952", "Low reported bug", "reported", models.BugSeverityLow),
	}

	for _, b := range bugs {
		if err := repo.Create(ctx, b); err != nil {
			t.Fatalf("Create() error = %v", err)
		}
	}
	defer func() {
		for _, b := range bugs {
			database.ExecContext(ctx, "DELETE FROM bugs WHERE id = ?", b.ID)
		}
	}()

	assertBugListAll(t, ctx, repo)
	assertBugListByStatus(t, ctx, repo)
	assertBugListBySeverity(t, ctx, repo)
	assertBugListByStatusAndSeverity(t, ctx, repo)
	assertBugListEmptyFilter(t, ctx, repo)
}
