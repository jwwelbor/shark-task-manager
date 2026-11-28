package services

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/jwwelbor/shark-task-manager/internal/config"
	cfgworkflow "github.com/jwwelbor/shark-task-manager/internal/config/workflow"
	"github.com/jwwelbor/shark-task-manager/internal/models"
	"github.com/jwwelbor/shark-task-manager/internal/workflow"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// resumeWorkflowYAML has three parking steps, aliases on a workable and a
// parking step, and a terminal step.
const resumeWorkflowYAML = `
version: "1.0"
start: alpha
steps:
  alpha: {phase: planning, outcomes: {pass: build, fail: alpha, blocked: blocked}}
  build: {phase: development, aliases: [coding], outcomes: {pass: review, fail: alpha, blocked: blocked}}
  review: {phase: review, outcomes: {pass: done, fail: build, blocked: blocked}}
  blocked: {phase: blocked, parking: true, action: pause, aliases: [stuck]}
  on_hold: {phase: paused, parking: true, action: pause}
  waiting: {phase: paused, parking: true, action: pause}
  done: {phase: done, terminal: true}
`

type resumeEntityRepo struct {
	noopEntityRepo
	err    error
	absent bool
	reads  []string
}

func (r *resumeEntityRepo) GetByKey(_ context.Context, key string) (models.Entity, error) {
	r.reads = append(r.reads, key)
	if r.err != nil || r.absent {
		return nil, r.err
	}
	return &models.Task{BaseEntity: models.BaseEntity{ID: 42, Key: key}}, nil
}

type resumeFixture struct {
	repo         *resumeEntityRepo
	historyReads []int64
	rows         []*models.EntityHistory
	historyErr   error
	service      *ParkingResumeService
}

func newResumeFixture(t *testing.T, wf *config.WorkflowConfig) *resumeFixture {
	t.Helper()
	f := &resumeFixture{repo: &resumeEntityRepo{}}
	registry := NewEntityRegistry()
	registry.Register(models.EntityTypeTask, f.repo)
	reader := &MockEntityHistoryQuerier{ListByEntityFunc: func(_ context.Context, entityType models.EntityType, id int64) ([]*models.EntityHistory, error) {
		assert.Equal(t, models.EntityTypeTask, entityType)
		f.historyReads = append(f.historyReads, id)
		return f.rows, f.historyErr
	}}
	root := workflow.NewServiceFromMultiLevel(&config.MultiLevelWorkflow{Task: wf})
	f.service = NewParkingResumeService(root, registry, reader)
	return f
}

func resumeWorkflow(t *testing.T) *config.WorkflowConfig {
	t.Helper()
	wf, err := cfgworkflow.ParseWorkflowYAMLBytes([]byte(resumeWorkflowYAML), "test:resume.yaml")
	require.NoError(t, err)
	return wf
}

// resumeRow is one history row; an empty from is stored as NULL.
func resumeRow(id int64, from, to string) *models.EntityHistory {
	row := &models.EntityHistory{ID: id, ToStatus: to, ChangedAt: time.Unix(id, 0)}
	if from != "" {
		row.FromStatus = &from
	}
	return row
}

func resumeInfo(current string) *NextStatusInfo {
	info := &NextStatusInfo{EntityType: models.EntityTypeTask, EntityKey: "T-E01-F01-001", CurrentStatus: current}
	for _, target := range []string{"alpha", "build", "review"} {
		info.AvailableTransitions = append(info.AvailableTransitions, TransitionInfoWithAction{
			TransitionInfo: workflow.TransitionInfo{TargetStatus: target},
		})
	}
	return info
}

