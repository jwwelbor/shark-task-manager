package services

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/jwwelbor/shark-task-manager/internal/db"
	"github.com/jwwelbor/shark-task-manager/internal/models"
	"github.com/jwwelbor/shark-task-manager/internal/repository"
	"github.com/jwwelbor/shark-task-manager/internal/repository/sprint"
	"github.com/jwwelbor/shark-task-manager/internal/workflow"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// init registers the legacy DB fallback solely for untouched tests in
// internal/services/sprint_service_test.go (TD-287 / .golangci-limits.yml
// --whole-files). Production binaries never compile *_test.go files, and
// package contracts verifies explicit production wiring with this var nil.
func init() {
	testDefaultExternalTaskLookupFromDB = func(db *repository.DB) SprintExternalTaskLookupRepo {
		return repository.NewTaskRepository(db)
	}
}

type mockExternalTaskLookupRepo struct {
	calls [][]string
	fn    func(ctx context.Context, keys []string) (map[string]*models.Task, error)
}

func (m *mockExternalTaskLookupRepo) GetByKeys(ctx context.Context, keys []string) (map[string]*models.Task, error) {
	cp := append([]string(nil), keys...)
	m.calls = append(m.calls, cp)
	return m.fn(ctx, keys)
}

func newReadinessMockSprintSvc(assignments []sprint.AssignmentWithSize) *SprintService {
	sprintObj := &models.Sprint{ID: 42, Key: "S042", Status: "planning"}
	repo := &MockSprintRepository{
		GetByKeyFunc: func(_ context.Context, _ string) (*models.Sprint, error) { return sprintObj, nil },
	}
	assignRepo := &MockSprintAssignmentQueryRepository{
		GetAssignmentsWithSizeFunc: func(_ context.Context, _ int64) ([]sprint.AssignmentWithSize, error) {
			return assignments, nil
		},
	}
	return NewSprintService(repo, workflow.NewService(""), assignRepo, nil, nil)
}

// TestSprintService_ExternalTaskLookupRepoInjection verifies CONTRACT-F02-001:
// pure mock injection works with s.db == nil, chunks > externalDepBatchSize,
// propagates errors loudly, and respects SetExternalTaskLookupRepo(nil).
func TestSprintService_ExternalTaskLookupRepoInjection(t *testing.T) {
	ctx := context.Background()
	assignments := []sprint.AssignmentWithSize{
		{EntityType: "task", Key: "T-E44-F02-002", Size: sizePtrR(3), DependsOn: `["T-E44-F02-001"]`},
	}

	t.Run("mock_repo_works_with_nil_db", func(t *testing.T) {
		svc := newReadinessMockSprintSvc(assignments)
		mock := &mockExternalTaskLookupRepo{fn: func(_ context.Context, _ []string) (map[string]*models.Task, error) {
			return map[string]*models.Task{"T-E44-F02-001": {BaseEntity: models.BaseEntity{Key: "T-E44-F02-001"}, Status: "completed"}}, nil
		}}
		svc.SetExternalTaskLookupRepo(mock)
		got, err := svc.GetSprintReadiness(ctx, "S042")
		require.NoError(t, err)
		assert.Equal(t, 20, got.Factors[1].Score)
		assert.Len(t, mock.calls, 1)
	})

	t.Run("nil_repo_disables_lookup_even_with_db", func(t *testing.T) {
		assertNilRepoDisablesLookupEvenWithDB(t, ctx, assignments)
	})

	t.Run("lookup_error_propagates", func(t *testing.T) {
		svc := newReadinessMockSprintSvc(assignments)
		svc.SetExternalTaskLookupRepo(&mockExternalTaskLookupRepo{fn: func(_ context.Context, _ []string) (map[string]*models.Task, error) {
			return nil, errors.New("boom")
		}})
		got, err := svc.GetSprintReadiness(ctx, "S042")
		require.Error(t, err)
		assert.Nil(t, got)
		assert.Contains(t, err.Error(), "external dependency")
	})

	t.Run("chunks_over_batch_size", func(t *testing.T) {
		assertExternalDepChunking(t, ctx)
	})
}

