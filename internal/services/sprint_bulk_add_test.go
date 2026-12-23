package services

import (
	"context"
	"database/sql"
	"errors"
	"testing"
	"time"

	"github.com/jwwelbor/shark-task-manager/internal/db"
	"github.com/jwwelbor/shark-task-manager/internal/models"
	"github.com/jwwelbor/shark-task-manager/internal/repository"
	"github.com/jwwelbor/shark-task-manager/internal/repository/sprint"
	"github.com/jwwelbor/shark-task-manager/internal/workflow"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestBulkAddToSprint_WhitespaceFeatureKeyMatchesNothing(t *testing.T) {
	ctx := context.Background()
	candidates := []sprint.BacklogItem{
		{EntityType: "task", EntityID: 1, Key: "T-E07-F34-001", Status: "todo"},
		{EntityType: "task", EntityID: 2, Key: "T-E08-F01-001", Status: "todo"},
		{EntityType: "task", EntityID: 3, Key: "T-E07-F34-002", Status: "completed"},
	}

	cases := []struct {
		name            string
		featureKey      string
		wantBulkCalls   int
		wantAddedTasks  int
		wantSkippedTask int
	}{
		{"single_space", " ", 0, 0, 3},
		{"single_tab", "\t", 0, 0, 3},
		{"trimmed_match", " e07-f34 ", 1, 1, 2},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			bulkCalls := 0
			repo := &MockSprintRepository{
				GetByKeyFunc: func(context.Context, string) (*models.Sprint, error) {
					return &models.Sprint{ID: 1, Key: "S001", Status: "planning"}, nil
				},
			}
			assignRepo := &MockSprintAssignmentQueryRepository{
				ListUnassignedBacklogFunc: func(context.Context, []string, ...string) ([]sprint.BacklogItem, error) {
					return candidates, nil
				},
				BulkAssignFunc: func(_ context.Context, _ int64, items []models.SprintAssignment) (int, error) {
					bulkCalls++
					return len(items), nil
				},
			}
			svc := NewSprintService(repo, workflow.NewService(""), assignRepo, nil, nil)
			res, err := svc.BulkAddToSprint(ctx, BulkAddInput{SprintKey: "S001", FeatureKey: tc.featureKey})
			require.NoError(t, err)
			assert.Equal(t, tc.wantBulkCalls, bulkCalls)
			assert.Equal(t, tc.wantAddedTasks, res.AddedByType["task"])
			assert.Equal(t, tc.wantSkippedTask, res.SkippedByType["task"])
		})
	}
}

func TestCloseSprintWithCarryover_EchoesCallerSprintKey(t *testing.T) {
	ctx := context.Background()
	sqlDB, err := db.InitDB(":memory:")
	require.NoError(t, err)
	repoDB := repository.NewDB(sqlDB)
	t.Cleanup(func() { _ = repoDB.Close() })

	repo := &MockSprintRepository{
		GetByKeyFunc: func(context.Context, string) (*models.Sprint, error) {
			return &models.Sprint{ID: 24, Key: "S024", Status: "active"}, nil
		},
		GetLatestGoalReviewTxFunc: func(context.Context, *sql.Tx, int64) (*models.SprintGoalReview, error) {
			return nil, errors.New("not found")
		},
	}
	svc := NewSprintService(repo, workflow.NewService(""), nil, nil, nil, repoDB)
	_, err = svc.CloseSprintWithCarryover(ctx, "s024", CarryoverBacklog)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "cannot close sprint s024:")
	assert.NotContains(t, err.Error(), "S024")
}

func TestResolveReorderPosition_Table(t *testing.T) {
	p := func(v int) *int { return &v }
	ordered := []*models.SprintAssignment{
		{ID: 1, SprintOrder: p(1)},
		{ID: 2, SprintOrder: p(2)},
		{ID: 3, SprintOrder: p(3)},
	}
	cases := []struct {
		name    string
		target  ReorderTarget
		wantPos int
		wantErr bool
	}{
		{"top", ReorderTarget{Top: true}, 1, false},
		{"bottom", ReorderTarget{Bottom: true}, 3, false},
		{"pos_first", ReorderTarget{Position: p(1)}, 1, false},
		{"pos_middle", ReorderTarget{Position: p(2)}, 2, false},
		{"pos_max", ReorderTarget{Position: p(3)}, 3, false},
		{"pos_zero", ReorderTarget{Position: p(0)}, 0, true},
		{"pos_too_large", ReorderTarget{Position: p(4)}, 0, true},
		{"empty_target", ReorderTarget{}, 0, true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, err := resolveReorderPosition(ordered, 2, tc.target)
			if tc.wantErr {
				require.Error(t, err)
				return
			}
			require.NoError(t, err)
			assert.Equal(t, tc.wantPos, got)
		})
	}
}