// A1, A3: the resolver walks from_status back to the step the entity was parked
// from.
func TestParkingResume_A1_A3_ReturnsOrigin(t *testing.T) {
	skewed := resumeRow(2, "review", "blocked")
	skewed.ChangedAt = time.Unix(0, 0) // newest by id, oldest by wall clock
	cases := []struct {
		name, current, want string
		rows                []*models.EntityHistory
	}{
		{"single_park", "blocked", "review", []*models.EntityHistory{
			resumeRow(1, "build", "review"), resumeRow(2, "review", "blocked")}},
		{"two_chained_parks", "on_hold", "review", []*models.EntityHistory{
			resumeRow(2, "blocked", "on_hold"), resumeRow(1, "review", "blocked")}},
		{"three_chained_parks", "waiting", "review", []*models.EntityHistory{
			resumeRow(1, "review", "blocked"), resumeRow(3, "on_hold", "waiting"), resumeRow(2, "blocked", "on_hold")}},
		{"aliases_in_from_and_to", "on_hold", "build", []*models.EntityHistory{
			resumeRow(2, "stuck", "on_hold"), resumeRow(1, "coding", "STUCK")}},
		{"alias_current_status", "stuck", "build", []*models.EntityHistory{resumeRow(1, "build", "blocked")}},
		{"newest_by_id_not_changed_at", "blocked", "review", []*models.EntityHistory{
			resumeRow(1, "build", "blocked"), skewed}},
		{"from_status_without_a_to_row", "blocked", "review", []*models.EntityHistory{
			resumeRow(1, "review", "blocked")}},
		{"from_status_not_latest_workable_to_status", "blocked", "review", []*models.EntityHistory{
			resumeRow(1, "alpha", "build"), resumeRow(2, "review", "blocked")}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			f := newResumeFixture(t, resumeWorkflow(t))
			f.rows = tc.rows
			got, err := f.service.DefaultAdvanceTarget(context.Background(), resumeInfo(tc.current))
			require.NoError(t, err)
			assert.Equal(t, tc.want, got)
			assert.Equal(t, []string{"T-E01-F01-001"}, f.repo.reads)
			assert.Equal(t, []int64{42}, f.historyReads)
		})
	}
}

func assertUnresolved(t *testing.T, target string, err error, current, cause string) {
	t.Helper()
	require.Error(t, err)
	assert.Empty(t, target)
	assert.ErrorIs(t, err, ErrParkingResumeUnresolved)
	for _, fragment := range []string{
		"T-E01-F01-001", "\"" + current + "\"", cause, "shark status history T-E01-F01-001",
		"shark status set T-E01-F01-001 <status> --reason \"<why>\"",
	} {
		assert.Contains(t, err.Error(), fragment)
	}
}

// A2: unusable history is an error, never a fallback to the sorted list.
func TestParkingResume_A2_HistoryErrors(t *testing.T) {
	cases := []struct {
		name, current, cause string
		rows                 []*models.EntityHistory
	}{
		{"no_rows", "blocked", "no earlier step", nil},
		{"newest_differs", "blocked", "does not match", []*models.EntityHistory{
			resumeRow(1, "review", "blocked"), resumeRow(2, "blocked", "build")}},
		{"broken_chain", "on_hold", "does not match", []*models.EntityHistory{
			resumeRow(1, "review", "build"), resumeRow(2, "blocked", "on_hold")}},
		{"null_from", "blocked", "no previous status", []*models.EntityHistory{resumeRow(1, "", "blocked")}},
		{"only_parking_origins", "on_hold", "no earlier step", []*models.EntityHistory{
			resumeRow(1, "waiting", "blocked"), resumeRow(2, "blocked", "on_hold")}},
		{"terminal_origin", "blocked", "cannot be resumed", []*models.EntityHistory{resumeRow(1, "done", "blocked")}},
		{"undefined_origin", "blocked", "cannot be resumed", []*models.EntityHistory{resumeRow(1, "ghost", "blocked")}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			f := newResumeFixture(t, resumeWorkflow(t))
			f.rows = tc.rows
			target, err := f.service.DefaultAdvanceTarget(context.Background(), resumeInfo(tc.current))
			assertUnresolved(t, target, err, tc.current, tc.cause)
		})
	}
}

func TestParkingResume_A2_ReadErrors(t *testing.T) {
	cause := errors.New("read failed")
	cases := []struct {
		name, message string
		arrange       func(*resumeFixture, *NextStatusInfo)
		wraps         bool
	}{
		{"entity_read_error", "read failed", func(f *resumeFixture, _ *NextStatusInfo) { f.repo.err = cause }, true},
		{"entity_absent", "entity not found", func(f *resumeFixture, _ *NextStatusInfo) { f.repo.absent = true }, false},
		{"history_read_error", "read failed", func(f *resumeFixture, _ *NextStatusInfo) { f.historyErr = cause }, true},
		{"unregistered_type", "no repository registered", func(_ *resumeFixture, i *NextStatusInfo) { i.EntityType = models.EntityTypeBug }, false},
		{"no_history_reader", "no history reader", func(f *resumeFixture, _ *NextStatusInfo) { f.service.history = nil }, false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			wf := resumeWorkflow(t)
			f := newResumeFixture(t, wf)
			info := resumeInfo("blocked")
			tc.arrange(f, info)
			if info.EntityType == models.EntityTypeBug {
				f.service.workflowSvc = workflow.NewServiceFromMultiLevel(&config.MultiLevelWorkflow{Bug: wf})
			}
			target, err := f.service.DefaultAdvanceTarget(context.Background(), info)
			assertUnresolved(t, target, err, "blocked", tc.message)
			if tc.wraps {
				assert.ErrorIs(t, err, cause)
			}
		})
	}
}

