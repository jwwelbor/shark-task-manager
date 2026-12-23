package feature

import (
	"context"
	"fmt"
	"testing"

	"github.com/jwwelbor/shark-task-manager/internal/models"
	"github.com/jwwelbor/shark-task-manager/internal/repository/dbconn"
	"github.com/jwwelbor/shark-task-manager/internal/repository/epic"
	"github.com/jwwelbor/shark-task-manager/internal/test"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// TestFeatureRepository_Create_GeneratesAndStoresSlug verifies slug generation during feature creation
func TestFeatureRepository_Create_GeneratesAndStoresSlug(t *testing.T) {
	ctx := context.Background()
	database := test.GetTestDB()
	db := dbconn.NewDB(database)
	repo := NewFeatureRepository(db)
	epicRepo := epic.NewEpicRepository(db)

	// Clean up test data first (use E89 to avoid conflict with E90-E99 range used by progress tests)
	_, _ = database.ExecContext(ctx, "DELETE FROM features WHERE key = 'E89-F01'")
	_, _ = database.ExecContext(ctx, "DELETE FROM epics WHERE key = 'E89'")

	// Create dedicated epic for this test
	testEpic := &models.Epic{BaseEntity: models.BaseEntity{Key: "E89",
		Title: "Test Epic for Feature Slug"}, Status: models.EpicStatusActive,
		Priority: models.PriorityMedium,
	}
	err := epicRepo.Create(ctx, testEpic)
	require.NoError(t, err, "Failed to create test epic")
	defer func() {
		if _, err := database.ExecContext(ctx, "DELETE FROM epics WHERE id = ?", testEpic.ID); err != nil {
			t.Logf("Cleanup error: %v", err)
		}
	}()

	// Create feature
	feature := &models.Feature{BaseEntity: models.BaseEntity{Key: "E89-F01",
		Title: "Implement User Authentication System"}, EpicID: testEpic.ID,

		Status: models.FeatureStatusDraft,
	}

	err = repo.Create(ctx, feature)
	require.NoError(t, err)
	defer func() {
		if _, err := database.ExecContext(ctx, "DELETE FROM features WHERE id = ?", feature.ID); err != nil {
			t.Logf("Cleanup error: %v", err)
		}
	}()

	// Verify slug was generated and stored
	assert.NotNil(t, feature.Slug, "Slug should be generated")
	assert.Equal(t, "implement-user-authentication-system", *feature.Slug)

	// Verify slug is persisted in database
	retrieved, err := repo.GetByKey(ctx, "E89-F01")
	require.NoError(t, err)
	assert.NotNil(t, retrieved.Slug, "Slug should be persisted")
	assert.Equal(t, "implement-user-authentication-system", *retrieved.Slug)
}

// TestFeatureRepository_GetByKey_WithTaskKeySuffix verifies that GetByKey handles task-key-style
// inputs like "E88-F01-015" by returning the parent feature "E88-F01" instead of failing.
// This fixes the bug where `shark feature get E15-F11-015` returned "no rows in result set"
// because "015" was treated as a slug instead of a task number suffix.
func TestFeatureRepository_GetByKey_WithTaskKeySuffix(t *testing.T) {
	ctx := context.Background()
	database := test.NewIsolatedTestDB(t)
	db := dbconn.NewDB(database)
	repo := NewFeatureRepository(db)
	epicRepo := epic.NewEpicRepository(db)

	_, _ = database.ExecContext(ctx, "DELETE FROM features WHERE key = 'E88-F01'")
	_, _ = database.ExecContext(ctx, "DELETE FROM epics WHERE key = 'E88'")

	testEpic := createTestEpicWithCleanup(t, ctx, database, epicRepo, "E88", "Test Epic for Task Key Suffix", models.PriorityMedium, nil)
	createTestFeatureWithCleanup(t, ctx, database, repo, "E88-F01", "My Feature", testEpic.ID, models.FeatureStatusActive, nil)

	for _, tt := range taskKeySuffixCases() {
		t.Run(tt.name, func(t *testing.T) {
			result, err := repo.GetByKey(ctx, tt.key)
			require.NoError(t, err, "GetByKey(%q) should return parent feature, not error", tt.key)
			assert.Equal(t, tt.wantFeature, result.Key)
		})
	}

	for _, input := range []string{"E88-F01-001", "E88-F01-015"} {
		resolved, err := repo.ResolveDocumentUnlinkKey(ctx, input)
		require.NoError(t, err)
		assert.Equal(t, "E88-F01", resolved.Key, "numeric task suffix selects its exact parent feature")
	}
	_, err := repo.ResolveDocumentUnlinkKey(ctx, "E88-F01-")
	assert.Error(t, err, "empty qualified suffix must not broaden to the parent")
	_, err = repo.ResolveDocumentUnlinkKey(ctx, "E88-F0_1")
	assert.Error(t, err, "selector wildcard must not be interpreted as SQL LIKE syntax")

	t.Run("non-numeric suffix is still treated as slug", func(t *testing.T) {
		_, err := repo.GetByKey(ctx, "E88-F01-somefeature")
		assert.Error(t, err, "GetByKey with non-matching slug should return error")
	})
}

// TestFeatureRepository_Create_SlugHandlesSpecialCharacters verifies slug handles special characters
func TestFeatureRepository_Create_SlugHandlesSpecialCharacters(t *testing.T) {
	ctx := context.Background()
	database := test.GetTestDB()
	db := dbconn.NewDB(database)
	repo := NewFeatureRepository(db)
	epicRepo := epic.NewEpicRepository(db)

	_, _ = database.ExecContext(ctx, "DELETE FROM features WHERE key IN ('E98-F10', 'E98-F11', 'E98-F12')")
	_, _ = database.ExecContext(ctx, "DELETE FROM epics WHERE key = 'E98'")

	highPriority := models.PriorityHigh
	testEpic := createTestEpicWithCleanup(t, ctx, database, epicRepo, "E98", "Test Epic for Slug Special Characters", models.PriorityHigh, &highPriority)
	t.Logf("Using epicID: %d", testEpic.ID)

	for i, tc := range slugSpecialCharCases() {
		feat := createTestFeatureWithCleanup(t, ctx, database, repo, fmt.Sprintf("E98-F%02d", 10+i), tc.title, testEpic.ID, models.FeatureStatusDraft, nil)
		assert.NotNil(t, feat.Slug, "Slug should be generated for: %s", tc.title)
		assert.Equal(t, tc.expectedSlug, *feat.Slug, "Slug mismatch for: %s", tc.title)
	}
}

// TestFeatureRepository_GetByKey_NumericAndSluggedKeys verifies dual key lookup support
func TestFeatureRepository_GetByKey_NumericAndSluggedKeys(t *testing.T) {
	ctx := context.Background()
	database := test.GetTestDB()
	db := dbconn.NewDB(database)
	repo := NewFeatureRepository(db)
	epicRepo := epic.NewEpicRepository(db)

	_, _ = database.ExecContext(ctx, "DELETE FROM features WHERE key = 'E97-F15'")
	_, _ = database.ExecContext(ctx, "DELETE FROM epics WHERE key = 'E97'")

	highPriority := models.PriorityHigh
	testEpic := createTestEpicWithCleanup(t, ctx, database, epicRepo, "E97", "Test Epic for Dual Key Lookup", models.PriorityHigh, &highPriority)
	feat := createTestFeatureWithCleanup(t, ctx, database, repo, "E97-F15", "User Authentication Feature", testEpic.ID, models.FeatureStatusDraft, nil)
	require.NotNil(t, feat.Slug)
	assert.Equal(t, "user-authentication-feature", *feat.Slug)

	for _, tc := range dualKeyLookupCases() {
		t.Run(tc.name, func(t *testing.T) {
			assertDualKeyLookup(t, ctx, repo, tc)
		})
	}
}

// TestFeatureRepository_GetByKey_MultipleFeaturesSameEpic verifies numeric key resolves correctly when multiple features exist
func TestFeatureRepository_GetByKey_MultipleFeaturesSameEpic(t *testing.T) {
	ctx := context.Background()
	database := test.GetTestDB()
	db := dbconn.NewDB(database)
	repo := NewFeatureRepository(db)
	epicRepo := epic.NewEpicRepository(db)

	_, _ = database.ExecContext(ctx, "DELETE FROM features WHERE key IN ('E96-F20', 'E96-F21')")
	_, _ = database.ExecContext(ctx, "DELETE FROM epics WHERE key = 'E96'")

	highPriority := models.PriorityHigh
	testEpic := createTestEpicWithCleanup(t, ctx, database, epicRepo, "E96", "Test Epic for Multiple Features", models.PriorityHigh, &highPriority)
	feature1 := createTestFeatureWithCleanup(t, ctx, database, repo, "E96-F20", "First Feature", testEpic.ID, models.FeatureStatusDraft, nil)
	createTestFeatureWithCleanup(t, ctx, database, repo, "E96-F21", "Second Feature", testEpic.ID, models.FeatureStatusDraft, nil)

	result, err := repo.GetByKey(ctx, "F20")
	require.NoError(t, err)
	assert.Equal(t, "E96-F20", result.Key)
	assert.Equal(t, "First Feature", result.Title)

	result, err = repo.GetByKey(ctx, "F21")
	require.NoError(t, err)
	assert.Equal(t, "E96-F21", result.Key)
	assert.Equal(t, "Second Feature", result.Title)

	if feature1.Slug != nil {
		result, err = repo.GetByKey(ctx, "F20-"+*feature1.Slug)
		require.NoError(t, err)
		assert.Equal(t, "E96-F20", result.Key)
	}
}

// TestFeatureRepository_UpdateStatus verifies atomic status updates via UpdateStatus.
func TestFeatureRepository_UpdateStatus(t *testing.T) {
	ctx := context.Background()
	database := test.GetTestDB()
	db := dbconn.NewDB(database)
	repo := NewFeatureRepository(db)
	epicRepo := epic.NewEpicRepository(db)

	_, _ = database.ExecContext(ctx, "DELETE FROM features WHERE key = 'E87-F01'")
	_, _ = database.ExecContext(ctx, "DELETE FROM epics WHERE key = 'E87'")

	testEpic := createTestEpicWithCleanup(t, ctx, database, epicRepo, "E87", "Test Epic for UpdateStatus", models.PriorityMedium, nil)
	feat := createTestFeatureWithCleanup(t, ctx, database, repo, "E87-F01", "Feature for Status Update Test", testEpic.ID, models.FeatureStatusDraft, nil)

	t.Run("successful status update", func(t *testing.T) {
		require.NoError(t, repo.UpdateStatus(ctx, feat.ID, models.FeatureStatusActive))
		updated, err := repo.GetByID(ctx, feat.ID)
		require.NoError(t, err)
		assert.Equal(t, models.FeatureStatusActive, updated.Status)
	})
	t.Run("update to completed status", func(t *testing.T) {
		require.NoError(t, repo.UpdateStatus(ctx, feat.ID, models.FeatureStatusCompleted))
		updated, err := repo.GetByID(ctx, feat.ID)
		require.NoError(t, err)
		assert.Equal(t, models.FeatureStatusCompleted, updated.Status)
	})
	t.Run("non-existent feature returns error", func(t *testing.T) {
		err := repo.UpdateStatus(ctx, 999999, models.FeatureStatusActive)
		require.Error(t, err)
		assert.Contains(t, err.Error(), "feature not found")
	})
}

// TestFeatureRepository_UpdateCustomPath removed - custom_folder_path feature no longer supported

// TestFeatureRepository_UpdateCascadesOrder verifies that updating a feature's execution order
// automatically resequences all other features in the same epic
func TestFeatureRepository_UpdateCascadesOrder(t *testing.T) {
	ctx := context.Background()
	database := test.GetTestDB()
	db := dbconn.NewDB(database)
	featureRepo := NewFeatureRepository(db)
	epicRepo := epic.NewEpicRepository(db)

	_, _ = database.ExecContext(ctx, "DELETE FROM features WHERE key LIKE 'E99-F%'")
	_, _ = database.ExecContext(ctx, "DELETE FROM epics WHERE key = 'E99'")

	highPriority := models.PriorityHigh
	testEpic := createTestEpicWithCleanup(t, ctx, database, epicRepo, "E99", "Test Epic for Feature Order Cascade", models.PriorityHigh, &highPriority)
	created := seedOrderedFeatures(t, ctx, database, featureRepo, testEpic.ID, "E99", "Feature A", "Feature B", "Feature C", "Feature D")

	newOrder := 2
	created[3].ExecutionOrder = &newOrder
	require.NoError(t, featureRepo.Update(ctx, created[3]), "Failed to update feature D's order")

	features, err := featureRepo.ListByEpic(ctx, testEpic.ID)
	require.NoError(t, err, "Failed to list features by epic ID")
	require.Len(t, features, 4, "Should have 4 features")

	featureOrders := make(map[string]int)
	for _, f := range features {
		if f.ExecutionOrder != nil {
			featureOrders[f.Title] = *f.ExecutionOrder
		}
	}
	assert.Equal(t, 1, featureOrders["Feature A"], "Feature A should be at order 1")
	assert.Equal(t, 2, featureOrders["Feature D"], "Feature D should be at order 2 (moved)")
	assert.Equal(t, 3, featureOrders["Feature B"], "Feature B should be at order 3 (shifted)")
	assert.Equal(t, 4, featureOrders["Feature C"], "Feature C should be at order 4 (shifted)")
}

// TestFeatureRepository_UpdateNoResequence_PreservesDuplicateOrders verifies that
// UpdateNoResequence sets the target feature's execution_order without renumbering
// siblings, allowing intentional duplicate-order groups (parallel work) to be
// formed via `shark feature update --parallel`.
func TestFeatureRepository_UpdateNoResequence_PreservesDuplicateOrders(t *testing.T) {
	ctx := context.Background()
	database := test.GetTestDB()
	db := dbconn.NewDB(database)
	featureRepo := NewFeatureRepository(db)
	epicRepo := epic.NewEpicRepository(db)

	// Clean up test data first
	_, _ = database.ExecContext(ctx, "DELETE FROM features WHERE key LIKE 'E96-F%'")
	_, _ = database.ExecContext(ctx, "DELETE FROM epics WHERE key = 'E96'")

	// Create test epic
	highPriority := models.PriorityHigh
	testEpic := &models.Epic{BaseEntity: models.BaseEntity{Key: "E96",
		Title: "Test Epic for Feature No-Resequence"}, Status: models.EpicStatusActive,
		Priority:      models.PriorityHigh,
		BusinessValue: &highPriority,
	}
	require.NoError(t, epicRepo.Create(ctx, testEpic), "Failed to create test epic")
	defer func() { _, _ = database.ExecContext(ctx, "DELETE FROM epics WHERE id = ?", testEpic.ID) }()

	// Seed features at orders 1, 2, 3
	order1, order2, order3 := 1, 2, 3
	featureA := &models.Feature{BaseEntity: models.BaseEntity{Key: "E96-F01", Title: "Feature A"},
		EpicID: testEpic.ID, Status: models.FeatureStatusDraft, ExecutionOrder: &order1}
	featureB := &models.Feature{BaseEntity: models.BaseEntity{Key: "E96-F02", Title: "Feature B"},
		EpicID: testEpic.ID, Status: models.FeatureStatusDraft, ExecutionOrder: &order2}
	featureC := &models.Feature{BaseEntity: models.BaseEntity{Key: "E96-F03", Title: "Feature C"},
		EpicID: testEpic.ID, Status: models.FeatureStatusDraft, ExecutionOrder: &order3}
	require.NoError(t, featureRepo.Create(ctx, featureA))
	defer func() { _, _ = database.ExecContext(ctx, "DELETE FROM features WHERE id = ?", featureA.ID) }()
	require.NoError(t, featureRepo.Create(ctx, featureB))
	defer func() { _, _ = database.ExecContext(ctx, "DELETE FROM features WHERE id = ?", featureB.ID) }()
	require.NoError(t, featureRepo.Create(ctx, featureC))
	defer func() { _, _ = database.ExecContext(ctx, "DELETE FROM features WHERE id = ?", featureC.ID) }()

	// When: move Feature C to order=1 WITHOUT cascade
	newOrder := 1
	featureC.ExecutionOrder = &newOrder
	require.NoError(t, featureRepo.UpdateNoResequence(ctx, featureC), "UpdateNoResequence should succeed")

	// Then: A and C share order=1 (parallel batch); B remains at 2
	features, err := featureRepo.ListByEpic(ctx, testEpic.ID)
	require.NoError(t, err, "Failed to list features by epic ID")
	require.Len(t, features, 3, "Should have 3 features")

	featureOrders := make(map[string]int)
	for _, feature := range features {
		require.NotNil(t, feature.ExecutionOrder, "Feature %s should have an execution order", feature.Title)
		featureOrders[feature.Title] = *feature.ExecutionOrder
	}

	assert.Equal(t, 1, featureOrders["Feature A"], "Feature A should remain at order 1")
	assert.Equal(t, 2, featureOrders["Feature B"], "Feature B should remain at order 2 (no cascade)")
	assert.Equal(t, 1, featureOrders["Feature C"], "Feature C should be at order 1 alongside Feature A")
}

// TestFeatureRepository_UpdateNoResequence_FastPath verifies the TD-008 fast
// path: the --parallel feature update lands the new row state and drains the
// connection pool.
//
// NOTE: db.Stats().InUse==0 holds for both the tx and non-tx paths, so this
// does not prove a transaction was never opened — it is a leak/post-condition
// check. Proving "no BeginTx" would require a driver wrapper (out of scope).
func TestFeatureRepository_UpdateNoResequence_FastPath(t *testing.T) {
	ctx := context.Background()
	database := test.GetTestDB()
	db := dbconn.NewDB(database)
	featureRepo := NewFeatureRepository(db)
	epicRepo := epic.NewEpicRepository(db)

	// Clean up test data first
	_, _ = database.ExecContext(ctx, "DELETE FROM features WHERE key LIKE 'E94-F%'")
	_, _ = database.ExecContext(ctx, "DELETE FROM epics WHERE key = 'E94'")

	highPriority := models.PriorityHigh
	testEpic := &models.Epic{BaseEntity: models.BaseEntity{Key: "E94",
		Title: "Test Epic Feature TD-008 NoTx"}, Status: models.EpicStatusActive,
		Priority:      models.PriorityHigh,
		BusinessValue: &highPriority,
	}
	require.NoError(t, epicRepo.Create(ctx, testEpic))
	defer func() { _, _ = database.ExecContext(ctx, "DELETE FROM epics WHERE id = ?", testEpic.ID) }()

	order1 := 1
	testFeature := &models.Feature{BaseEntity: models.BaseEntity{Key: "E94-F01", Title: "Feature NoTx"},
		EpicID: testEpic.ID, Status: models.FeatureStatusDraft, ExecutionOrder: &order1}
	require.NoError(t, featureRepo.Create(ctx, testFeature))
	defer func() { _, _ = database.ExecContext(ctx, "DELETE FROM features WHERE id = ?", testFeature.ID) }()

	statsBefore := database.Stats()

	// Exercise the fast path.
	newOrder := 7
	testFeature.ExecutionOrder = &newOrder
	require.NoError(t, featureRepo.UpdateNoResequence(ctx, testFeature))

	statsAfter := database.Stats()

	// Post-condition: no connection left in use (true for any clean exit, tx or
	// not — a leak check, not a proof that BEGIN/COMMIT is gone; see the doc).
	assert.Equal(t, 0, statsAfter.InUse, "no connection should be in-use after UpdateNoResequence returns")
	assert.GreaterOrEqual(t, statsAfter.OpenConnections, statsBefore.OpenConnections,
		"OpenConnections should not have decreased")

	got, err := featureRepo.GetByKey(ctx, "E94-F01")
	require.NoError(t, err)
	require.NotNil(t, got.ExecutionOrder)
	assert.Equal(t, 7, *got.ExecutionOrder)
}

// TestFeatureRepository_UpdateStatusTx tests the transactional status update method.
func TestFeatureRepository_UpdateStatusTx(t *testing.T) {
	ctx := context.Background()
	database := test.GetTestDB()
	db := dbconn.NewDB(database)
	repo := NewFeatureRepository(db)
	epicRepo := epic.NewEpicRepository(db)

	_, _ = database.ExecContext(ctx, "DELETE FROM features WHERE key LIKE 'E88-%'")
	_, _ = database.ExecContext(ctx, "DELETE FROM epics WHERE key = 'E88'")
	testEpic := createTestEpicWithCleanup(t, ctx, database, epicRepo, "E88", "Epic for UpdateStatusTx Feature Test", models.PriorityMedium, nil)

	t.Run("commits_status_update", func(t *testing.T) {
		assertFeatureStatusTxCase(t, ctx, database, repo, testEpic.ID, "E88-F01", "Feature UpdateStatusTx Commit", true, models.FeatureStatus("active"))
	})
	t.Run("rollback_restores_original_status", func(t *testing.T) {
		assertFeatureStatusTxCase(t, ctx, database, repo, testEpic.ID, "E88-F02", "Feature UpdateStatusTx Rollback", false, models.FeatureStatusDraft)
	})
	t.Run("not_found_returns_error", func(t *testing.T) {
		tx, err := database.BeginTx(ctx, nil)
		require.NoError(t, err)
		defer func() { _ = tx.Rollback() }()

		err = repo.UpdateStatusTx(ctx, tx, 999999999, "active", nil, nil)
		assert.Error(t, err, "expected error for non-existent feature ID")
	})
}

// TestFeatureRepository_SizeRoundTrip verifies that Size persists through Create,
// GetByKey, and Update without information loss (TC-F010-B).
func TestFeatureRepository_SizeRoundTrip(t *testing.T) {
	ctx := context.Background()
	database := test.GetTestDB()
	db := dbconn.NewDB(database)
	repo := NewFeatureRepository(db)
	epicRepo := epic.NewEpicRepository(db)

	epicKey, featureKey := "E97", "E97-F01"
	_, _ = database.ExecContext(ctx, "DELETE FROM features WHERE key = ?", featureKey)
	_, _ = database.ExecContext(ctx, "DELETE FROM epics WHERE key = ?", epicKey)

	testEpic := createTestEpicWithCleanup(t, ctx, database, epicRepo, epicKey, "Size RT Epic", models.PriorityMedium, nil)
	feat := &models.Feature{
		BaseEntity: models.BaseEntity{Key: featureKey, Title: "Size Round Trip Feature", Size: ptrIntFeature(5)},
		EpicID:     testEpic.ID,
		Status:     models.FeatureStatusDraft,
	}
	require.NoError(t, repo.Create(ctx, feat), "Create() failed")
	defer func() { _, _ = database.ExecContext(ctx, "DELETE FROM features WHERE id = ?", feat.ID) }()

	got := assertFeatureSize(t, ctx, repo, featureKey, ptrIntFeature(5), "after Create")

	got.Size = ptrIntFeature(1)
	require.NoError(t, repo.Update(ctx, got), "Update() failed")
	got2 := assertFeatureSize(t, ctx, repo, featureKey, ptrIntFeature(1), "after Update to 1")

	got2.Size = nil
	require.NoError(t, repo.Update(ctx, got2), "Update() to nil failed")
	assertFeatureSize(t, ctx, repo, featureKey, nil, "after nil update")
}

// --- GetRecent tests (T-E07-F17-002) ---

// TestFeatureRepository_GetRecent_OrdersByCreatedAtDesc seeds 5 features with distinct timestamps
// and asserts that GetRecent returns them in created_at DESC order.
func TestFeatureRepository_GetRecent_OrdersByCreatedAtDesc(t *testing.T) {
	ctx := context.Background()
	database := test.GetTestDB()
	db := dbconn.NewDB(database)
	repo := NewFeatureRepository(db)
	epicRepo := epic.NewEpicRepository(db)

	// Pre-cleanup
	_, _ = database.ExecContext(ctx, "DELETE FROM features WHERE key LIKE 'E90-F%'")
	_, _ = database.ExecContext(ctx, "DELETE FROM epics WHERE key = 'E90'")

	testEpic := &models.Epic{BaseEntity: models.BaseEntity{Key: "E90", Title: "Recent Test Epic"}, Status: models.EpicStatusActive, Priority: models.PriorityMedium}
	require.NoError(t, epicRepo.Create(ctx, testEpic))
	defer func() { _, _ = database.ExecContext(ctx, "DELETE FROM epics WHERE id = ?", testEpic.ID) }()

	ids := seedFeaturesWithTimestamps(t, repo, db, testEpic.ID, 5)
	defer func() {
		for _, id := range ids {
			_, _ = database.ExecContext(ctx, "DELETE FROM features WHERE id = ?", id)
		}
	}()

	features, err := repo.GetRecent(ctx, 5)
	require.NoError(t, err)
	require.Len(t, features, 5)

	for i := 1; i < len(features); i++ {
		assert.True(t, !features[i-1].CreatedAt.Before(features[i].CreatedAt),
			"expected features[%d].CreatedAt >= features[%d].CreatedAt", i-1, i)
	}
}

func TestFeatureRepository_CascadeStatusToTasks_WritesHistoryAndCompletedAt(t *testing.T) {
	ctx := context.Background()
	database := test.GetTestDB()
	db := dbconn.NewDB(database)
	repo := NewFeatureRepository(db)
	epicRepo := epic.NewEpicRepository(db)

	feat := seedFeatureCascadeFixture(t, ctx, database, repo, epicRepo)
	require.NoError(t, repo.CascadeStatusToTasks(ctx, feat.ID, models.TaskStatus("completed")))
	assertFeatureCascadeHistory(t, ctx, database)
}

// TestFeatureRepository_GetRecent_LimitRespected seeds 10 features and asserts GetRecent(ctx, 3)
// returns exactly 3 rows.
func TestFeatureRepository_GetRecent_LimitRespected(t *testing.T) {
	ctx := context.Background()
	database := test.GetTestDB()
	db := dbconn.NewDB(database)
	repo := NewFeatureRepository(db)
	epicRepo := epic.NewEpicRepository(db)

	// Pre-cleanup
	_, _ = database.ExecContext(ctx, "DELETE FROM features WHERE key LIKE 'E90-F%'")
	_, _ = database.ExecContext(ctx, "DELETE FROM epics WHERE key = 'E90'")

	testEpic := &models.Epic{BaseEntity: models.BaseEntity{Key: "E90", Title: "Recent Test Epic"}, Status: models.EpicStatusActive, Priority: models.PriorityMedium}
	require.NoError(t, epicRepo.Create(ctx, testEpic))
	defer func() { _, _ = database.ExecContext(ctx, "DELETE FROM epics WHERE id = ?", testEpic.ID) }()

	ids := seedFeaturesWithTimestamps(t, repo, db, testEpic.ID, 10)
	defer func() {
		for _, id := range ids {
			_, _ = database.ExecContext(ctx, "DELETE FROM features WHERE id = ?", id)
		}
	}()

	features, err := repo.GetRecent(ctx, 3)
	require.NoError(t, err)
	assert.Len(t, features, 3, "GetRecent(3) must return exactly 3 rows")
}

// TestFeatureRepository_GetRecent_EmptyTable asserts that GetRecent returns a non-nil
// empty slice (not nil) when no features matching our prefix exist.
func TestFeatureRepository_GetRecent_EmptyTable(t *testing.T) {
	ctx := context.Background()
	database := test.GetTestDB()
	db := dbconn.NewDB(database)
	repo := NewFeatureRepository(db)

	// Clean up our test prefix to minimize interference
	_, _ = database.ExecContext(ctx, "DELETE FROM features WHERE key LIKE 'E90-F%'")

	features, err := repo.GetRecent(ctx, 1)
	require.NoError(t, err)
	assert.NotNil(t, features, "GetRecent must return a non-nil slice")
}

// TestFeatureRepository_GetRecent_LimitExceedsRowCount seeds 2 features and asserts that
// GetRecent(ctx, 100) returns exactly 2 (all rows, not an error).
func TestFeatureRepository_GetRecent_LimitExceedsRowCount(t *testing.T) {
	ctx := context.Background()
	database := test.GetTestDB()
	db := dbconn.NewDB(database)
	repo := NewFeatureRepository(db)
	epicRepo := epic.NewEpicRepository(db)

	// Pre-cleanup
	_, _ = database.ExecContext(ctx, "DELETE FROM features WHERE key LIKE 'E90-F%'")
	_, _ = database.ExecContext(ctx, "DELETE FROM epics WHERE key = 'E90'")

	testEpic := &models.Epic{BaseEntity: models.BaseEntity{Key: "E90", Title: "Recent Test Epic"}, Status: models.EpicStatusActive, Priority: models.PriorityMedium}
	require.NoError(t, epicRepo.Create(ctx, testEpic))
	defer func() { _, _ = database.ExecContext(ctx, "DELETE FROM epics WHERE id = ?", testEpic.ID) }()

	ids := seedFeaturesWithTimestamps(t, repo, db, testEpic.ID, 2)
	defer func() {
		for _, id := range ids {
			_, _ = database.ExecContext(ctx, "DELETE FROM features WHERE id = ?", id)
		}
	}()

	features, err := repo.GetRecent(ctx, 100)
	require.NoError(t, err)
	// At least 2 rows must be returned; there may be more from the test DB.
	assert.GreaterOrEqual(t, len(features), 2, "GetRecent(100) must return all available rows when limit > row count")
}
