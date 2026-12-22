package services

// The research report decides a feature's complexity tier. These tests guard
// the write that every later gate depends on: without it a COMPLEX feature
// skips QA.

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"path/filepath"
	"strings"
	"testing"

	"github.com/jwwelbor/shark-task-manager/internal/config"
	"github.com/jwwelbor/shark-task-manager/internal/db"
	"github.com/jwwelbor/shark-task-manager/internal/models"
	"github.com/jwwelbor/shark-task-manager/internal/repository"
	"github.com/jwwelbor/shark-task-manager/internal/workflow"
	"github.com/stretchr/testify/require"
)

// tierRepo records the order of context and status writes.
type tierRepo struct {
	*b119FeatureRepo
	stored     *string
	contextErr error
}

func (r *tierRepo) UpdateContextData(_ context.Context, _ int64, data *string) error {
	if r.contextErr != nil {
		return r.contextErr
	}
	r.stored = data
	return nil
}

type tierMove struct {
	rigor, target string
	context       string
	contextErr    error
	opts          TransitionOptions
}

func runTierMove(t *testing.T, m tierMove) (*tierRepo, error) {
	t.Helper()
	f := newB119Fixture(t)
	f.write(t, f.wt, strings.Replace(b119ValidReport, "rigor: standard", "rigor: "+m.rigor, 1))
	if m.context != "" {
		f.feature.ContextData = &m.context
	}
	rig := newPreservationRig("research")
	svc := rig.wire(NewEntityService(workflow.NewService(f.parent)).ForLevel(workflow.LevelFeature))
	repo := &tierRepo{b119FeatureRepo: &b119FeatureRepo{preservationRig: rig, feature: f.feature}, contextErr: m.contextErr}
	m.opts.ResearchRoot = f.wt
	_, err := svc.TransitionStatus(context.Background(), repo, models.EntityTypeFeature, f.feature.Key, m.target,
		m.opts, DefaultTransitionFeatures(), nil)
	return repo, err
}

func storedTier(t *testing.T, raw *string) any {
	t.Helper()
	require.NotNil(t, raw)
	var data struct {
		Metadata map[string]any `json:"metadata"`
	}
	require.NoError(t, json.Unmarshal([]byte(*raw), &data))
	return data.Metadata["complexity_tier"]
}

func TestLeavingResearchStoresTheReportTier(t *testing.T) {
	for _, tc := range []struct{ rigor, target, tier string }{
		{"simple", "task_generation", "SIMPLE"},
		{"standard", "specification", "STANDARD"},
		{"complex", "specification", "COMPLEX"},
	} {
		t.Run(tc.rigor, func(t *testing.T) {
			repo, err := runTierMove(t, tierMove{rigor: tc.rigor, target: tc.target})
			require.NoError(t, err)
			require.Equal(t, tc.tier, storedTier(t, repo.stored))
			// Later steps in the same call render from the entity, not the row.
			require.Equal(t, tc.tier, config.FeaturePlaceholders(repo.feature)["complexity_tier"])
		})
	}
}

func TestOutcomeThatContradictsTheReportIsRejected(t *testing.T) {
	for _, tc := range []struct{ rigor, target, want string }{
		{"complex", "task_generation", `use the "pass" outcome`},
		{"standard", "task_generation", `use the "standard" outcome`},
		{"simple", "specification", `use the "simple" outcome`},
	} {
		t.Run(tc.rigor, func(t *testing.T) {
			repo, err := runTierMove(t, tierMove{rigor: tc.rigor, target: tc.target})
			require.ErrorContains(t, err, tc.want)
			var rejected *TransitionRejectedError
			require.True(t, errors.As(err, &rejected))
			require.Nil(t, repo.stored)
			require.Empty(t, repo.updates)
		})
	}
}

