package commands

import (
	"context"
	"database/sql"
	"fmt"
	"os"
	"path/filepath"
	"testing"

	"github.com/jwwelbor/shark-task-manager/internal/models"
	"github.com/jwwelbor/shark-task-manager/internal/repository"
	"github.com/jwwelbor/shark-task-manager/internal/services"
	"github.com/jwwelbor/shark-task-manager/internal/test"
	"github.com/jwwelbor/shark-task-manager/internal/workflow"
	"github.com/stretchr/testify/require"
)

const b100NextRaceWorkflow = `version: "1.0"
start: active
steps:
  active: {phase: execution, action: advance_status, outcomes: {pass: code_review, alternate: alpha, blocked: parked}}
  alpha: {phase: done, action: archive, terminal: true}
  code_review: {phase: done, action: archive, terminal: true}
  parked: {phase: paused, parking: true, action: pause}
`

type b100NextRaceTransitioner struct {
	*b100WriteRecorder
	service    *services.FeatureService
	db         *sql.DB
	beforeRead bool
}

func (r *b100NextRaceTransitioner) TransitionStatus(ctx context.Context, key, target string, opts services.TransitionOptions) (*services.TransitionResult, error) {
	if r.beforeRead {
		if _, err := r.db.ExecContext(ctx, "UPDATE features SET status='parked' WHERE key=?", key); err != nil {
			return nil, err
		}
	}
	return r.service.TransitionStatus(ctx, key, target, opts)
}

type b100NextRaceRepository struct {
	services.EntityRepository
	db     *sql.DB
	race   bool
	called bool
	source string
}

func (r *b100NextRaceRepository) UpdateStatusIfCurrent(ctx context.Context, id int64, source, target string) (bool, error) {
	r.called = true
	r.source = source
	if r.race {
		if _, err := r.db.ExecContext(ctx, "UPDATE features SET status='parked' WHERE id=?", id); err != nil {
			return false, err
		}
	}
	return r.EntityRepository.UpdateStatusIfCurrent(ctx, id, source, target)
}

func TestB100KeyedNextRejectsCompetingParkingThroughFeatureService(t *testing.T) {
	for _, action := range []string{"advance_status", "cascade"} {
		for _, beforeRead := range []bool{true, false} {
			t.Run(fmt.Sprintf("%s/before_read=%t", action, beforeRead), func(t *testing.T) {
				b100NextFeatureRace(t, action, beforeRead)
			})
		}
	}
}

func b100NextFeatureRace(t *testing.T, action string, beforeRead bool) {
	t.Helper()
	ctx := context.Background()
	root := t.TempDir()
	require.NoError(t, os.Mkdir(filepath.Join(root, "workflow"), 0o700))
	require.NoError(t, os.WriteFile(filepath.Join(root, ".sharkconfig.json"), []byte(`{"workflow_config":"workflow"}`), 0o600))
	require.NoError(t, os.WriteFile(filepath.Join(root, "workflow", "feature.yaml"), []byte(b100NextRaceWorkflow), 0o600))
	wf := workflow.NewService(root)
	raw := test.NewIsolatedTestDB(t)
	db := repository.NewDB(raw)
	epics, features := repository.NewEpicRepository(db), repository.NewFeatureRepository(db)
	epic := &models.Epic{BaseEntity: models.BaseEntity{Key: "E01", Title: "Epic"}, Status: models.EpicStatusActive, Priority: models.PriorityMedium}
	require.NoError(t, epics.Create(ctx, epic))
	feature := &models.Feature{BaseEntity: models.BaseEntity{Key: "E01-F01", Title: "Feature"}, EpicID: epic.ID, Status: models.FeatureStatusActive}
	require.NoError(t, features.Create(ctx, feature))
	entity := services.NewEntityService(wf)
	entity.SetHistoryRepo(repository.NewEntityHistoryRepository(db))
	racing := &b100NextRaceRepository{EntityRepository: services.NewFeatureRepositoryAdapter(features), db: raw, race: !beforeRead}
	svc := services.NewFeatureService(features, entity, racing, nil, nil)
	cache, recorder := b100ParkingCache(t, "active", action, "parked")
	cache.entries["feature"].transitioner = &b100NextRaceTransitioner{b100WriteRecorder: recorder, service: svc, db: raw, beforeRead: beforeRead}
	if action == "cascade" {
		b100AllChildrenTerminal(t)
	}
	_, err := resolveNext(ctx, cache, "feature", feature.Key, 0)
	require.ErrorIs(t, err, services.ErrAdvanceGuardStaleFromStatus)
	require.Equal(t, !beforeRead, racing.called)
	if !beforeRead {
		require.Equal(t, "active", racing.source)
	}
	var status string
	var count int
	require.NoError(t, raw.QueryRow("SELECT status FROM features WHERE key=?", feature.Key).Scan(&status))
	require.Equal(t, "parked", status)
	require.NoError(t, raw.QueryRow("SELECT COUNT(*) FROM entity_history WHERE entity_type='feature' AND entity_id=?", feature.ID).Scan(&count))
	require.Zero(t, count)
	require.NoError(t, raw.QueryRow("SELECT COUNT(*) FROM advance_guard_consumptions").Scan(&count))
	require.Zero(t, count)
}