func assertNilRepoDisablesLookupEvenWithDB(t *testing.T, ctx context.Context, assignments []sprint.AssignmentWithSize) {
	t.Helper()
	sqlDB, err := db.InitDB(":memory:")
	require.NoError(t, err)
	repoDB := repository.NewDB(sqlDB)
	t.Cleanup(func() { _ = repoDB.Close() })
	_, err = sqlDB.Exec(`INSERT INTO epics (key, title, status, priority) VALUES ('E44', 'Epic 44', 'active', 'medium')`)
	require.NoError(t, err)
	_, err = sqlDB.Exec(`INSERT INTO features (epic_id, key, title, status) VALUES ((SELECT id FROM epics WHERE key = 'E44'), 'E44-F02', 'Feature 2', 'active')`)
	require.NoError(t, err)
	_, err = sqlDB.Exec(`INSERT INTO tasks (feature_id, key, title, status) VALUES ((SELECT id FROM features WHERE key = 'E44-F02'), 'T-E44-F02-001', 'Completed prereq', 'completed')`)
	require.NoError(t, err)

	sprintObj := &models.Sprint{ID: 42, Key: "S042", Status: "planning"}
	repo := &MockSprintRepository{GetByKeyFunc: func(_ context.Context, _ string) (*models.Sprint, error) { return sprintObj, nil }}
	assignRepo := &MockSprintAssignmentQueryRepository{
		GetAssignmentsWithSizeFunc: func(_ context.Context, _ int64) ([]sprint.AssignmentWithSize, error) { return assignments, nil },
	}
	svc := NewSprintService(repo, workflow.NewService(""), assignRepo, nil, nil, repoDB)
	gotDefault, err := svc.GetSprintReadiness(ctx, "S042")
	require.NoError(t, err)
	assert.Equal(t, 20, gotDefault.Factors[1].Score, "seeded completed prereq should score 20 via test default DB fallback")

	svc.SetExternalTaskLookupRepo(nil)
	got, err := svc.GetSprintReadiness(ctx, "S042")
	require.NoError(t, err)
	assert.Equal(t, 19, got.Factors[1].Score)
}

func assertExternalDepChunking(t *testing.T, ctx context.Context) {
	t.Helper()
	depKeys := make([]string, externalDepBatchSize+25)
	for i := range depKeys {
		depKeys[i] = fmt.Sprintf(`"T-E44-F02-C%04d"`, i)
	}
	svc := newReadinessMockSprintSvc([]sprint.AssignmentWithSize{
		{EntityType: "task", Key: "T-E44-F02-099", Size: sizePtrR(3), DependsOn: "[" + strings.Join(depKeys, ",") + "]"},
	})
	mock := &mockExternalTaskLookupRepo{fn: func(_ context.Context, keys []string) (map[string]*models.Task, error) {
		out := make(map[string]*models.Task, len(keys))
		for _, k := range keys {
			out[k] = &models.Task{BaseEntity: models.BaseEntity{Key: k}, Status: "completed"}
		}
		return out, nil
	}}
	svc.SetExternalTaskLookupRepo(mock)
	got, err := svc.GetSprintReadiness(ctx, "S042")
	require.NoError(t, err)
	assert.Equal(t, 20, got.Factors[1].Score)
	assert.Len(t, mock.calls, 2)
}

func TestSprintFiles_ZeroTaskRepositoryReferences(t *testing.T) {
	entries, err := os.ReadDir(".")
	require.NoError(t, err)
	for _, e := range entries {
		name := e.Name()
		if !strings.HasPrefix(name, "sprint_") || !strings.HasSuffix(name, ".go") || strings.HasSuffix(name, "_test.go") {
			continue
		}
		raw, readErr := os.ReadFile(filepath.Join(".", name))
		require.NoError(t, readErr)
		assert.NotContains(t, string(raw), "TaskRepository", "non-test file %s must not reference concrete TaskRepository", name)
	}
}
