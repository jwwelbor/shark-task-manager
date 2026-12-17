package services

import (
	"context"
	"database/sql"
	"testing"
	"time"

	"github.com/jwwelbor/shark-task-manager/internal/config"
	"github.com/jwwelbor/shark-task-manager/internal/models"
	"github.com/jwwelbor/shark-task-manager/internal/repository"
	"github.com/jwwelbor/shark-task-manager/internal/repository/bug"
	"github.com/jwwelbor/shark-task-manager/internal/repository/changecard"
	"github.com/jwwelbor/shark-task-manager/internal/repository/epic"
	"github.com/jwwelbor/shark-task-manager/internal/repository/feature"
	"github.com/jwwelbor/shark-task-manager/internal/repository/question"
	"github.com/jwwelbor/shark-task-manager/internal/repository/sprint"
	"github.com/jwwelbor/shark-task-manager/internal/repository/task"
	"github.com/jwwelbor/shark-task-manager/internal/repository/techdebt"
	"github.com/jwwelbor/shark-task-manager/internal/test"
	"github.com/jwwelbor/shark-task-manager/internal/workflow"
	"github.com/stretchr/testify/require"
)

type txServiceCase struct {
	name      string
	seedAndTx func(t *testing.T, ctx context.Context, db *repository.DB, entitySvc *EntityService, wf *workflow.Service, idx SearchIndexer) txServiceTarget
}

type txServiceTarget struct {
	key        string
	target     string
	wantFrom   string
	transition func(tx *sql.Tx) (*TransitionResult, []func(), error)
	readStatus func(ctx context.Context) (string, error)
}

func newTypedTxTestEnv(t *testing.T) (context.Context, *repository.DB, *EntityService, *workflow.Service) {
	t.Helper()
	config.ClearWorkflowCache()
	t.Cleanup(config.ClearWorkflowCache)
	wf := workflow.NewService(t.TempDir())
	raw := test.NewIsolatedTestDB(t)
	raw.SetMaxOpenConns(1)
	db := repository.NewDB(raw)
	entitySvc := NewEntityService(wf)
	entitySvc.SetHistoryRepo(repository.NewEntityHistoryRepository(db))
	entitySvc.SetNoteRepo(repository.NewEntityNoteRepository(db))
	return context.Background(), db, entitySvc, wf
}

func runTxServiceCase(t *testing.T, tc txServiceCase) {
	t.Helper()
	ctx, db, entitySvc, wf := newTypedTxTestEnv(t)
	indexer := repository.NewSearchRepository(db)
	target := tc.seedAndTx(t, ctx, db, entitySvc, wf, indexer)

	_, _, err := target.transition(nil)
	require.Error(t, err)

	tx, err := db.BeginTxContext(ctx)
	require.NoError(t, err)
	defer func() { _ = tx.Rollback() }()

	res, hooks, err := target.transition(tx)
	require.NoError(t, err)
	require.True(t, res.Transitioned)
	require.Equal(t, target.wantFrom, res.FromStatus)
	require.Equal(t, target.target, res.ToStatus)
	require.NoError(t, tx.Commit())

	for _, fn := range hooks {
		if fn != nil {
			fn()
		}
	}

	got, err := target.readStatus(ctx)
	require.NoError(t, err)
	require.Equal(t, target.target, got)
}

func TestBlk3_TypedServicesTransitionStatusWithTx_RealSQLiteMaxOpenConns1(t *testing.T) {
	cases := []txServiceCase{
		epicTxCase(),
		bugTxCase(),
		changeCardTxCase(),
		techDebtTxCase(),
		questionTxCase(),
		sprintTxCase(),
		taskTxCase(),
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			runTxServiceCase(t, tc)
		})
	}
}

func TestBlk3_QuestionAndSprintTransitionStatusWithTx_Guards(t *testing.T) {
	ctx, db, entitySvc, wf := newTypedTxTestEnv(t)
	qRepo := question.NewQuestionRepository(db)
	q := &models.Question{BaseEntity: models.BaseEntity{Key: "Q081", Title: "Policy guard"}, Status: models.QuestionStatusDraft, Summary: "sum", Requester: "dev"}
	require.NoError(t, qRepo.Create(ctx, q))

	qSvc, err := NewQuestionService(qRepo)
	require.NoError(t, err)
	_, _, err = qSvc.TransitionStatusWithTx(ctx, &sql.Tx{}, q.Key, "answering", TransitionOptions{})
	require.Error(t, err)

	qSvc.SetEntityTransitioner(entitySvc, NewQuestionRepositoryAdapter(qRepo))
	tx, err := db.BeginTxContext(ctx)
	require.NoError(t, err)
	defer func() { _ = tx.Rollback() }()

	_, _, err = qSvc.TransitionStatusWithTx(ctx, tx, q.Key, "open", TransitionOptions{})
	require.Error(t, err)
	require.Contains(t, err.Error(), "open")
	_ = tx.Rollback()

	sRepo := sprint.NewSprintRepository(db)
	sSvc := NewSprintService(sRepo, wf, nil, nil, nil, db)
	tx2, err := db.BeginTxContext(ctx)
	require.NoError(t, err)
	defer func() { _ = tx2.Rollback() }()
	_, _, err = sSvc.TransitionStatusWithTx(ctx, tx2, "S081", "active", TransitionOptions{})
	require.Error(t, err)
	require.Contains(t, err.Error(), "EnableWorkflowDispatch")
}

