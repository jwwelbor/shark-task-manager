package feature

import (
	"context"
	"database/sql"
	"fmt"
	"testing"
	"time"

	"github.com/jwwelbor/shark-task-manager/internal/models"
	"github.com/jwwelbor/shark-task-manager/internal/repository/dbconn"
	"github.com/jwwelbor/shark-task-manager/internal/repository/epic"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// ptrIntFeature returns a pointer to n; helper for size round-trip tests.
func ptrIntFeature(n int) *int { return &n }

type dualKeyLookupCase struct {
	name        string
	queryKey    string
	shouldFind  bool
	description string
}

func createTestEpicWithCleanup(
	t *testing.T,
	ctx context.Context,
	database *sql.DB,
	epicRepo *epic.EpicRepository,
	key, title string,
	priority models.Priority,
	businessValue *models.Priority,
) *models.Epic {
	t.Helper()
	testEpic := &models.Epic{
		BaseEntity:    models.BaseEntity{Key: key, Title: title},
		Status:        models.EpicStatusActive,
		Priority:      priority,
		BusinessValue: businessValue,
	}
	require.NoError(t, epicRepo.Create(ctx, testEpic), "Failed to create test epic")
	t.Cleanup(func() {
		_, _ = database.ExecContext(ctx, "DELETE FROM epics WHERE id = ?", testEpic.ID)
	})
	return testEpic
}

func createTestFeatureWithCleanup(
	t *testing.T,
	ctx context.Context,
	database *sql.DB,
	repo *FeatureRepository,
	key, title string,
	epicID int64,
	status models.FeatureStatus,
	order *int,
) *models.Feature {
	t.Helper()
	feat := &models.Feature{
		BaseEntity:     models.BaseEntity{Key: key, Title: title},
		EpicID:         epicID,
		Status:         status,
		ExecutionOrder: order,
	}
	require.NoError(t, repo.Create(ctx, feat))
	t.Cleanup(func() {
		_, _ = database.ExecContext(ctx, "DELETE FROM features WHERE id = ?", feat.ID)
	})
	return feat
}

func taskKeySuffixCases() []struct {
	name        string
	key         string
	wantFeature string
} {
	return []struct {
		name        string
		key         string
		wantFeature string
	}{
		{name: "task key format E88-F01-001 returns parent feature", key: "E88-F01-001", wantFeature: "E88-F01"},
		{name: "task key format E88-F01-015 returns parent feature", key: "E88-F01-015", wantFeature: "E88-F01"},
		{name: "task key format E88-F01-999 returns parent feature", key: "E88-F01-999", wantFeature: "E88-F01"},
		{name: "case insensitive task key format e88-f01-001", key: "e88-f01-001", wantFeature: "E88-F01"},
	}
}

func slugSpecialCharCases() []struct {
	title        string
	expectedSlug string
} {
	return []struct {
		title        string
		expectedSlug string
	}{
		{title: "Fix Bug: API Endpoint (v2.1)", expectedSlug: "fix-bug-api-endpoint-v2-1"},
		{title: "Upgrade PostgreSQL -> MongoDB", expectedSlug: "upgrade-postgresql-mongodb"},
		{title: "Add Support for UTF-8 & Unicode", expectedSlug: "add-support-for-utf-8-unicode"},
	}
}

func dualKeyLookupCases() []dualKeyLookupCase {
	return []dualKeyLookupCase{
		{name: "Full key lookup", queryKey: "E97-F15", shouldFind: true, description: "Standard full key (E97-F15) should work"},
		{name: "Numeric key only", queryKey: "F15", shouldFind: true, description: "Numeric key (F15) should work"},
		{name: "Lowercase numeric key", queryKey: "f15", shouldFind: true, description: "Lowercase numeric key (f15) should work"},
		{name: "Slugged key with dash", queryKey: "F15-user-authentication-feature", shouldFind: true, description: "Slugged key (F15-user-authentication-feature) should work"},
		{name: "Lowercase slugged key", queryKey: "f15-user-authentication-feature", shouldFind: true, description: "Lowercase slugged key (f15-user-authentication-feature) should work"},
		{name: "Full key with slug", queryKey: "E97-F15-user-authentication-feature", shouldFind: true, description: "Full key with slug (E97-F15-user-authentication-feature) should work"},
		{name: "Invalid key", queryKey: "F88", shouldFind: false, description: "Non-existent key (F88) should not find anything"},
		{name: "Invalid key with different number", queryKey: "F25", shouldFind: false, description: "Non-existent key (F25) should not find anything"},
		{name: "Wrong slug", queryKey: "F15-wrong-slug", shouldFind: false, description: "Wrong slug (F15-wrong-slug) should not find anything"},
	}
}

func assertDualKeyLookup(t *testing.T, ctx context.Context, repo *FeatureRepository, tc dualKeyLookupCase) {
	t.Helper()
	result, err := repo.GetByKey(ctx, tc.queryKey)
	if tc.shouldFind {
		require.NoError(t, err, "GetByKey(%s) should succeed: %s", tc.queryKey, tc.description)
		require.NotNil(t, result, "GetByKey(%s) should return feature: %s", tc.queryKey, tc.description)
		assert.Equal(t, "E97-F15", result.Key, "Should return correct feature")
		assert.Equal(t, "User Authentication Feature", result.Title)
		return
	}
	if err == nil && result != nil {
		t.Logf("DEBUG: Unexpected result for %s: key=%s, title=%s", tc.queryKey, result.Key, result.Title)
	}
	require.Error(t, err, "GetByKey(%s) should fail: %s", tc.queryKey, tc.description)
	assert.Nil(t, result, "GetByKey(%s) should not return feature: %s", tc.queryKey, tc.description)
}

func seedOrderedFeatures(
	t *testing.T,
	ctx context.Context,
	database *sql.DB,
	repo *FeatureRepository,
	epicID int64,
	keyPrefix string,
	titles ...string,
) []*models.Feature {
	t.Helper()
	out := make([]*models.Feature, 0, len(titles))
	for i, title := range titles {
		order := i + 1
		feat := createTestFeatureWithCleanup(t, ctx, database, repo,
			fmt.Sprintf("%s-F%02d", keyPrefix, order), title, epicID, models.FeatureStatusDraft, &order)
		out = append(out, feat)
	}
	return out
}

func assertFeatureStatusTxCase(
	t *testing.T,
	ctx context.Context,
	database *sql.DB,
	repo *FeatureRepository,
	epicID int64,
	key, title string,
	commit bool,
	want models.FeatureStatus,
) {
	t.Helper()
	feat := createTestFeatureWithCleanup(t, ctx, database, repo, key, title, epicID, models.FeatureStatusDraft, nil)

	tx, err := database.BeginTx(ctx, nil)
	require.NoError(t, err)
	require.NoError(t, repo.UpdateStatusTx(ctx, tx, feat.ID, "active", nil, nil))
	if commit {
		require.NoError(t, tx.Commit())
	} else {
		require.NoError(t, tx.Rollback())
	}

	got, err := repo.GetByID(ctx, feat.ID)
	require.NoError(t, err)
	assert.Equal(t, want, got.Status)
}

func assertFeatureSize(t *testing.T, ctx context.Context, repo *FeatureRepository, featureKey string, want *int, label string) *models.Feature {
	t.Helper()
	got, err := repo.GetByKey(ctx, featureKey)
	require.NoError(t, err, "GetByKey() %s failed", label)
	if want == nil {
		assert.Nil(t, got.Size, "expected Size=nil %s", label)
		return got
	}
	if got.Size == nil {
		t.Fatalf("expected Size to be non-nil %s", label)
	}
	assert.Equal(t, *want, *got.Size, "expected Size=%d %s", *want, label)
	return got
}

// seedFeaturesWithTimestamps creates n features under epicID with created_at staggered
// by 1 second each (oldest first). Uses direct SQL INSERT to bypass key-format validation
// and allow arbitrary timestamps. Returns feature IDs for deferred cleanup.
func seedFeaturesWithTimestamps(t *testing.T, _ *FeatureRepository, db *dbconn.DB, epicID int64, n int) []int64 {
	t.Helper()
	ctx := context.Background()
	baseTime := time.Now().UTC().Add(-time.Duration(n) * time.Second)
	ids := make([]int64, 0, n)
	for i := 0; i < n; i++ {
		key := fmt.Sprintf("E90-F%02d", i+1)
		ts := baseTime.Add(time.Duration(i) * time.Second)
		result, err := db.ExecContext(ctx,
			`INSERT OR IGNORE INTO features (epic_id, key, title, status, created_at, updated_at)
			 VALUES (?, ?, ?, 'draft', ?, CURRENT_TIMESTAMP)`,
			epicID, key, fmt.Sprintf("Recent Feature %d", i+1), ts.Format("2006-01-02T15:04:05Z"),
		)
		require.NoError(t, err, "seedFeaturesWithTimestamps: INSERT failed for key %s", key)
		id, err := result.LastInsertId()
		require.NoError(t, err)
		ids = append(ids, id)
	}
	return ids
}

func seedFeatureCascadeFixture(
	t *testing.T,
	ctx context.Context,
	database *sql.DB,
	repo *FeatureRepository,
	epicRepo *epic.EpicRepository,
) *models.Feature {
	t.Helper()
	cleanupTasks := func() {
		_, _ = database.ExecContext(ctx, "DELETE FROM entity_history WHERE entity_type = 'task' AND entity_id IN (SELECT id FROM tasks WHERE key LIKE 'T-E86-F01-%')")
		_, _ = database.ExecContext(ctx, "DELETE FROM task_history WHERE task_id IN (SELECT id FROM tasks WHERE key LIKE 'T-E86-F01-%')")
		_, _ = database.ExecContext(ctx, "DELETE FROM tasks WHERE key LIKE 'T-E86-F01-%'")
	}
	cleanupTasks()
	_, _ = database.ExecContext(ctx, "DELETE FROM features WHERE key = 'E86-F01'")
	_, _ = database.ExecContext(ctx, "DELETE FROM epics WHERE key = 'E86'")

	testEpic := createTestEpicWithCleanup(t, ctx, database, epicRepo, "E86", "Cascade History Epic", models.PriorityMedium, nil)
	feat := createTestFeatureWithCleanup(t, ctx, database, repo, "E86-F01", "Cascade History Feature", testEpic.ID, models.FeatureStatusActive, nil)

	_, err := database.ExecContext(ctx, `
		INSERT INTO tasks (feature_id, key, title, status, priority, created_at, updated_at)
		VALUES
			(?, 'T-E86-F01-001', 'Open task', 'in_progress', 5, CURRENT_TIMESTAMP, CURRENT_TIMESTAMP),
			(?, 'T-E86-F01-002', 'Already done task', 'completed', 5, CURRENT_TIMESTAMP, CURRENT_TIMESTAMP)
	`, feat.ID, feat.ID)
	require.NoError(t, err)
	t.Cleanup(cleanupTasks)
	return feat
}

func assertFeatureCascadeHistory(t *testing.T, ctx context.Context, database *sql.DB) {
	t.Helper()
	var historyCount, legacyCount int
	var changedAt string
	err := database.QueryRowContext(ctx, `SELECT COUNT(*), COALESCE(MAX(CAST(eh.changed_at AS TEXT)), '') FROM entity_history eh JOIN tasks t ON t.id = eh.entity_id WHERE eh.entity_type = 'task' AND t.key = 'T-E86-F01-001' AND eh.from_status = 'in_progress' AND eh.to_status = 'completed' AND eh.changed_by = 'shark-cli' AND eh.notes = 'Force-completed via feature cascade' AND eh.forced = 1`).Scan(&historyCount, &changedAt)
	require.NoError(t, err)
	assert.Equal(t, 1, historyCount)
	_, parseErr := time.Parse(dbconn.TimeFormat, changedAt)
	assert.NoError(t, parseErr, "changed_at %q must match dbconn.TimeFormat", changedAt)
	require.NoError(t, database.QueryRowContext(ctx, `SELECT COUNT(*) FROM task_history th JOIN tasks t ON t.id = th.task_id WHERE t.key LIKE 'T-E86-F01-%'`).Scan(&legacyCount))
	assert.Zero(t, legacyCount)

	var unchangedHistoryCount int
	err = database.QueryRowContext(ctx, `SELECT COUNT(*) FROM entity_history eh JOIN tasks t ON t.id = eh.entity_id WHERE eh.entity_type = 'task' AND t.key = 'T-E86-F01-002' AND eh.to_status = 'completed'`).Scan(&unchangedHistoryCount)
	require.NoError(t, err)
	assert.Equal(t, 0, unchangedHistoryCount, "unchanged completed tasks should not receive duplicate history")

	var completedAt sql.NullTime
	err = database.QueryRowContext(ctx, `SELECT completed_at FROM tasks WHERE key = 'T-E86-F01-001'`).Scan(&completedAt)
	require.NoError(t, err)
	require.True(t, completedAt.Valid)
}
