package services

import (
	"bytes"
	"context"
	"errors"
	"log/slog"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/jwwelbor/shark-task-manager/internal/models"
	"github.com/jwwelbor/shark-task-manager/tests/b117witness"
)

var errB117Hook = errors.New("B117 injected hook-site failure")

// b117Order records the operation order across repository, tag and index seams.
type b117Order struct{ steps []string }

func (o *b117Order) add(step string) { o.steps = append(o.steps, step) }

type b117OrderIndexer struct {
	order *b117Order
	err   error
	ids   []int64
}

func (i *b117OrderIndexer) IndexEntity(_ context.Context, entityType models.EntityType, id int64) error {
	i.order.add("index:" + string(entityType))
	i.ids = append(i.ids, id)
	return i.err
}

func (i *b117OrderIndexer) RemoveEntity(_ context.Context, entityType models.EntityType, id int64) error {
	i.order.add("remove:" + string(entityType))
	i.ids = append(i.ids, id)
	return i.err
}

type b117Tags struct {
	TagQuerier
	order *b117Order
	err   error
}

func (b117Tags) EnforceRequired(context.Context, models.EntityType, []string) error { return nil }

func (t b117Tags) AttachMany(context.Context, models.EntityType, int64, []string) error {
	t.order.add("tag")
	return t.err
}

type b117Hooks struct {
	order   *b117Order
	indexer *b117OrderIndexer
	logs    *bytes.Buffer
	repo    *MockTaskRepository
	svc     *TaskService
}

func b117NewHooks(t *testing.T, indexErr, writeErr, tagErr error, existing ...string) *b117Hooks {
	t.Helper()
	order := &b117Order{}
	var logs bytes.Buffer
	previous := slog.Default()
	slog.SetDefault(slog.New(slog.NewJSONHandler(&logs, &slog.HandlerOptions{Level: slog.LevelWarn})))
	t.Cleanup(func() { slog.SetDefault(previous) })
	repo := &MockTaskRepository{
		ListByKeyPrefixFunc: func(context.Context, string) ([]*models.Task, error) {
			var tasks []*models.Task
			for _, key := range existing {
				tasks = append(tasks, &models.Task{BaseEntity: models.BaseEntity{Key: key}})
			}
			return tasks, nil
		},
		GetByKeyFunc: func(_ context.Context, key string) (*models.Task, error) {
			return &models.Task{BaseEntity: models.BaseEntity{ID: 7, Key: key, Title: "old"}, Status: "draft", Priority: 5}, nil
		},
		GetTaskDependentsFunc: func(context.Context, string) ([]*models.Task, error) { return nil, nil },
		CreateFunc: func(_ context.Context, task *models.Task) error {
			order.add("write")
			task.ID = 7
			return writeErr
		},
		UpdateFunc: func(context.Context, *models.Task) error { order.add("write"); return writeErr },
		DeleteFunc: func(context.Context, int64) error { order.add("write"); return writeErr },
	}
	svc := NewTaskService(repo, NewEntityService(newMockWorkflowService()), nil)
	indexer := &b117OrderIndexer{order: order, err: indexErr}
	svc.SetSearchIndexer(indexer)
	svc.SetTagService(b117Tags{order: order, err: tagErr})
	return &b117Hooks{order: order, indexer: indexer, logs: &logs, repo: repo, svc: svc}
}

func (h *b117Hooks) requireWarning(t *testing.T, message string) {
	t.Helper()
	require.Contains(t, h.logs.String(), message)
	require.Contains(t, h.logs.String(), `"entity_type":"task"`)
	require.Contains(t, h.logs.String(), `"entity_id":7`)
	require.Contains(t, h.logs.String(), errB117Hook.Error())
}

func b117CreateInput() CreateTaskInput {
	return CreateTaskInput{EpicKey: "E01", FeatureKey: "E01-F01", Title: "New", AgentType: "developer", Tags: []string{"x"}}
}

