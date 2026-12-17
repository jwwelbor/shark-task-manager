package repository

import (
	"context"
	"database/sql"
	"testing"
	"time"

	"github.com/jwwelbor/shark-task-manager/internal/models"
	"github.com/jwwelbor/shark-task-manager/internal/repository/bug"
	"github.com/jwwelbor/shark-task-manager/internal/repository/changecard"
	"github.com/jwwelbor/shark-task-manager/internal/repository/dbconn"
	epicpkg "github.com/jwwelbor/shark-task-manager/internal/repository/epic"
	"github.com/jwwelbor/shark-task-manager/internal/repository/feature"
	"github.com/jwwelbor/shark-task-manager/internal/repository/idea"
	"github.com/jwwelbor/shark-task-manager/internal/repository/question"
	"github.com/jwwelbor/shark-task-manager/internal/repository/sprint"
	"github.com/jwwelbor/shark-task-manager/internal/repository/techdebt"
	"github.com/jwwelbor/shark-task-manager/internal/test"
	"github.com/stretchr/testify/require"
)

type casRepoHarness struct {
	name          string
	seed          func(t *testing.T, ctx context.Context, db *DB) (id int64, key, initialStatus, nextStatus, finalStatus string)
	getByKeyTx    func(ctx context.Context, tx *sql.Tx, key string) (string, error)
	getByIDTx     func(ctx context.Context, tx *sql.Tx, id int64) (string, error)
	updateTx      func(ctx context.Context, tx *sql.Tx, id int64, status string) error
	casTx         func(ctx context.Context, tx *sql.Tx, id int64, expected, next string) (bool, error)
	nilUpdateSafe bool
}

func TestBlk3_ConditionalStatusUpdateTx(t *testing.T) {
	ctx := context.Background()
	raw := test.NewIsolatedTestDB(t)
	raw.SetMaxOpenConns(1)
	db := NewDB(raw)

	ok, err := dbconn.ConditionalStatusUpdateTx(ctx, nil, "bugs", 1, "reported", "triaged", false)
	require.Error(t, err)
	require.False(t, ok)

	epicRepo := epicpkg.NewEpicRepository(db)
	e := &models.Epic{BaseEntity: models.BaseEntity{Key: "E90", Title: "CAS Epic"}, Status: models.EpicStatusActive, Priority: models.PriorityMedium}
	require.NoError(t, epicRepo.Create(ctx, e))

	tx, err := db.BeginTxContext(ctx)
	require.NoError(t, err)
	defer func() { _ = tx.Rollback() }()

	_, err = dbconn.ConditionalStatusUpdateTx(ctx, tx, "not_a_table", e.ID, "active", "completed", false)
	require.Error(t, err)

	ok, err = dbconn.ConditionalStatusUpdateTx(ctx, tx, "epics", e.ID, "stale", "completed", false)
	require.NoError(t, err)
	require.False(t, ok)

	ok, err = dbconn.ConditionalStatusUpdateTx(ctx, tx, "epics", e.ID, "ACTIVE", "completed", true)
	require.NoError(t, err)
	require.True(t, ok)
}

func TestBlk3_RepositoryTxCASAndReads_RealSQLiteMaxOpenConns1(t *testing.T) {
	harnesses := []casRepoHarness{
		bugCasHarness(),
		changeCardCasHarness(),
		epicCasHarness(),
		featureCasHarness(),
		ideaCasHarness(),
		questionCasHarness(),
		sprintCasHarness(),
		techDebtCasHarness(),
	}
	for _, h := range harnesses {
		t.Run(h.name, func(t *testing.T) {
			runCasRepoHarness(t, h)
		})
	}
}

func runCasRepoHarness(t *testing.T, h casRepoHarness) {
	t.Helper()
	ctx := context.Background()
	raw := test.NewIsolatedTestDB(t)
	raw.SetMaxOpenConns(1)
	db := NewDB(raw)

	id, key, initialStatus, nextStatus, finalStatus := h.seed(t, ctx, db)

	_, err := h.getByKeyTx(ctx, nil, key)
	require.Error(t, err)
	_, err = h.getByIDTx(ctx, nil, id)
	require.Error(t, err)
	ok, err := h.casTx(ctx, nil, id, initialStatus, nextStatus)
	require.Error(t, err)
	require.False(t, ok)
	if h.nilUpdateSafe {
		require.Error(t, h.updateTx(ctx, nil, id, finalStatus))
	}

	tx, err := db.BeginTxContext(ctx)
	require.NoError(t, err)
	defer func() { _ = tx.Rollback() }()

	gotStatus, err := h.getByKeyTx(ctx, tx, key)
	require.NoError(t, err)
	require.Equal(t, initialStatus, gotStatus)
	gotStatus, err = h.getByIDTx(ctx, tx, id)
	require.NoError(t, err)
	require.Equal(t, initialStatus, gotStatus)

	ok, err = h.casTx(ctx, tx, id, "stale_status", nextStatus)
	require.NoError(t, err)
	require.False(t, ok)

	ok, err = h.casTx(ctx, tx, id, initialStatus, nextStatus)
	require.NoError(t, err)
	require.True(t, ok)

	gotStatus, err = h.getByIDTx(ctx, tx, id)
	require.NoError(t, err)
	require.Equal(t, nextStatus, gotStatus)

	require.NoError(t, h.updateTx(ctx, tx, id, finalStatus))
	gotStatus, err = h.getByKeyTx(ctx, tx, key)
	require.NoError(t, err)
	require.Equal(t, finalStatus, gotStatus)
}