func TestCompareBacklogItemViews_FourTiers(t *testing.T) {
	p := func(v int) *int { return &v }
	t0 := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	t1 := t0.Add(time.Hour)
	cases := []struct {
		name string
		a, b *BacklogItemView
		want bool
	}{
		{"sprint_order_asc", &BacklogItemView{SprintOrder: p(1)}, &BacklogItemView{SprintOrder: p(2)}, true},
		{"sprint_order_nulls_last", &BacklogItemView{SprintOrder: p(1)}, &BacklogItemView{SprintOrder: nil}, true},
		{"exec_order_asc", &BacklogItemView{ExecutionOrder: p(1)}, &BacklogItemView{ExecutionOrder: p(2)}, true},
		{"exec_order_nulls_last", &BacklogItemView{ExecutionOrder: nil}, &BacklogItemView{ExecutionOrder: p(1)}, false},
		{"priority_asc", &BacklogItemView{Priority: 1}, &BacklogItemView{Priority: 3}, true},
		{"assigned_at_asc", &BacklogItemView{AssignedAt: t0}, &BacklogItemView{AssignedAt: t1}, true},
		{"assigned_at_desc", &BacklogItemView{AssignedAt: t1}, &BacklogItemView{AssignedAt: t0}, false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			assert.Equal(t, tc.want, compareBacklogItemViews(tc.a, tc.b))
		})
	}
}

func TestMatchesFeatureKeyPrefix_Table(t *testing.T) {
	cases := []struct {
		key, prefix string
		want        bool
	}{
		{"T-E44-F02-001", "E44-F02", true},
		{"e44-f02-001", "E44-F02", true},
		{"T-E44-F03-001", "E44-F02", false},
		{"T-E44-F02-001", "", false},
	}
	for _, tc := range cases {
		assert.Equal(t, tc.want, matchesFeatureKeyPrefix(tc.key, tc.prefix), "key=%q prefix=%q", tc.key, tc.prefix)
	}
}

func TestRecordBulkCounts_Table(t *testing.T) {
	filtered := []sprint.BacklogItem{
		{EntityType: "task", Key: "T1"},
		{EntityType: "task", Key: "T2"},
		{EntityType: "bug", Key: "B1"},
	}
	cases := []struct {
		name      string
		inserted  int
		wantAdded int
		wantSkip  int
	}{
		{"zero_skips", 3, 3, 0},
		{"partial_skip", 1, 1, 2},
		{"total_skip", 0, 0, 3},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			res := &BulkAddResult{AddedByType: map[string]int{}, SkippedByType: map[string]int{}}
			recordBulkCounts(filtered, tc.inserted, res)
			assert.Equal(t, tc.wantAdded, res.AddedByType["task"]+res.AddedByType["bug"])
			assert.Equal(t, tc.wantSkip, res.SkippedByType["task"]+res.SkippedByType["bug"])
		})
	}
}

func seedReorderTestDB(t *testing.T) (*repository.DB, int64, [3]int64) {
	t.Helper()
	sqlDB, err := db.InitDB(":memory:")
	require.NoError(t, err)
	repoDB := repository.NewDB(sqlDB)
	t.Cleanup(func() { _ = repoDB.Close() })

	res, err := sqlDB.Exec(`INSERT INTO epics (key, title, status, priority) VALUES ('E01', 'Epic', 'active', 'medium')`)
	require.NoError(t, err)
	epicID, err := res.LastInsertId()
	require.NoError(t, err)
	res, err = sqlDB.Exec(`INSERT INTO features (epic_id, key, title, status) VALUES (?, 'E01-F01', 'Feat', 'active')`, epicID)
	require.NoError(t, err)
	featID, err := res.LastInsertId()
	require.NoError(t, err)

	var taskIDs [3]int64
	for i, key := range []string{"T-E01-F01-001", "T-E01-F01-002", "T-E01-F01-003"} {
		res, err = sqlDB.Exec(`INSERT INTO tasks (feature_id, key, title, status) VALUES (?, ?, ?, 'todo')`, featID, key, key)
		require.NoError(t, err)
		taskIDs[i], err = res.LastInsertId()
		require.NoError(t, err)
	}
	res, err = sqlDB.Exec(`INSERT INTO sprints (key, name, goal, start_date, end_date, status, slug, file_path) VALUES ('S001', 'S1', 'G', '2026-06-01', '2026-06-14', 'planning', 's1', '')`)
	require.NoError(t, err)
	sprintID, err := res.LastInsertId()
	require.NoError(t, err)
	for i, tid := range taskIDs {
		_, err = sqlDB.Exec(`INSERT INTO sprint_assignments (sprint_id, entity_type, entity_id, assigned_at, sprint_order) VALUES (?, 'task', ?, '2026-06-01T00:00:00Z', ?)`, sprintID, tid, i+1)
		require.NoError(t, err)
	}
	return repoDB, sprintID, taskIDs
}

func TestReorderAssignment_CommitsDenseOrderInDB(t *testing.T) {
	ctx := context.Background()
	repoDB, sprintID, taskIDs := seedReorderTestDB(t)
	sprintRepo := repository.NewSprintRepository(repoDB)
	svc := NewSprintService(sprintRepo, workflow.NewService(""), sprintRepo, sprintRepo, nil, repoDB)

	moved, _, err := svc.ReorderAssignment(ctx, "S001", "T-E01-F01-003", ReorderTarget{Top: true})
	require.NoError(t, err)
	require.NotNil(t, moved.SprintOrder)
	assert.Equal(t, 1, *moved.SprintOrder)

	ordered, err := sprintRepo.ListOrderedAssignments(ctx, sprintID)
	require.NoError(t, err)
	require.Len(t, ordered, 3)
	assert.Equal(t, []int64{taskIDs[2], taskIDs[0], taskIDs[1]}, []int64{ordered[0].EntityID, ordered[1].EntityID, ordered[2].EntityID})
	assert.Equal(t, []int{1, 2, 3}, []int{*ordered[0].SprintOrder, *ordered[1].SprintOrder, *ordered[2].SprintOrder})
}