func epicTxCase() txServiceCase {
	return txServiceCase{
		name: "epic",
		seedAndTx: func(t *testing.T, ctx context.Context, db *repository.DB, entitySvc *EntityService, _ *workflow.Service, idx SearchIndexer) txServiceTarget {
			eRepo := epic.NewEpicRepository(db)
			fRepo := feature.NewFeatureRepository(db)
			tRepo := task.NewTaskRepository(db)
			e := &models.Epic{BaseEntity: models.BaseEntity{Key: "E81", Title: "Epic tx"}, Status: models.EpicStatusDraft, Priority: models.PriorityMedium}
			require.NoError(t, eRepo.Create(ctx, e))
			svc := NewEpicService(eRepo, entitySvc, NewEpicRepositoryAdapter(eRepo), fRepo, tRepo)
			svc.SetSearchIndexer(idx)
			return txServiceTarget{
				key: e.Key, target: "assessment", wantFrom: "draft",
				transition: func(tx *sql.Tx) (*TransitionResult, []func(), error) {
					return svc.TransitionStatusWithTx(ctx, tx, e.Key, "assessment", TransitionOptions{})
				},
				readStatus: func(ctx context.Context) (string, error) {
					v, err := eRepo.GetByKey(ctx, e.Key)
					if err != nil {
						return "", err
					}
					return string(v.Status), nil
				},
			}
		},
	}
}

func bugTxCase() txServiceCase {
	return txServiceCase{
		name: "bug",
		seedAndTx: func(t *testing.T, ctx context.Context, db *repository.DB, entitySvc *EntityService, _ *workflow.Service, idx SearchIndexer) txServiceTarget {
			bRepo := bug.NewBugRepository(db)
			b := &models.Bug{BaseEntity: models.BaseEntity{Key: "B081", Title: "Bug tx"}, Status: "draft", Severity: models.BugSeverityMedium}
			require.NoError(t, bRepo.Create(ctx, b))
			svc := NewBugService(bRepo, entitySvc, NewBugRepositoryAdapter(bRepo), nil, nil, nil, ".", nil)
			svc.SetSearchIndexer(idx)
			return txServiceTarget{
				key: b.Key, target: "on_hold", wantFrom: "draft",
				transition: func(tx *sql.Tx) (*TransitionResult, []func(), error) {
					return svc.TransitionStatusWithTx(ctx, tx, b.Key, "on_hold", TransitionOptions{})
				},
				readStatus: func(ctx context.Context) (string, error) {
					v, err := bRepo.GetByKey(ctx, b.Key)
					if err != nil {
						return "", err
					}
					return string(v.Status), nil
				},
			}
		},
	}
}

func changeCardTxCase() txServiceCase {
	return txServiceCase{
		name: "change_card",
		seedAndTx: func(t *testing.T, ctx context.Context, db *repository.DB, entitySvc *EntityService, _ *workflow.Service, idx SearchIndexer) txServiceTarget {
			ccRepo := changecard.NewChangeCardRepository(db)
			cc := &models.ChangeCard{BaseEntity: models.BaseEntity{Key: "CC-081", Title: "CC tx"}, Status: "draft", Priority: 5}
			require.NoError(t, ccRepo.Create(ctx, cc))
			svc := NewChangeCardService(ccRepo, entitySvc, NewChangeCardRepositoryAdapter(ccRepo), nil, nil, ".")
			svc.SetSearchIndexer(idx)
			return txServiceTarget{
				key: cc.Key, target: "on_hold", wantFrom: "draft",
				transition: func(tx *sql.Tx) (*TransitionResult, []func(), error) {
					return svc.TransitionStatusWithTx(ctx, tx, cc.Key, "on_hold", TransitionOptions{})
				},
				readStatus: func(ctx context.Context) (string, error) {
					v, err := ccRepo.GetByKey(ctx, cc.Key)
					if err != nil {
						return "", err
					}
					return string(v.Status), nil
				},
			}
		},
	}
}

func techDebtTxCase() txServiceCase {
	return txServiceCase{
		name: "tech_debt",
		seedAndTx: func(t *testing.T, ctx context.Context, db *repository.DB, entitySvc *EntityService, _ *workflow.Service, idx SearchIndexer) txServiceTarget {
			tdRepo := techdebt.NewTechDebtRepository(db)
			td := &models.TechDebt{
				BaseEntity: models.BaseEntity{Key: "TD-081", Title: "TD tx"},
				Status:     "identified", Category: models.TechDebtCategoryCodeQuality, Severity: models.TechDebtSeverityMedium,
			}
			require.NoError(t, tdRepo.Create(ctx, td))
			svc := NewTechDebtService(tdRepo, entitySvc, NewTechDebtRepositoryAdapter(tdRepo), ".", nil)
			svc.SetSearchIndexer(idx)
			return txServiceTarget{
				key: td.Key, target: "wont_fix", wantFrom: "identified",
				transition: func(tx *sql.Tx) (*TransitionResult, []func(), error) {
					return svc.TransitionStatusWithTx(ctx, tx, td.Key, "wont_fix", TransitionOptions{})
				},
				readStatus: func(ctx context.Context) (string, error) {
					v, err := tdRepo.GetByKey(ctx, td.Key)
					if err != nil {
						return "", err
					}
					return string(v.Status), nil
				},
			}
		},
	}
}