func bugCasHarness() casRepoHarness {
	var r *bug.BugRepository
	return casRepoHarness{
		name: "bug", nilUpdateSafe: true,
		seed: func(t *testing.T, ctx context.Context, db *DB) (int64, string, string, string, string) {
			r = bug.NewBugRepository(db)
			b := &models.Bug{BaseEntity: models.BaseEntity{Key: "B091", Title: "Bug tx"}, Status: "reported", Severity: models.BugSeverityMedium}
			require.NoError(t, r.Create(ctx, b))
			return b.ID, b.Key, "reported", "triaged", "resolved"
		},
		getByKeyTx: func(ctx context.Context, tx *sql.Tx, k string) (string, error) {
			v, err := r.GetByKeyTx(ctx, tx, k)
			if err != nil {
				return "", err
			}
			return string(v.Status), nil
		},
		getByIDTx: func(ctx context.Context, tx *sql.Tx, id int64) (string, error) {
			v, err := r.GetByIDTx(ctx, tx, id)
			if err != nil {
				return "", err
			}
			return string(v.Status), nil
		},
		updateTx: func(ctx context.Context, tx *sql.Tx, id int64, s string) error {
			return r.UpdateStatusTx(ctx, tx, id, models.BugStatus(s))
		},
		casTx: func(ctx context.Context, tx *sql.Tx, id int64, exp, next string) (bool, error) {
			return r.UpdateStatusIfCurrentTx(ctx, tx, id, models.BugStatus(exp), models.BugStatus(next))
		},
	}
}

func changeCardCasHarness() casRepoHarness {
	var r *changecard.ChangeCardRepository
	return casRepoHarness{
		name: "changecard", nilUpdateSafe: true,
		seed: func(t *testing.T, ctx context.Context, db *DB) (int64, string, string, string, string) {
			r = changecard.NewChangeCardRepository(db)
			c := &models.ChangeCard{BaseEntity: models.BaseEntity{Key: "CC-091", Title: "Change tx"}, Status: "proposed", Priority: 5}
			require.NoError(t, r.Create(ctx, c))
			return c.ID, c.Key, "proposed", "approved", "completed"
		},
		getByKeyTx: func(ctx context.Context, tx *sql.Tx, k string) (string, error) {
			v, err := r.GetByKeyTx(ctx, tx, k)
			if err != nil {
				return "", err
			}
			return string(v.Status), nil
		},
		getByIDTx: func(ctx context.Context, tx *sql.Tx, id int64) (string, error) {
			v, err := r.GetByIDTx(ctx, tx, id)
			if err != nil {
				return "", err
			}
			return string(v.Status), nil
		},
		updateTx: func(ctx context.Context, tx *sql.Tx, id int64, s string) error {
			return r.UpdateStatusTx(ctx, tx, id, models.ChangeCardStatus(s))
		},
		casTx: func(ctx context.Context, tx *sql.Tx, id int64, exp, next string) (bool, error) {
			return r.UpdateStatusIfCurrentTx(ctx, tx, id, models.ChangeCardStatus(exp), models.ChangeCardStatus(next))
		},
	}
}

