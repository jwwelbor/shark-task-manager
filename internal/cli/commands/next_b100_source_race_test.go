package commands

import (
	"context"
	"database/sql"
	"fmt"
	"os"
	"path/filepath"
	"testing"

	"github.com/jwwelbor/shark-task-manager/internal/config"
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
	options    services.TransitionOptions
	competing  string
	target     string
}

func (r *b100NextRaceTransitioner) TransitionStatus(ctx context.Context, key, target string, opts services.TransitionOptions) (*services.TransitionResult, error) {
	r.options = opts
	r.target = target
	if r.beforeRead {
		if _, err := r.db.ExecContext(ctx, "UPDATE features SET status=? WHERE key=?", r.competing, key); err != nil {
			return nil, err
		}
	}
	return r.service.TransitionStatus(ctx, key, target, opts)
}

type b100NextRaceRepository struct {
	services.EntityRepository
	db        *sql.DB
	race      bool
	called    bool
	source    string
	competing string
}

type b100NextAggregateRaceRepository struct {
	*repository.FeatureRepository
	db        *sql.DB
	race      bool
	called    bool
	source    string
	competing string
}

func (r *b100NextAggregateRaceRepository) UpdateStatusIfCurrentTx(ctx context.Context, tx *sql.Tx, id int64, source, target models.FeatureStatus) (bool, error) {
	r.called = true
	r.source = string(source)
	if r.race {
		if _, err := tx.ExecContext(ctx, "UPDATE features SET status=? WHERE id=?", r.competing, id); err != nil {
			return false, err
		}
	}
	return r.FeatureRepository.UpdateStatusIfCurrentTx(ctx, tx, id, source, target)
}

func (r *b100NextRaceRepository) UpdateStatusIfCurrent(ctx context.Context, id int64, source, target string) (bool, error) {
	r.called = true
	r.source = source
	if r.race {
		if _, err := r.db.ExecContext(ctx, "UPDATE features SET status=? WHERE id=?", r.competing, id); err != nil {
			return false, err
		}
	}
	return r.EntityRepository.UpdateStatusIfCurrent(ctx, id, source, target)
}

type b100NextFeatureRaceCase struct {
	action     string
	target     string
	beforeRead bool
	guard      bool
	competing  string
	aggregate  bool
}

var b100NextFeatureRaceCases = []b100NextFeatureRaceCase{
	{action: "advance_status", target: "code_review", beforeRead: true, guard: false, competing: "parked", aggregate: false},
	{action: "advance_status", target: "code_review", beforeRead: true, guard: false, competing: "parked", aggregate: true},
	{action: "advance_status", target: "code_review", beforeRead: true, guard: false, competing: "code_review", aggregate: false},
	{action: "advance_status", target: "code_review", beforeRead: true, guard: false, competing: "code_review", aggregate: true},
	{action: "advance_status", target: "code_review", beforeRead: true, guard: true, competing: "parked", aggregate: false},
	{action: "advance_status", target: "code_review", beforeRead: true, guard: true, competing: "parked", aggregate: true},
	{action: "advance_status", target: "code_review", beforeRead: true, guard: true, competing: "code_review", aggregate: false},
	{action: "advance_status", target: "code_review", beforeRead: true, guard: true, competing: "code_review", aggregate: true},
	{action: "advance_status", target: "code_review", beforeRead: false, guard: false, competing: "parked", aggregate: false},
	{action: "advance_status", target: "code_review", beforeRead: false, guard: false, competing: "parked", aggregate: true},
	{action: "advance_status", target: "code_review", beforeRead: false, guard: false, competing: "code_review", aggregate: false},
	{action: "advance_status", target: "code_review", beforeRead: false, guard: false, competing: "code_review", aggregate: true},
	{action: "advance_status", target: "code_review", beforeRead: false, guard: true, competing: "parked", aggregate: false},
	{action: "advance_status", target: "code_review", beforeRead: false, guard: true, competing: "parked", aggregate: true},
	{action: "advance_status", target: "code_review", beforeRead: false, guard: true, competing: "code_review", aggregate: false},
	{action: "advance_status", target: "code_review", beforeRead: false, guard: true, competing: "code_review", aggregate: true},
	{action: "cascade", target: "alpha", beforeRead: true, guard: false, competing: "parked", aggregate: false},
	{action: "cascade", target: "alpha", beforeRead: true, guard: false, competing: "parked", aggregate: true},
	{action: "cascade", target: "alpha", beforeRead: true, guard: false, competing: "alpha", aggregate: false},
	{action: "cascade", target: "alpha", beforeRead: true, guard: false, competing: "alpha", aggregate: true},
	{action: "cascade", target: "alpha", beforeRead: true, guard: true, competing: "parked", aggregate: false},
	{action: "cascade", target: "alpha", beforeRead: true, guard: true, competing: "parked", aggregate: true},
	{action: "cascade", target: "alpha", beforeRead: true, guard: true, competing: "alpha", aggregate: false},
	{action: "cascade", target: "alpha", beforeRead: true, guard: true, competing: "alpha", aggregate: true},
	{action: "cascade", target: "alpha", beforeRead: false, guard: false, competing: "parked", aggregate: false},
	{action: "cascade", target: "alpha", beforeRead: false, guard: false, competing: "parked", aggregate: true},
	{action: "cascade", target: "alpha", beforeRead: false, guard: false, competing: "alpha", aggregate: false},
	{action: "cascade", target: "alpha", beforeRead: false, guard: false, competing: "alpha", aggregate: true},
	{action: "cascade", target: "alpha", beforeRead: false, guard: true, competing: "parked", aggregate: false},
	{action: "cascade", target: "alpha", beforeRead: false, guard: true, competing: "parked", aggregate: true},
	{action: "cascade", target: "alpha", beforeRead: false, guard: true, competing: "alpha", aggregate: false},
	{action: "cascade", target: "alpha", beforeRead: false, guard: true, competing: "alpha", aggregate: true},
}

