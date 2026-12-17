package bug

import (
	"context"
	"testing"

	"github.com/jwwelbor/shark-task-manager/internal/models"
	"github.com/jwwelbor/shark-task-manager/internal/repository/dbconn"
	"github.com/jwwelbor/shark-task-manager/internal/test"
)

// TestBugRepository_List_TerminalStatusFiltering verifies that IncludeTerminal=false
// filters out exactly the statuses listed in TerminalStatuses, and that a custom
// terminal set (different from the hardcoded default) is respected.
func TestBugRepository_List_TerminalStatusFiltering(t *testing.T) {
	ctx := context.Background()
	database := test.GetTestDB()
	db := dbconn.NewDB(database)
	repo := NewBugRepository(db)

	_, _ = database.ExecContext(ctx, "DELETE FROM bugs WHERE key IN ('B980','B981','B982','B983')")

	bugs := []*models.Bug{
		newTestBug("B980", "Active bug", "reported", models.BugSeverityHigh),
		newTestBug("B981", "Resolved bug", "resolved", models.BugSeverityHigh),
		newTestBug("B982", "Wont-fix bug", "wont_fix", models.BugSeverityLow),
		newTestBug("B983", "Closed bug (custom terminal)", "closed", models.BugSeverityLow),
	}
	for _, b := range bugs {
		if err := repo.Create(ctx, b); err != nil {
			t.Fatalf("Create() error = %v", err)
		}
	}
	defer func() {
		_, _ = database.ExecContext(ctx, "DELETE FROM bugs WHERE key IN ('B980','B981','B982','B983')")
	}()

	assertDefaultTerminalFiltering(t, ctx, repo)
	assertCustomTerminalFiltering(t, ctx, repo)
	assertIncludeTerminalAll(t, ctx, repo)
}

func TestBugRepository_CountByStatus(t *testing.T) {
	ctx := context.Background()
	database := test.GetTestDB()
	db := dbconn.NewDB(database)
	repo := NewBugRepository(db)

	_, _ = database.ExecContext(ctx, "DELETE FROM bugs WHERE key IN ('B960','B961','B962')")

	bugs := []*models.Bug{
		newTestBug("B960", "Status count bug 1", "reported", models.BugSeverityHigh),
		newTestBug("B961", "Status count bug 2", "reported", models.BugSeverityMedium),
		newTestBug("B962", "Status count bug 3", "triaged", models.BugSeverityLow),
	}
	for _, b := range bugs {
		if err := repo.Create(ctx, b); err != nil {
			t.Fatalf("Create() error = %v", err)
		}
	}
	defer func() {
		for _, b := range bugs {
			_, _ = database.ExecContext(ctx, "DELETE FROM bugs WHERE id = ?", b.ID)
		}
	}()

	counts, err := repo.CountByStatus(ctx)
	if err != nil {
		t.Fatalf("CountByStatus() error = %v", err)
	}

	if counts["reported"] < 2 {
		t.Errorf("CountByStatus()['reported'] = %d, want at least 2", counts["reported"])
	}
	if counts["triaged"] < 1 {
		t.Errorf("CountByStatus()['triaged'] = %d, want at least 1", counts["triaged"])
	}
}