func epicCasHarness() casRepoHarness {
	var r *epicpkg.EpicRepository
	return casRepoHarness{
		name: "epic", nilUpdateSafe: true,
		seed: func(t *testing.T, ctx context.Context, db *DB) (int64, string, string, string, string) {
			r = epicpkg.NewEpicRepository(db)
			e := &models.Epic{BaseEntity: models.BaseEntity{Key: "E91", Title: "Epic tx"}, Status: models.EpicStatusActive, Priority: models.PriorityMedium}
			require.NoError(t, r.Create(ctx, e))
			return e.ID, e.Key, "active", "completed", "archived"
		},
		getByKeyTx: func(ctx context.Context, tx *sql.Tx, k string) (string, error) {
			v, err := r.GetByKeyTx(ctx, tx, k)
			if err != nil {
				return "", err
			}
			return string(v.Status), nil
		},
		getByIDTx: func(ctx context.Context, tx *sql.Tx, id int64) (string, error) {
			v, err := r.GetByIDTx(ctx, tx, id)
			if err != nil {
				return "", err
			}
			return string(v.Status), nil
		},
		updateTx: func(ctx context.Context, tx *sql.Tx, id int64, s string) error {
			return r.UpdateStatusTx(ctx, tx, id, s, nil, nil)
		},
		casTx: func(ctx context.Context, tx *sql.Tx, id int64, exp, next string) (bool, error) {
			return r.UpdateStatusIfCurrentTx(ctx, tx, id, models.EpicStatus(exp), models.EpicStatus(next))
		},
	}
}

func ideaCasHarness() casRepoHarness {
	var r *idea.IdeaRepository
	return casRepoHarness{
		name: "idea", nilUpdateSafe: true,
		seed: func(t *testing.T, ctx context.Context, db *DB) (int64, string, string, string, string) {
			r = idea.NewIdeaRepository(db)
			i := &models.Idea{Key: "I-2026-12-17-01", Title: "Idea tx", CreatedDate: time.Now().UTC(), Status: models.IdeaStatusNew}
			require.NoError(t, r.Create(ctx, i))
			return i.ID, i.Key, string(models.IdeaStatusNew), string(models.IdeaStatusOnHold), string(models.IdeaStatusArchived)
		},
		getByKeyTx: func(ctx context.Context, tx *sql.Tx, k string) (string, error) {
			v, err := r.GetByKeyTx(ctx, tx, k)
			if err != nil {
				return "", err
			}
			return string(v.Status), nil
		},
		getByIDTx: func(ctx context.Context, tx *sql.Tx, id int64) (string, error) {
			v, err := r.GetByIDTx(ctx, tx, id)
			if err != nil {
				return "", err
			}
			return string(v.Status), nil
		},
		updateTx: func(ctx context.Context, tx *sql.Tx, id int64, s string) error {
			return r.UpdateStatusTx(ctx, tx, id, models.IdeaStatus(s))
		},
		casTx: func(ctx context.Context, tx *sql.Tx, id int64, exp, next string) (bool, error) {
			return r.UpdateStatusIfCurrentTx(ctx, tx, id, models.IdeaStatus(exp), models.IdeaStatus(next))
		},
	}
}

func questionCasHarness() casRepoHarness {
	var r *question.QuestionRepository
	return casRepoHarness{
		name: "question", nilUpdateSafe: true,
		seed: func(t *testing.T, ctx context.Context, db *DB) (int64, string, string, string, string) {
			r = question.NewQuestionRepository(db)
			q := &models.Question{BaseEntity: models.BaseEntity{Key: "Q091", Title: "Question tx"}, Status: models.QuestionStatusOpen, Summary: "summary", Requester: "dev"}
			require.NoError(t, r.Create(ctx, q))
			return q.ID, q.Key, string(models.QuestionStatusOpen), string(models.QuestionStatusAnswering), string(models.QuestionStatusArchived)
		},
		getByKeyTx: func(ctx context.Context, tx *sql.Tx, k string) (string, error) {
			v, err := r.GetByKeyTx(ctx, tx, k)
			if err != nil {
				return "", err
			}
			return string(v.Status), nil
		},
		getByIDTx: func(ctx context.Context, tx *sql.Tx, id int64) (string, error) {
			v, err := r.GetByIDTx(ctx, tx, id)
			if err != nil {
				return "", err
			}
			return string(v.Status), nil
		},
		updateTx: func(ctx context.Context, tx *sql.Tx, id int64, s string) error {
			return r.UpdateStatusTx(ctx, tx, id, models.QuestionStatus(s))
		},
		casTx: func(ctx context.Context, tx *sql.Tx, id int64, exp, next string) (bool, error) {
			return r.UpdateStatusIfCurrentTx(ctx, tx, id, models.QuestionStatus(exp), models.QuestionStatus(next))
		},
	}
}

