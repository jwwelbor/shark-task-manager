package runner

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/jwwelbor/shark-task-manager/internal/config"
	"github.com/jwwelbor/shark-task-manager/internal/gatepersist"
	"github.com/jwwelbor/shark-task-manager/internal/models"
	"github.com/jwwelbor/shark-task-manager/internal/services"
	"github.com/jwwelbor/shark-task-manager/internal/workflow"
)

const b117RunKey = "T-E01-F01-002"

// b117RunRoutes is the approved C04 fixture: a task whose development step is
// a worker step with a configured result contract, role map and the opaque
// verified outcome. b117LegacySuffix replaces the structured settings.
const b117RunRoutes = `
version: "1.0"
start: draft
steps:
  draft:
    phase: planning
    action: advance_status
    outcomes: {pass: development}
  development:
    phase: development
    action: spawn_agent
    agent: developer
    provider: anthropic
    model: sonnet
    prompt: "Develop {id}"
    outcomes: {pass: completed, fail: draft, blocked: blocked, on_hold: on_hold, verified: completed}
%s  completed:
    phase: done
    action: archive
    terminal: true
  blocked:
    phase: blocked
    action: pause
    parking: true
  on_hold:
    phase: paused
    action: pause
    parking: true
`

const b117StructuredStep = `    result_contract: gate_result_v1
    outcome_roles: {pass: success, fail: route_rework, blocked: blocked, on_hold: hold, verified: success}
`

var errB117PrerequisiteRead = errors.New("B117 injected prerequisite read failure")

// b117World is the persisted task and its counters. It is the lowest mock seam
// under the ordinary TaskService: a repository that serves the task and its
// prerequisite and fails the Nth prerequisite read.
type b117World struct {
	services.TaskRepository // any other repository call is unexpected and panics
	status                  string
	prerequisite            string
	failFromRead            int
	reads                   int
	legacyWrites            []string
	gateWrites              int
	dispatches              []DispatchInput
}

func (w *b117World) GetByKey(_ context.Context, key string) (*models.Task, error) {
	return &models.Task{BaseEntity: models.BaseEntity{Key: key}, Status: models.TaskStatus(w.status)}, nil
}

func (w *b117World) GetTaskDependencies(context.Context, string) ([]*models.Task, error) {
	w.reads++
	if w.failFromRead > 0 && w.reads >= w.failFromRead {
		return nil, errB117PrerequisiteRead
	}
	return []*models.Task{{BaseEntity: models.BaseEntity{Key: "T-E01-F01-001"}, Status: models.TaskStatus(w.prerequisite)}}, nil
}

// b117Transitioner is the production task adapter for lookups; writes only count.
type b117Transitioner struct {
	*services.TaskService
	world *b117World
}

func (a b117Transitioner) TransitionStatus(_ context.Context, _, target string, _ services.TransitionOptions) (*services.TransitionResult, error) {
	a.world.legacyWrites = append(a.world.legacyWrites, target)
	a.world.status = target
	return &services.TransitionResult{ToStatus: target, Transitioned: true}, nil
}

// Gate coordinator seams.
func (w *b117World) Transition(_ context.Context, _ models.EntityType, _, target, _, _ string, _ gatepersist.TransitionGuard) (string, bool, error) {
	from := w.status
	w.status, w.gateWrites = target, w.gateWrites+1
	return from, true, nil
}

func (w *b117World) CurrentStatus(context.Context, models.EntityType, string) (string, error) {
	return w.status, nil
}

func (w *b117World) ResolveEntityID(_ context.Context, entityType models.EntityType, key string) (int64, error) {
	return fakeEntityID(entityType, key), nil
}

func b117WorkflowRoot(t *testing.T, structured bool) string {
	t.Helper()
	root := t.TempDir()
	directory := filepath.Join(root, "workflow")
	require.NoError(t, os.Mkdir(directory, 0o700))
	step := ""
	if structured {
		step = b117StructuredStep
	}
	routes := []byte(fmt.Sprintf(b117RunRoutes, step))
	require.NoError(t, os.WriteFile(filepath.Join(directory, "task.yaml"), routes, 0o600))
	require.NoError(t, os.WriteFile(filepath.Join(root, ".sharkconfig.json"), []byte(`{"workflow_config": "workflow"}`), 0o600))
	config.ClearWorkflowCache()
	return root
}

type b117Run struct {
	world      *b117World
	controller *RunController
	reply      string
}

func b117NewRun(t *testing.T, structured bool, world *b117World, reply string) *b117Run {
	t.Helper()
	root := b117WorkflowRoot(t, structured)
	svc := services.NewTaskService(world, services.NewEntityService(workflow.NewService(root)), nil)
	notes := &fakeNoteWriter{}
	coordinator := gatepersist.NewCoordinator(
		notes, notes, fakeHistoryReader{},
		fakeStatusValidator{valid: map[string]bool{"development": true, "completed": true, "draft": true}},
		world, world, &fakeLeaseReleaser{}, world,
	)
	actionSvc := &MockActionService{
		GetStatusActionPopulatedFunc: func(_ context.Context, status string, _ map[string]string) (*config.PopulatedAction, error) {
			if status == "draft" {
				return &config.PopulatedAction{Action: config.ActionAdvanceStatus}, nil
			}
			return &config.PopulatedAction{Action: config.ActionSpawnAgent, AgentType: "developer", Provider: "anthropic", Model: "sonnet", Instruction: "do work"}, nil
		},
	}
	dispatcher := &MockDispatcher{DispatchFunc: func(_ context.Context, input DispatchInput) (*DispatchResult, error) {
		world.dispatches = append(world.dispatches, input)
		return &DispatchResult{ExitCode: 0, Stdout: reply}, nil
	}}
	controller, err := NewRunController(RunControllerDeps{
		Transitioner: b117Transitioner{TaskService: svc, world: world},
		ActionSvc:    actionSvc,
		WorkflowSvc:  workflow.NewService(root),
		Dispatchers:  map[string]AgentDispatcher{"anthropic": dispatcher},
		GateIngest:   &GateIngestDeps{Coordinator: coordinator},
	})
	require.NoError(t, err)
	return &b117Run{world: world, controller: controller, reply: reply}
}

func (r *b117Run) run(t *testing.T, runID string) *RunResult {
	t.Helper()
	result, err := r.controller.Run(context.Background(), b117RunKey, RunOptions{
		ProjectRoot: t.TempDir(), RunID: runID, SessionID: "s", EntityType: "task", Observability: obsEnabled(0),
	})
	require.NoError(t, err)
	return result
}