// Escalation sends a feature back to research, so a new tier must replace the
// old one, and fields owned by other writers must survive.
func TestTierReplacesTheOldOneAndKeepsOtherContext(t *testing.T) {
	existing := `{"base_commit":"abc","question_state":{"x":1},"metadata":{"owner":"team","complexity_tier":"SIMPLE"}}`
	repo, err := runTierMove(t, tierMove{rigor: "complex", target: "specification", context: existing})
	require.NoError(t, err)
	require.JSONEq(t, `{"base_commit":"abc","question_state":{"x":1},"metadata":{"owner":"team","complexity_tier":"COMPLEX"}}`, *repo.stored)
}

func TestForcedExitLeavesTheTierUnchanged(t *testing.T) {
	repo, err := runTierMove(t, tierMove{rigor: "complex", target: "task_generation", opts: TransitionOptions{Force: true, Reason: "owner decision"}})
	require.NoError(t, err)
	require.Nil(t, repo.stored)
	require.Equal(t, []string{"set:task_generation"}, repo.updates)
}

func TestTierWriteFailureKeepsTheFeatureInResearch(t *testing.T) {
	repo, err := runTierMove(t, tierMove{rigor: "complex", target: "specification", contextErr: errors.New("disk full")})
	require.ErrorContains(t, err, "disk full")
	require.Empty(t, repo.updates)
}

func TestContextWithTierRejectsUnreadableContext(t *testing.T) {
	broken := `{"metadata":`
	_, err := contextWithTier(&broken, "SIMPLE")
	require.Error(t, err)
	for _, raw := range []string{"", "null", `{"metadata":null}`} {
		merged, err := contextWithTier(&raw, "SIMPLE")
		require.NoError(t, err)
		require.JSONEq(t, `{"metadata":{"complexity_tier":"SIMPLE"}}`, merged)
	}
}

// The tier and the status must commit or roll back together when the caller
// supplies a transaction.
func TestTierIsWrittenInsideTheCallersTransaction(t *testing.T) {
	ctx := context.Background()
	f := newB119Fixture(t)
	f.write(t, f.wt, strings.Replace(b119ValidReport, "rigor: standard", "rigor: complex", 1))
	raw, err := db.InitDB(filepath.Join(t.TempDir(), "tier.db"))
	require.NoError(t, err)
	t.Cleanup(func() { _ = raw.Close() })
	shared := repository.NewDB(raw)
	epic := &models.Epic{BaseEntity: models.BaseEntity{Key: "E01", Title: "Epic"}, Status: "active", Priority: models.PriorityMedium}
	require.NoError(t, repository.NewEpicRepository(shared).Create(ctx, epic))
	features := repository.NewFeatureRepository(shared)
	feature := &models.Feature{BaseEntity: models.BaseEntity{Key: f.feature.Key, Title: "Feature", FilePath: f.feature.FilePath}, EpicID: epic.ID, Status: "research"}
	require.NoError(t, features.Create(ctx, feature))
	svc := NewEntityService(workflow.NewService(f.parent)).ForLevel(workflow.LevelFeature)

	move := func() *sql.Tx {
		tx, err := raw.BeginTx(ctx, nil)
		require.NoError(t, err)
		_, err = svc.TransitionStatusWithTx(ctx, tx, NewFeatureRepositoryAdapter(features), models.EntityTypeFeature, feature.Key,
			"specification", TransitionOptions{ResearchRoot: f.wt}, TransitionFeatures{}, nil)
		require.NoError(t, err)
		return tx
	}
	require.NoError(t, move().Rollback())
	stored, err := features.GetByKey(ctx, feature.Key)
	require.NoError(t, err)
	require.Equal(t, "research", string(stored.Status))
	require.Empty(t, config.FeaturePlaceholders(stored)["complexity_tier"])

	require.NoError(t, move().Commit())
	stored, err = features.GetByKey(ctx, feature.Key)
	require.NoError(t, err)
	require.Equal(t, "specification", string(stored.Status))
	require.Equal(t, "COMPLEX", config.FeaturePlaceholders(stored)["complexity_tier"])
}