func sprintCasHarness() casRepoHarness {
	var r *sprint.SprintRepository
	return casRepoHarness{
		name: "sprint", nilUpdateSafe: true,
		seed: func(t *testing.T, ctx context.Context, db *DB) (int64, string, string, string, string) {
			r = sprint.NewSprintRepository(db)
			s := &models.Sprint{
				Key: "S091", Name: "Sprint tx", StartDate: time.Now().UTC(), EndDate: time.Now().UTC().Add(24 * time.Hour),
				Status: "planning",
			}
			require.NoError(t, r.Create(ctx, s))
			return s.ID, s.Key, "planning", "active", "completed"
		},
		getByKeyTx: func(ctx context.Context, tx *sql.Tx, k string) (string, error) {
			v, err := r.GetByKeyTx(ctx, tx, k)
			if err != nil {
				return "", err
			}
			return string(v.Status), nil
		},
		getByIDTx: func(ctx context.Context, tx *sql.Tx, id int64) (string, error) {
			v, err := r.GetByIDTx(ctx, tx, id)
			if err != nil {
				return "", err
			}
			return string(v.Status), nil
		},
		updateTx: func(ctx context.Context, tx *sql.Tx, id int64, s string) error {
			return r.UpdateStatusTx(ctx, tx, id, models.SprintStatus(s))
		},
		casTx: func(ctx context.Context, tx *sql.Tx, id int64, exp, next string) (bool, error) {
			return r.UpdateStatusIfCurrentTx(ctx, tx, id, models.SprintStatus(exp), models.SprintStatus(next))
		},
	}
}

func techDebtCasHarness() casRepoHarness {
	var r *techdebt.TechDebtRepository
	return casRepoHarness{
		name: "techdebt", nilUpdateSafe: true,
		seed: func(t *testing.T, ctx context.Context, db *DB) (int64, string, string, string, string) {
			r = techdebt.NewTechDebtRepository(db)
			td := &models.TechDebt{
				BaseEntity: models.BaseEntity{Key: "TD-091", Title: "TechDebt tx"},
				Status:     "identified", Category: models.TechDebtCategoryCodeQuality, Severity: models.TechDebtSeverityMedium,
			}
			require.NoError(t, r.Create(ctx, td))
			return td.ID, td.Key, "identified", "triaged", "resolved"
		},
		getByKeyTx: func(ctx context.Context, tx *sql.Tx, k string) (string, error) {
			v, err := r.GetByKeyTx(ctx, tx, k)
			if err != nil {
				return "", err
			}
			return string(v.Status), nil
		},
		getByIDTx: func(ctx context.Context, tx *sql.Tx, id int64) (string, error) {
			v, err := r.GetByIDTx(ctx, tx, id)
			if err != nil {
				return "", err
			}
			return string(v.Status), nil
		},
		updateTx: func(ctx context.Context, tx *sql.Tx, id int64, s string) error {
			return r.UpdateStatusTx(ctx, tx, id, models.TechDebtStatus(s))
		},
		casTx: func(ctx context.Context, tx *sql.Tx, id int64, exp, next string) (bool, error) {
			return r.UpdateStatusIfCurrentTx(ctx, tx, id, models.TechDebtStatus(exp), models.TechDebtStatus(next))
		},
	}
}

func featureCasHarness() casRepoHarness {
	var r *feature.FeatureRepository
	return casRepoHarness{
		name: "feature", nilUpdateSafe: true,
		seed: func(t *testing.T, ctx context.Context, db *DB) (int64, string, string, string, string) {
			er := epicpkg.NewEpicRepository(db)
			e := &models.Epic{BaseEntity: models.BaseEntity{Key: "E92", Title: "Feature Parent"}, Status: models.EpicStatusActive, Priority: models.PriorityMedium}
			require.NoError(t, er.Create(ctx, e))
			r = feature.NewFeatureRepository(db)
			f := &models.Feature{BaseEntity: models.BaseEntity{Key: "E92-F01", Title: "Feature tx"}, EpicID: e.ID, Status: models.FeatureStatusDraft}
			require.NoError(t, r.Create(ctx, f))
			return f.ID, f.Key, "draft", "active", "completed"
		},
		getByKeyTx: func(ctx context.Context, tx *sql.Tx, k string) (string, error) {
			v, err := r.GetByKeyTx(ctx, tx, k)
			if err != nil {
				return "", err
			}
			return string(v.Status), nil
		},
		getByIDTx: func(ctx context.Context, tx *sql.Tx, id int64) (string, error) {
			v, err := r.GetByIDTx(ctx, tx, id)
			if err != nil {
				return "", err
			}
			return string(v.Status), nil
		},
		updateTx: func(ctx context.Context, tx *sql.Tx, id int64, s string) error {
			return r.UpdateStatusTx(ctx, tx, id, s, nil, nil)
		},
		casTx: func(ctx context.Context, tx *sql.Tx, id int64, exp, next string) (bool, error) {
			return r.UpdateStatusIfCurrentTx(ctx, tx, id, models.FeatureStatus(exp), models.FeatureStatus(next))
		},
	}
}