func questionTxCase() txServiceCase {
	return txServiceCase{
		name: "question",
		seedAndTx: func(t *testing.T, ctx context.Context, db *repository.DB, entitySvc *EntityService, _ *workflow.Service, idx SearchIndexer) txServiceTarget {
			qRepo := question.NewQuestionRepository(db)
			q := &models.Question{BaseEntity: models.BaseEntity{Key: "Q082", Title: "Q tx"}, Status: models.QuestionStatusOpen, Summary: "sum", Requester: "dev"}
			require.NoError(t, qRepo.Create(ctx, q))
			svc, err := NewQuestionService(qRepo)
			require.NoError(t, err)
			svc.SetEntityTransitioner(entitySvc, NewQuestionRepositoryAdapter(qRepo))
			svc.SetSearchIndexer(idx)
			return txServiceTarget{
				key: q.Key, target: "answering", wantFrom: "open",
				transition: func(tx *sql.Tx) (*TransitionResult, []func(), error) {
					return svc.TransitionStatusWithTx(ctx, tx, q.Key, "answering", TransitionOptions{})
				},
				readStatus: func(ctx context.Context) (string, error) {
					v, err := qRepo.GetByKey(ctx, q.Key)
					if err != nil {
						return "", err
					}
					return string(v.Status), nil
				},
			}
		},
	}
}

func sprintTxCase() txServiceCase {
	return txServiceCase{
		name: "sprint",
		seedAndTx: func(t *testing.T, ctx context.Context, db *repository.DB, entitySvc *EntityService, wf *workflow.Service, _ SearchIndexer) txServiceTarget {
			sRepo := sprint.NewSprintRepository(db)
			s := &models.Sprint{
				Key: "S081", Name: "Sprint tx", StartDate: time.Now().UTC(), EndDate: time.Now().UTC().Add(24 * time.Hour), Status: "planning",
			}
			require.NoError(t, sRepo.Create(ctx, s))
			svc := NewSprintService(sRepo, wf, nil, nil, nil, db)
			svc.EnableWorkflowDispatch(entitySvc, NewSprintRepositoryAdapter(sRepo))
			return txServiceTarget{
				key: s.Key, target: "active", wantFrom: "planning",
				transition: func(tx *sql.Tx) (*TransitionResult, []func(), error) {
					return svc.TransitionStatusWithTx(ctx, tx, s.Key, "active", TransitionOptions{})
				},
				readStatus: func(ctx context.Context) (string, error) {
					v, err := sRepo.GetByKey(ctx, s.Key)
					if err != nil {
						return "", err
					}
					return string(v.Status), nil
				},
			}
		},
	}
}

func taskTxCase() txServiceCase {
	return txServiceCase{
		name: "task",
		seedAndTx: func(t *testing.T, ctx context.Context, db *repository.DB, entitySvc *EntityService, wf *workflow.Service, idx SearchIndexer) txServiceTarget {
			eRepo, fRepo, tRepo := epic.NewEpicRepository(db), feature.NewFeatureRepository(db), task.NewTaskRepository(db)
			e := &models.Epic{BaseEntity: models.BaseEntity{Key: "E82", Title: "Epic"}, Status: models.EpicStatusActive, Priority: models.PriorityMedium}
			require.NoError(t, eRepo.Create(ctx, e))
			f := &models.Feature{BaseEntity: models.BaseEntity{Key: "E82-F01", Title: "Feature"}, EpicID: e.ID, Status: models.FeatureStatusActive}
			require.NoError(t, fRepo.Create(ctx, f))
			tk := &models.Task{BaseEntity: models.BaseEntity{Key: "T-E82-F01-001", Title: "Task tx"}, FeatureID: f.ID, Status: "draft", Priority: 5}
			require.NoError(t, tRepo.Create(ctx, tk))
			svc := NewTaskService(tRepo, entitySvc, nil)
			svc.SetAggregateMutationCoordinator(NewAggregateMutationCoordinator(repository.NewProgressMutationRepository(), wf))
			svc.SetSearchIndexer(idx)
			return txServiceTarget{
				key: tk.Key, target: "development", wantFrom: "draft",
				transition: func(tx *sql.Tx) (*TransitionResult, []func(), error) {
					return svc.TransitionStatusWithTx(ctx, tx, tk.Key, "development", TransitionOptions{})
				},
				readStatus: func(ctx context.Context) (string, error) {
					v, err := tRepo.GetByKey(ctx, tk.Key)
					if err != nil {
						return "", err
					}
					return string(v.Status), nil
				},
			}
		},
	}
}