func TestBugRepository_CountBySeverity(t *testing.T) {
	ctx := context.Background()
	database := test.GetTestDB()
	db := dbconn.NewDB(database)
	repo := NewBugRepository(db)

	_, _ = database.ExecContext(ctx, "DELETE FROM bugs WHERE key IN ('B970','B971','B972')")

	bugs := []*models.Bug{
		newTestBug("B970", "Severity count bug 1", "reported", models.BugSeverityCritical),
		newTestBug("B971", "Severity count bug 2", "reported", models.BugSeverityCritical),
		newTestBug("B972", "Severity count bug 3", "reported", models.BugSeverityLow),
	}
	for _, b := range bugs {
		if err := repo.Create(ctx, b); err != nil {
			t.Fatalf("Create() error = %v", err)
		}
	}
	defer func() {
		for _, b := range bugs {
			_, _ = database.ExecContext(ctx, "DELETE FROM bugs WHERE id = ?", b.ID)
		}
	}()

	counts, err := repo.CountBySeverity(ctx)
	if err != nil {
		t.Fatalf("CountBySeverity() error = %v", err)
	}

	if counts["critical"] < 2 {
		t.Errorf("CountBySeverity()['critical'] = %d, want at least 2", counts["critical"])
	}
	if counts["low"] < 1 {
		t.Errorf("CountBySeverity()['low'] = %d, want at least 1", counts["low"])
	}
}

func TestBugRepository_NullableFields(t *testing.T) {
	ctx := context.Background()
	repo, cleanup := bugTestSetup(t)
	defer cleanup()

	description := "Detailed description of the bug"
	linkedType := "feature"
	linkedKey := "E07-F01"

	bug := &models.Bug{BaseEntity: models.BaseEntity{Key: "B980",
		Title:       "Bug with nullable fields",
		Description: &description}, Status: models.BugStatus("reported"),
		Severity:         models.BugSeverityHigh,
		LinkedEntityType: &linkedType,
		LinkedEntityKey:  &linkedKey,
	}

	if err := repo.Create(ctx, bug); err != nil {
		t.Fatalf("Create() with nullable fields error = %v", err)
	}

	retrieved, err := repo.GetByKey(ctx, "B980")
	if err != nil {
		t.Fatalf("GetByKey() error = %v", err)
	}

	if retrieved.Description == nil || *retrieved.Description != description {
		t.Errorf("Description = %v, want %q", retrieved.Description, description)
	}
	if retrieved.LinkedEntityType == nil || *retrieved.LinkedEntityType != linkedType {
		t.Errorf("LinkedEntityType = %v, want %q", retrieved.LinkedEntityType, linkedType)
	}
	if retrieved.LinkedEntityKey == nil || *retrieved.LinkedEntityKey != linkedKey {
		t.Errorf("LinkedEntityKey = %v, want %q", retrieved.LinkedEntityKey, linkedKey)
	}
}

func ptrIntBug(n int) *int { return &n }

// TestBugRepository_SizeRoundTrip verifies that Size persists through Create,
// GetByKey, and Update without information loss (TC-F010-D).
func TestBugRepository_SizeRoundTrip(t *testing.T) {
	ctx := context.Background()
	repo, cleanup := bugTestSetup(t)
	defer cleanup()

	database := test.GetTestDB()
	bugKey := "B999"

	_, _ = database.ExecContext(ctx, "DELETE FROM bugs WHERE key = ?", bugKey)

	bug := &models.Bug{
		BaseEntity: models.BaseEntity{
			Key:   bugKey,
			Title: "Size Round Trip Bug",
			Size:  ptrIntBug(5),
		},
		Status:   models.BugStatus("reported"),
		Severity: models.BugSeverityMedium,
	}
	err := repo.Create(ctx, bug)
	if err != nil {
		t.Fatalf("Create() error = %v", err)
	}
	defer func() {
		_, _ = database.ExecContext(ctx, "DELETE FROM bugs WHERE id = ?", bug.ID)
	}()

	got := assertBugSize(t, ctx, repo, bugKey, "after Create", ptrIntBug(5))
	got.Size = ptrIntBug(1)
	if err = repo.Update(ctx, got); err != nil {
		t.Fatalf("Update() error = %v", err)
	}
	got2 := assertBugSize(t, ctx, repo, bugKey, "after update", ptrIntBug(1))
	got2.Size = nil
	if err = repo.Update(ctx, got2); err != nil {
		t.Fatalf("Update() to nil error = %v", err)
	}
	assertBugSize(t, ctx, repo, bugKey, "after nil update", nil)
}
