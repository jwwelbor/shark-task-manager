package bug

import (
	"context"
	"testing"

	"github.com/jwwelbor/shark-task-manager/internal/models"
)

func assertBugListAll(t *testing.T, ctx context.Context, repo *BugRepository) {
	t.Helper()
	t.Run("list all (no filter)", func(t *testing.T) {
		results, err := repo.List(ctx, nil)
		if err != nil {
			t.Fatalf("List(nil) error = %v", err)
		}
		if len(results) < 3 {
			t.Errorf("List() returned %d bugs, want at least 3", len(results))
		}
	})
}

func assertBugListByStatus(t *testing.T, ctx context.Context, repo *BugRepository) {
	t.Helper()
	t.Run("filter by status reported", func(t *testing.T) {
		status := models.BugStatus("reported")
		results, err := repo.List(ctx, &BugListFilters{Status: &status})
		if err != nil {
			t.Fatalf("List(status=reported) error = %v", err)
		}
		for _, b := range results {
			if b.Status != "reported" {
				t.Errorf("List(status=reported) returned bug with status %q", b.Status)
			}
		}
		if len(results) < 2 {
			t.Errorf("List(status=reported) returned %d bugs, want at least 2", len(results))
		}
	})
}

func assertBugListBySeverity(t *testing.T, ctx context.Context, repo *BugRepository) {
	t.Helper()
	t.Run("filter by severity critical", func(t *testing.T) {
		severity := models.BugSeverityCritical
		results, err := repo.List(ctx, &BugListFilters{Severity: &severity})
		if err != nil {
			t.Fatalf("List(severity=critical) error = %v", err)
		}
		for _, b := range results {
			if b.Severity != models.BugSeverityCritical {
				t.Errorf("List(severity=critical) returned bug with severity %q", b.Severity)
			}
		}
		if len(results) < 1 {
			t.Errorf("List(severity=critical) returned 0 bugs, want at least 1")
		}
	})
}

func assertBugListByStatusAndSeverity(t *testing.T, ctx context.Context, repo *BugRepository) {
	t.Helper()
	t.Run("filter by status and severity", func(t *testing.T) {
		status := models.BugStatus("reported")
		severity := models.BugSeverityCritical
		results, err := repo.List(ctx, &BugListFilters{Status: &status, Severity: &severity})
		if err != nil {
			t.Fatalf("List(status=reported,severity=critical) error = %v", err)
		}
		for _, b := range results {
			if b.Status != "reported" || b.Severity != models.BugSeverityCritical {
				t.Errorf("List() returned bug with unexpected status=%q severity=%q", b.Status, b.Severity)
			}
		}
	})
}

func assertBugListEmptyFilter(t *testing.T, ctx context.Context, repo *BugRepository) {
	t.Helper()
	t.Run("empty filter object", func(t *testing.T) {
		results, err := repo.List(ctx, &BugListFilters{})
		if err != nil {
			t.Fatalf("List(&BugListFilters{}) error = %v", err)
		}
		if len(results) < 3 {
			t.Errorf("List(&BugListFilters{}) returned %d bugs, want at least 3", len(results))
		}
	})
}

func assertDefaultTerminalFiltering(t *testing.T, ctx context.Context, repo *BugRepository) {
	t.Helper()
	t.Run("default terminal statuses exclude resolved and wont_fix", func(t *testing.T) {
		results, err := repo.List(ctx, &BugListFilters{IncludeTerminal: false})
		if err != nil {
			t.Fatalf("List() error = %v", err)
		}
		found980, found983 := false, false
		for _, b := range results {
			if b.Key == "B981" || b.Key == "B982" {
				t.Errorf("List(IncludeTerminal=false) returned terminal bug %s with status %s", b.Key, b.Status)
			}
			found980 = found980 || b.Key == "B980"
			found983 = found983 || b.Key == "B983"
		}
		if !found980 {
			t.Error("List(IncludeTerminal=false) should include B980 (reported)")
		}
		if !found983 {
			t.Error("List(IncludeTerminal=false) with default terminals should include B983 (closed is not a default terminal)")
		}
	})
}

func assertCustomTerminalFiltering(t *testing.T, ctx context.Context, repo *BugRepository) {
	t.Helper()
	t.Run("custom terminal statuses exclude closed but not resolved", func(t *testing.T) {
		results, err := repo.List(ctx, &BugListFilters{
			IncludeTerminal:  false,
			TerminalStatuses: []string{"closed"},
		})
		if err != nil {
			t.Fatalf("List() error = %v", err)
		}
		foundResolved := false
		for _, b := range results {
			if b.Key == "B983" {
				t.Errorf("List(TerminalStatuses=['closed']) returned terminal bug %s with status %s", b.Key, b.Status)
			}
			foundResolved = foundResolved || b.Key == "B981"
		}
		if !foundResolved {
			t.Error("List(TerminalStatuses=['closed']) should include B981 (resolved) because it is not in the custom terminal set")
		}
	})
}

func assertIncludeTerminalAll(t *testing.T, ctx context.Context, repo *BugRepository) {
	t.Helper()
	t.Run("IncludeTerminal=true returns all bugs regardless of TerminalStatuses", func(t *testing.T) {
		results, err := repo.List(ctx, &BugListFilters{
			IncludeTerminal:  true,
			TerminalStatuses: []string{"resolved", "wont_fix", "closed"},
		})
		if err != nil {
			t.Fatalf("List() error = %v", err)
		}
		keys := make(map[string]bool)
		for _, b := range results {
			keys[b.Key] = true
		}
		for _, k := range []string{"B980", "B981", "B982", "B983"} {
			if !keys[k] {
				t.Errorf("List(IncludeTerminal=true) should include bug %s", k)
			}
		}
	})
}

func assertBugSize(t *testing.T, ctx context.Context, repo *BugRepository, key, phase string, want *int) *models.Bug {
	t.Helper()
	got, err := repo.GetByKey(ctx, key)
	if err != nil {
		t.Fatalf("GetByKey() %s error = %v", phase, err)
	}
	if want == nil {
		if got.Size != nil {
			t.Errorf("expected Size=nil %s, got %v", phase, *got.Size)
		}
		return got
	}
	if got.Size == nil {
		t.Fatalf("expected Size to be non-nil %s", phase)
	}
	if *got.Size != *want {
		t.Errorf("expected Size=%d %s, got %d", *want, phase, *got.Size)
	}
	return got
}
