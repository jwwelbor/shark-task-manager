package services

import (
	"context"
	"testing"

	"github.com/jwwelbor/shark-task-manager/internal/models"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// newBaseCommitContextService backs an epic and a feature with one in-memory
// context_data column each, returning pointers to the stored JSON.
func newBaseCommitContextService(t *testing.T, epicJSON, featureJSON string) (*ContextService, **string, **string) {
	t.Helper()
	epicStore, featureStore := &epicJSON, &featureJSON
	repo := func(id int64, store **string, entity func(key string) models.Entity) *mockContextEntityRepo {
		return &mockContextEntityRepo{
			getByKeyFunc:       func(_ context.Context, key string) (models.Entity, error) { return entity(key), nil },
			getContextDataFunc: func(context.Context, int64) (*string, error) { return *store, nil },
			updateContextDataFunc: func(_ context.Context, _ int64, data *string) error {
				*store = data
				return nil
			},
		}
	}
	reg := NewEntityRegistry()
	for _, other := range []models.EntityType{models.EntityTypeTask, models.EntityTypeBug, models.EntityTypeChange} {
		reg.Register(other, &mockContextEntityRepo{})
	}
	reg.Register(models.EntityTypeEpic, repo(1, &epicStore, func(k string) models.Entity {
		return &models.Epic{BaseEntity: models.BaseEntity{ID: 1, Key: k}}
	}))
	reg.Register(models.EntityTypeFeature, repo(2, &featureStore, func(k string) models.Entity {
		return &models.Feature{BaseEntity: models.BaseEntity{ID: 2, Key: k}}
	}))
	svc, err := NewContextService(reg)
	require.NoError(t, err)
	return svc, &epicStore, &featureStore
}

func TestContextService_ClearContext_EpicPreservesBaseCommit(t *testing.T) {
	svc, epicStore, _ := newBaseCommitContextService(t,
		`{"base_commit":"abc123","progress":{"current_step":"x"},"open_questions":["q"]}`, "")

	require.NoError(t, svc.ClearContext(context.Background(), models.EntityTypeEpic, "E16"))

	require.NotNil(t, *epicStore, "epic base_commit is integration state: clear must keep it")
	cd, err := models.FromJSON(**epicStore)
	require.NoError(t, err)
	assert.Equal(t, &models.ContextData{BaseCommit: "abc123"}, cd,
		"only base_commit survives; resume context is wiped")
}

func TestContextService_ClearContext_EpicWithoutBaseCommitIsWiped(t *testing.T) {
	svc, epicStore, _ := newBaseCommitContextService(t, `{"progress":{"current_step":"x"}}`, "")
	require.NoError(t, svc.ClearContext(context.Background(), models.EntityTypeEpic, "E16"))
	assert.Nil(t, *epicStore)
}

func TestContextService_ClearContext_NonEpicBaseCommitIsNotProtected(t *testing.T) {
	svc, _, featureStore := newBaseCommitContextService(t, "", `{"base_commit":"abc123"}`)
	require.NoError(t, svc.ClearContext(context.Background(), models.EntityTypeFeature, "E16-F01"))
	assert.Nil(t, *featureStore, "only epics own a protected base_commit")
}

func TestContextService_SetContextField_BaseCommit(t *testing.T) {
	svc, epicStore, _ := newBaseCommitContextService(t, `{"progress":{"current_step":"keep"}}`, "")
	require.NoError(t, svc.SetContextField(context.Background(), models.EntityTypeEpic, "E16", "base_commit", " 418c25fd \n"))

	cd, err := models.FromJSON(**epicStore)
	require.NoError(t, err)
	assert.Equal(t, "418c25fd", cd.BaseCommit)
	require.NotNil(t, cd.Progress)
	assert.Equal(t, "keep", *cd.Progress.CurrentStep, "setting base_commit must merge, not replace")
}

func TestNB24_SetContextField_BaseCommitValidation(t *testing.T) {
	svc, _, _ := newBaseCommitContextService(t, "", "")
	ctx := context.Background()

	err := svc.SetContextField(ctx, models.EntityTypeFeature, "E16-F01", "base_commit", "418c25fd")
	require.Error(t, err)
	assert.Contains(t, err.Error(), "epic")

	for _, bad := range []string{"", "abc123", "not-a-sha", "418c25fd; rm -rf /", "418c25fd$(id)", string(make([]byte, 65))} {
		err := svc.SetContextField(ctx, models.EntityTypeEpic, "E16", "base_commit", bad)
		require.Error(t, err, "expected rejection for base_commit=%q", bad)
	}

	require.NoError(t, svc.SetContextField(ctx, models.EntityTypeEpic, "E16", "base_commit", "0123456789abcdef0123456789abcdef01234567"))
}