func TestParkingResume_A2_MissingIdentity(t *testing.T) {
	for name, strip := range map[string]func(*NextStatusInfo){
		"no entity type": func(i *NextStatusInfo) { i.EntityType = "" },
		"no entity key":  func(i *NextStatusInfo) { i.EntityKey = "" },
	} {
		t.Run(name, func(t *testing.T) {
			f := newResumeFixture(t, resumeWorkflow(t))
			info := resumeInfo("blocked")
			strip(info)
			target, err := f.service.DefaultAdvanceTarget(context.Background(), info)
			require.ErrorIs(t, err, ErrParkingResumeUnresolved)
			assert.Empty(t, target)
			assert.Contains(t, err.Error(), name)
			assert.Contains(t, err.Error(), "shark status set")
			assert.Empty(t, f.repo.reads)
		})
	}
}

// A2: a call without next-status info is an error, not a panic.
func TestParkingResume_A2_NilInfoIsAnError(t *testing.T) {
	f := newResumeFixture(t, resumeWorkflow(t))
	var target string
	var err error
	require.NotPanics(t, func() { target, err = f.service.DefaultAdvanceTarget(context.Background(), nil) })
	require.EqualError(t, err, "no next-status info")
	assert.Empty(t, target)
	assert.Empty(t, f.repo.reads)
	assert.Empty(t, f.historyReads)
}

// A4: the exported default pick reports the first transition or why it cannot.
func TestParkingResume_A4_FirstTransitionTarget(t *testing.T) {
	empty := resumeInfo("build")
	empty.AvailableTransitions = nil
	cases := map[string]struct {
		info           *NextStatusInfo
		want, wantFail string
	}{
		"first_listed":   {resumeInfo("build"), "alpha", ""},
		"nil_info":       {nil, "", "no next-status info"},
		"no_transitions": {empty, "", `no transitions available from status "build"`},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			got, err := FirstTransitionTarget(tc.info)
			assert.Equal(t, tc.want, got)
			if tc.wantFail == "" {
				assert.NoError(t, err)
				return
			}
			assert.EqualError(t, err, tc.wantFail)
		})
	}
}

// A4: non-parking and legacy workflows keep the first transition without reads.
func TestParkingResume_A4_NonParkingReadsNothing(t *testing.T) {
	legacy := &config.WorkflowConfig{StatusFlow: map[string][]string{
		"blocked": {"alpha", "review"}, "alpha": {}, "review": {},
	}}
	cases := []struct {
		name, current string
		wf            *config.WorkflowConfig
	}{
		{"workable_step", "build", resumeWorkflow(t)},
		{"legacy_workflow_without_steps", "blocked", legacy},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			f := newResumeFixture(t, tc.wf)
			target, err := f.service.DefaultAdvanceTarget(context.Background(), resumeInfo(tc.current))
			require.NoError(t, err)
			assert.Equal(t, "alpha", target)
			assert.Empty(t, f.repo.reads)
			assert.Empty(t, f.historyReads)
		})
	}
}

func TestParkingResume_A4_NoTransitionsIsAnError(t *testing.T) {
	f := newResumeFixture(t, resumeWorkflow(t))
	info := resumeInfo("build")
	info.AvailableTransitions = nil
	target, err := f.service.DefaultAdvanceTarget(context.Background(), info)
	require.Error(t, err)
	assert.Empty(t, target)
}

// A nil pointer dependency fails at construction, not on the first resolution.
func TestNewParkingResumeService_NilDependencyPanics(t *testing.T) {
	root := &workflow.Service{}
	registry := &EntityRegistry{}
	assert.PanicsWithValue(t, "ParkingResumeService requires a non-nil workflow.Service",
		func() { NewParkingResumeService(nil, registry, nil) })
	assert.PanicsWithValue(t, "ParkingResumeService requires a non-nil EntityRegistry",
		func() { NewParkingResumeService(root, nil, nil) })
	assert.NotPanics(t, func() { NewParkingResumeService(root, registry, nil) })
}
