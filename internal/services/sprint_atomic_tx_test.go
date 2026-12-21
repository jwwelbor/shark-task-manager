package services

import (
	"context"
	"testing"
	"time"

	"github.com/jwwelbor/shark-task-manager/internal/models"
	"github.com/jwwelbor/shark-task-manager/internal/repository"
	sprintrepo "github.com/jwwelbor/shark-task-manager/internal/repository/sprint"
	internaltesthelper "github.com/jwwelbor/shark-task-manager/internal/test"
	"github.com/jwwelbor/shark-task-manager/internal/workflow"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

type sprintTxFixture struct {
	svc  *SprintService
	repo *sprintrepo.SprintRepository
	db   *repository.DB
}

func newSprintTxFixture(t *testing.T) sprintTxFixture {
	t.Helper()
	sqlDB := internaltesthelper.NewIsolatedTestDB(t)
	db := repository.NewDB(sqlDB)
	repo := sprintrepo.NewSprintRepository(db)
	wf := workflow.NewService("")
	return sprintTxFixture{
		svc:  NewSprintService(repo, wf, nil, nil, nil, db),
		repo: repo,
		db:   db,
	}
}

func (f sprintTxFixture) seedSprint(t *testing.T, key, status string) *models.Sprint {
	t.Helper()
	start := time.Date(2026, 5, 1, 0, 0, 0, 0, time.UTC)
	s := &models.Sprint{
		Key:       key,
		Name:      "Sprint " + key,
		StartDate: start,
		EndDate:   start.AddDate(0, 0, 14),
		Status:    models.SprintStatus(status),
		Slug:      "sprint-" + key,
	}
	require.NoError(t, f.repo.Create(context.Background(), s))
	return s
}

func (f sprintTxFixture) seedTasks(t *testing.T, keys ...string) {
	t.Helper()
	ctx := context.Background()
	res, err := f.db.ExecContext(ctx, `INSERT INTO epics (key, title, status, priority) VALUES ('E01', 'Epic', 'active', 'medium')`)
	require.NoError(t, err)
	epicID, err := res.LastInsertId()
	require.NoError(t, err)

	res, err = f.db.ExecContext(ctx, `INSERT INTO features (epic_id, key, title, status) VALUES (?, 'E01-F01', 'Feature', 'active')`, epicID)
	require.NoError(t, err)
	featureID, err := res.LastInsertId()
	require.NoError(t, err)

	for _, key := range keys {
		_, err = f.db.ExecContext(ctx, `INSERT INTO tasks (feature_id, key, title, status, priority) VALUES (?, ?, ?, 'todo', 5)`, featureID, key, "Task "+key)
		require.NoError(t, err)
	}
}

func (f sprintTxFixture) seedAcceptedReview(t *testing.T, sprintID int64) {
	t.Helper()
	_, err := f.db.ExecContext(context.Background(),
		`INSERT INTO sprint_goal_reviews (sprint_id, goal, before_result, after_result, reviewer, outcome)
		 VALUES (?, 'Goal', 'before', 'after', 'owner', ?)`,
		sprintID, models.SprintGoalReviewAccepted)
	require.NoError(t, err)
}

func TestSprintService_AddEntityToSprint_ShiftRollsBackAtomicallyOnFailure(t *testing.T) {
	ctx := context.Background()
	f := newSprintTxFixture(t)
	s := f.seedSprint(t, "S001", "planning")
	f.seedTasks(t, "T-E01-F01-001", "T-E01-F01-002", "T-E01-F01-003")

	pos1, pos2 := 1, 2
	_, _, err := f.svc.AddEntityToSprint(ctx, AddEntityInput{SprintKey: "S001", EntityKey: "T-E01-F01-001", Position: &pos1})
	require.NoError(t, err)
	_, _, err = f.svc.AddEntityToSprint(ctx, AddEntityInput{SprintKey: "S001", EntityKey: "T-E01-F01-002", Position: &pos2})
	require.NoError(t, err)

	_, err = f.db.ExecContext(ctx, `
		CREATE TRIGGER fail_shift BEFORE UPDATE OF sprint_order ON sprint_assignments
		WHEN NEW.sprint_order = 3
		BEGIN
			SELECT RAISE(ABORT, 'injected shift failure');
		END`)
	require.NoError(t, err)

	_, _, err = f.svc.AddEntityToSprint(ctx, AddEntityInput{SprintKey: "S001", EntityKey: "T-E01-F01-003", Position: &pos1})
	require.Error(t, err)
	assert.Contains(t, err.Error(), "injected shift failure")

	ordered, err := f.repo.ListOrderedAssignments(ctx, s.ID)
	require.NoError(t, err)
	require.Len(t, ordered, 2, "failed shift must roll back inserted assignment")
	require.NotNil(t, ordered[0].SprintOrder)
	require.NotNil(t, ordered[1].SprintOrder)
	assert.Equal(t, 1, *ordered[0].SprintOrder)
	assert.Equal(t, 2, *ordered[1].SprintOrder)
}

func TestSprintService_AddEntityToSprint_ShiftCommitsAtomically(t *testing.T) {
	ctx := context.Background()
	f := newSprintTxFixture(t)
	s := f.seedSprint(t, "S001", "planning")
	f.seedTasks(t, "T-E01-F01-001", "T-E01-F01-002", "T-E01-F01-003")

	pos1, pos2 := 1, 2
	a1, _, err := f.svc.AddEntityToSprint(ctx, AddEntityInput{SprintKey: "S001", EntityKey: "T-E01-F01-001", Position: &pos1})
	require.NoError(t, err)
	a2, _, err := f.svc.AddEntityToSprint(ctx, AddEntityInput{SprintKey: "S001", EntityKey: "T-E01-F01-002", Position: &pos2})
	require.NoError(t, err)
	a3, _, err := f.svc.AddEntityToSprint(ctx, AddEntityInput{SprintKey: "S001", EntityKey: "T-E01-F01-003", Position: &pos1})
	require.NoError(t, err)

	ordered, err := f.repo.ListOrderedAssignments(ctx, s.ID)
	require.NoError(t, err)
	require.Len(t, ordered, 3)
	assert.Equal(t, []int64{a3.ID, a1.ID, a2.ID}, []int64{ordered[0].ID, ordered[1].ID, ordered[2].ID})
	assert.Equal(t, 1, *ordered[0].SprintOrder)
	assert.Equal(t, 2, *ordered[1].SprintOrder)
	assert.Equal(t, 3, *ordered[2].SprintOrder)
}

func TestSprintService_CloseSprintWithCarryover_RollsBackAutoCreatedSprint(t *testing.T) {
	ctx := context.Background()
	f := newSprintTxFixture(t)
	s := f.seedSprint(t, "S001", "active")
	f.seedTasks(t, "T-E01-F01-001")
	f.seedAcceptedReview(t, s.ID)

	_, _, err := f.svc.AddEntityToSprint(ctx, AddEntityInput{SprintKey: "S001", EntityKey: "T-E01-F01-001"})
	require.NoError(t, err)

	_, err = f.db.ExecContext(ctx, `
		CREATE TRIGGER fail_completion BEFORE INSERT ON sprint_completions
		BEGIN
			SELECT RAISE(ABORT, 'injected completion failure');
		END`)
	require.NoError(t, err)

	res, err := f.svc.CloseSprintWithCarryover(ctx, "S001", CarryoverNext)
	require.Error(t, err)
	assert.Nil(t, res)
	assert.Contains(t, err.Error(), "injected completion failure")

	sprints, err := f.repo.List(ctx, nil)
	require.NoError(t, err)
	require.Len(t, sprints, 1, "auto-created planning sprint must roll back on close failure")
	assert.Equal(t, "S001", sprints[0].Key)
	assert.Equal(t, models.SprintStatus("active"), sprints[0].Status)

	assignments, err := f.repo.ListAssignments(ctx, s.ID, nil)
	require.NoError(t, err)
	require.Len(t, assignments, 1, "reassignment must roll back on close failure")
}

func TestSprintService_CloseSprintWithCarryover_AutoCreateCommitsAtomically(t *testing.T) {
	ctx := context.Background()
	f := newSprintTxFixture(t)
	s := f.seedSprint(t, "S001", "active")
	f.seedTasks(t, "T-E01-F01-001")
	f.seedAcceptedReview(t, s.ID)

	_, _, err := f.svc.AddEntityToSprint(ctx, AddEntityInput{SprintKey: "S001", EntityKey: "T-E01-F01-001"})
	require.NoError(t, err)

	res, err := f.svc.CloseSprintWithCarryover(ctx, "S001", CarryoverNext)
	require.NoError(t, err)
	require.Equal(t, "S002", res.NextSprintKey)
	require.Equal(t, 1, res.CarriedOverCount)
	require.Equal(t, models.SprintStatus("completed"), res.Sprint.Status)

	next, err := f.repo.GetByKey(ctx, "S002")
	require.NoError(t, err)
	ordered, err := f.repo.ListOrderedAssignments(ctx, next.ID)
	require.NoError(t, err)
	require.Len(t, ordered, 1)
	require.NotNil(t, ordered[0].SprintOrder)
	assert.Equal(t, 1, *ordered[0].SprintOrder)
}

func TestSprintService_CloseSprintWithCarryover_AppendsToExistingPlanningSprint(t *testing.T) {
	ctx := context.Background()
	f := newSprintTxFixture(t)
	s1 := f.seedSprint(t, "S001", "active")
	s2 := f.seedSprint(t, "S002", "planning")
	f.seedTasks(t, "T-E01-F01-001", "T-E01-F01-002", "T-E01-F01-003")
	f.seedAcceptedReview(t, s1.ID)

	pos1 := 1
	a1, _, err := f.svc.AddEntityToSprint(ctx, AddEntityInput{SprintKey: "S002", EntityKey: "T-E01-F01-001", Position: &pos1})
	require.NoError(t, err)
	a2, _, err := f.svc.AddEntityToSprint(ctx, AddEntityInput{SprintKey: "S001", EntityKey: "T-E01-F01-002", Position: &pos1})
	require.NoError(t, err)
	pos2 := 2
	a3, _, err := f.svc.AddEntityToSprint(ctx, AddEntityInput{SprintKey: "S001", EntityKey: "T-E01-F01-003", Position: &pos2})
	require.NoError(t, err)

	res, err := f.svc.CloseSprintWithCarryover(ctx, "S001", CarryoverNext)
	require.NoError(t, err)
	require.Equal(t, "S002", res.NextSprintKey)
	require.Equal(t, 2, res.CarriedOverCount)

	ordered, err := f.repo.ListOrderedAssignments(ctx, s2.ID)
	require.NoError(t, err)
	require.Len(t, ordered, 3)
	for i, want := range []int64{a1.EntityID, a2.EntityID, a3.EntityID} {
		require.NotNil(t, ordered[i].SprintOrder)
		assert.Equal(t, i+1, *ordered[i].SprintOrder)
		assert.Equal(t, want, ordered[i].EntityID)
	}
}

type staticAdmissionReader struct{ evidence *SprintAdmissionEvidence }

func (r staticAdmissionReader) ReadSprintAdmissionEvidence(context.Context) (*SprintAdmissionEvidence, error) {
	return r.evidence, nil
}

func TestSprintService_AddEntityToSprint_OverrideRollsBackOnShiftFailure(t *testing.T) {
	ctx := context.Background()
	f := newSprintTxFixture(t)
	s := f.seedSprint(t, "S001", "planning")
	f.seedTasks(t, "T-E01-F01-001", "T-E01-F01-002")

	pos1 := 1
	a1, _, err := f.svc.AddEntityToSprint(ctx, AddEntityInput{SprintKey: "S001", EntityKey: "T-E01-F01-001", Position: &pos1})
	require.NoError(t, err)

	f.svc.SetAdmissionService(NewSprintAdmissionService(staticAdmissionReader{
		evidence: &SprintAdmissionEvidence{
			PortfolioEpicKey: "E99",
			Candidates:       map[string]SprintAdmissionCandidate{"T-E01-F01-002": {Key: "T-E01-F01-002", EpicKey: "E01"}},
		},
	}))
	_, err = f.db.ExecContext(ctx, `
		CREATE TRIGGER fail_shift_ovr BEFORE UPDATE OF sprint_order ON sprint_assignments
		WHEN NEW.sprint_order = 2
		BEGIN
			SELECT RAISE(ABORT, 'injected override shift failure');
		END`)
	require.NoError(t, err)

	_, _, err = f.svc.AddEntityToSprint(ctx, AddEntityInput{
		SprintKey: "S001", EntityKey: "T-E01-F01-002", Position: &pos1, OverrideReason: "urgent sprint priority override reason",
	})
	require.Error(t, err)
	assert.Contains(t, err.Error(), "injected override shift failure")

	ordered, err := f.repo.ListOrderedAssignments(ctx, s.ID)
	require.NoError(t, err)
	require.Len(t, ordered, 1)
	assert.Equal(t, a1.ID, ordered[0].ID)
	require.NotNil(t, ordered[0].SprintOrder)
	assert.Equal(t, 1, *ordered[0].SprintOrder)

	var overrideCount int
	require.NoError(t, f.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM sprint_admission_overrides`).Scan(&overrideCount))
	assert.Equal(t, 0, overrideCount)
}

func TestSprintRepository_GetLatestGoalReviewTx_NilTxReturnsError(t *testing.T) {
	f := newSprintTxFixture(t)
	s := f.seedSprint(t, "S001", "active")
	review, err := f.repo.GetLatestGoalReviewTx(context.Background(), nil, s.ID)
	require.Error(t, err)
	assert.Nil(t, review)
}