func TestB100KeyedNextRejectsCompetingParkingThroughFeatureService(t *testing.T) {
	for _, tc := range b100NextFeatureRaceCases {
		name := fmt.Sprintf("%s/before_read=%t/guard=%t/competing=%s/aggregate=%t", tc.action, tc.beforeRead, tc.guard, tc.competing, tc.aggregate)
		t.Run(name, func(t *testing.T) {
			b100NextFeatureRace(t, tc.action, tc.beforeRead, tc.guard, tc.competing, tc.aggregate)
		})
	}
}

func b100NextFeatureRace(t *testing.T, action string, beforeRead, guard bool, competing string, aggregate bool) {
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
	entity.SetAdvanceGuard(config.AdvanceGuardConfig{Enabled: guard}, repository.NewAdvanceGuardRepository(db))
	racing := &b100NextRaceRepository{EntityRepository: services.NewFeatureRepositoryAdapter(features), db: raw, race: !beforeRead, competing: competing}
	txRacing := &b100NextAggregateRaceRepository{FeatureRepository: features, db: raw, race: !beforeRead, competing: competing}
	svc := services.NewFeatureService(txRacing, entity, racing, nil, nil)
	if aggregate {
		svc.SetAggregateMutationCoordinator(services.NewAggregateMutationCoordinator(repository.NewProgressMutationRepository(), wf))
	}
	cache, recorder := b100ParkingCache(t, "active", action, "parked")
	transitioner := &b100NextRaceTransitioner{b100WriteRecorder: recorder, service: svc, db: raw, beforeRead: beforeRead, competing: competing}
	cache.entries["feature"].transitioner = transitioner
	if action == "cascade" {
		b100AllChildrenTerminal(t)
	}
	_, err := resolveNext(ctx, cache, "feature", feature.Key, 0)
	require.ErrorIs(t, err, services.ErrAdvanceGuardStaleFromStatus)
	if competing != "parked" {
		require.Equal(t, competing, transitioner.target, "competing move reached the selected target")
	}
	require.False(t, transitioner.options.GuardAdvance, "keyed next retains ordinary guard options")
	require.Equal(t, "active", transitioner.options.ExpectedSource)
	b100AssertRaceRepoCalled(t, aggregate, beforeRead, txRacing, racing)
	wantStatus := competing
	if aggregate && !beforeRead {
		wantStatus = "active"
	}
	b100AssertFeatureRaceState(t, raw, feature, wantStatus)
}

func b100AssertRaceRepoCalled(t *testing.T, aggregate, beforeRead bool, txRacing *b100NextAggregateRaceRepository, racing *b100NextRaceRepository) {
	t.Helper()
	called, source := racing.called, racing.source
	if aggregate {
		called, source = txRacing.called, txRacing.source
	}
	require.Equal(t, !beforeRead, called)
	if !beforeRead {
		require.Equal(t, "active", source)
	}
}

func b100AssertFeatureRaceState(t *testing.T, raw *sql.DB, feature *models.Feature, competing string) {
	t.Helper()
	var status string
	var count int
	require.NoError(t, raw.QueryRow("SELECT status FROM features WHERE key=?", feature.Key).Scan(&status))
	require.Equal(t, competing, status)
	require.NoError(t, raw.QueryRow("SELECT status FROM epics WHERE id=?", feature.EpicID).Scan(&status))
	require.Equal(t, "active", status)
	require.NoError(t, raw.QueryRow("SELECT COUNT(*) FROM entity_history WHERE entity_type='feature' AND entity_id=?", feature.ID).Scan(&count))
	require.Zero(t, count)
	require.NoError(t, raw.QueryRow("SELECT COUNT(*) FROM entity_history WHERE entity_type='epic' AND entity_id=?", feature.EpicID).Scan(&count))
	require.Zero(t, count)
	require.NoError(t, raw.QueryRow("SELECT COUNT(*) FROM advance_guard_consumptions").Scan(&count))
	require.Zero(t, count)
}