// TestB117C08FallbackCreateOrdersWriteTagIndexAndKeepsResult covers the
// repository-only creation branch, including a key collision after a gap.
func TestB117C08FallbackCreateOrdersWriteTagIndexAndKeepsResult(t *testing.T) {
	h := b117NewHooks(t, errB117Hook, nil, nil, "T-E01-F01-001", "T-E01-F01-003")
	task, linked, err := h.svc.CreateTask(context.Background(), b117CreateInput())
	require.NoError(t, err)
	require.False(t, linked)
	require.Equal(t, "T-E01-F01-004", task.Key, "len(existing)+1 collides with 003 and must advance")
	require.Equal(t, int64(7), task.ID)
	require.Equal(t, []string{"write", "tag", "index:task"}, h.order.steps)
	require.Equal(t, []int64{7}, h.indexer.ids)
	h.requireWarning(t, "search index update failed; rebuild the unified search index to recover")
	b117witness.Record(t, "C08.fallback-create-hook")
	b117witness.Record(t, "C08.fallback-key-collision")
}

func TestB117C08FallbackCreateFailureSkipsIndex(t *testing.T) {
	for name, tc := range map[string]struct {
		write, tag error
		steps      []string
	}{
		"write failure": {errB117Hook, nil, []string{"write"}},
		"tag failure":   {nil, errB117Hook, []string{"write", "tag"}},
	} {
		t.Run(name, func(t *testing.T) {
			h := b117NewHooks(t, nil, tc.write, tc.tag)
			task, _, err := h.svc.CreateTask(context.Background(), b117CreateInput())
			require.ErrorIs(t, err, errB117Hook)
			require.Nil(t, task)
			require.Equal(t, tc.steps, h.order.steps)
			require.Empty(t, h.indexer.ids)
			b117witness.Record(t, "C08.create-failure-skips-hook")
		})
	}
}

func TestB117C08UpdateOrdersWriteTagIndexAndKeepsResult(t *testing.T) {
	title := "renamed"
	updates := TaskUpdates{Title: &title, Tags: []string{"x"}}

	h := b117NewHooks(t, errB117Hook, nil, nil)
	task, err := h.svc.UpdateTask(context.Background(), "T-E01-F01-001", updates)
	require.NoError(t, err)
	require.Equal(t, "renamed", task.Title)
	require.Equal(t, []string{"write", "tag", "index:task"}, h.order.steps)
	require.Equal(t, []int64{7}, h.indexer.ids)
	h.requireWarning(t, "search index update failed; rebuild the unified search index to recover")
	b117witness.Record(t, "C08.update-hook")

	for name, tc := range map[string]struct {
		write, tag error
		steps      []string
	}{
		"write failure": {errB117Hook, nil, []string{"write"}},
		"tag failure":   {nil, errB117Hook, []string{"write", "tag"}},
	} {
		t.Run(name, func(t *testing.T) {
			failed := b117NewHooks(t, nil, tc.write, tc.tag)
			_, err := failed.svc.UpdateTask(context.Background(), "T-E01-F01-001", updates)
			require.ErrorIs(t, err, errB117Hook)
			require.Equal(t, tc.steps, failed.order.steps)
			require.Empty(t, failed.indexer.ids)
			b117witness.Record(t, "C08.update-failure-skips-hook")
		})
	}
}

// TestB117C08PartiallyWiredDeleteRemovesAfterRepositoryDelete covers the
// non-transactional delete branch.
func TestB117C08PartiallyWiredDeleteRemovesAfterRepositoryDelete(t *testing.T) {
	h := b117NewHooks(t, errB117Hook, nil, nil)
	require.NoError(t, h.svc.DeleteTask(context.Background(), "T-E01-F01-001"))
	require.Equal(t, []string{"write", "remove:task"}, h.order.steps)
	require.Equal(t, []int64{7}, h.indexer.ids)
	h.requireWarning(t, "search index remove failed; rebuild the unified search index to recover")
	b117witness.Record(t, "C08.delete-nontx-hook")

	failed := b117NewHooks(t, nil, errB117Hook, nil)
	require.ErrorIs(t, failed.svc.DeleteTask(context.Background(), "T-E01-F01-001"), errB117Hook)
	require.Equal(t, []string{"write"}, failed.order.steps)
	require.Empty(t, failed.indexer.ids)
	b117witness.Record(t, "C08.delete-failure-skips-hook")
}
