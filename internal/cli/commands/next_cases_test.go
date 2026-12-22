package commands

import (
	"context"
	"errors"
	"testing"

	"github.com/jwwelbor/shark-task-manager/internal/config/action"
	"github.com/jwwelbor/shark-task-manager/internal/services"
	"github.com/jwwelbor/shark-task-manager/internal/templates"
	"github.com/jwwelbor/shark-task-manager/internal/workflow"
	"github.com/stretchr/testify/require"
)

// Fixtures for the tests in next_test.go.

var forwardTransitions = []services.TransitionInfoWithAction{
	{TransitionInfo: workflow.TransitionInfo{TargetStatus: "code_review"}},
	{TransitionInfo: workflow.TransitionInfo{TargetStatus: "blocked"}},
}

var cascadeGuardCases = []struct {
	name          string
	childrenState services.PlanHierarchyChildrenState
	transitioner  *failingCascadeTransitioner
	wantAction    string
	wantErrField  string // substring of resp.Error; "" means must be empty
	wantErr       bool   // hard error returned from resolveNext
}{
	{
		name:          "childless parent pauses without error",
		childrenState: services.PlanHierarchyChildrenState{TotalChildren: 0, NonTerminalChildren: 0},
		transitioner:  &failingCascadeTransitioner{transitions: forwardTransitions},
		wantAction:    "pause",
	},
	{
		name:          "non-terminal children but none dispatchable pauses",
		childrenState: services.PlanHierarchyChildrenState{TotalChildren: 3, NonTerminalChildren: 2},
		transitioner:  &failingCascadeTransitioner{transitions: forwardTransitions},
		wantAction:    "pause",
	},
	{
		name:          "all terminal but no forward transition pauses with error",
		childrenState: services.PlanHierarchyChildrenState{TotalChildren: 3, NonTerminalChildren: 0},
		transitioner:  &failingCascadeTransitioner{transitions: nil},
		wantAction:    "pause",
		wantErrField:  "no forward transition",
	},
	{
		name:          "transition failure propagates as hard error",
		childrenState: services.PlanHierarchyChildrenState{TotalChildren: 3, NonTerminalChildren: 0},
		transitioner: &failingCascadeTransitioner{
			transitions:   forwardTransitions,
			transitionErr: errors.New("simulated transition failure"),
		},
		wantErr: true,
	},
}

var dispatchPrompts = []string{
	"epic/assessment.md",
	"epic/decomposition.md",
	"epic/design.md",
	"epic/feature_review.md",
	"epic/refinement.md",
	"epic/research.md",
	"feature/assessment.md",
	"feature/approval.md",
	"feature/code_review.md",
	"feature/qa.md",
	"feature/research.md",
	"feature/specification.md",
	"feature/task_generation.md",
	"feature/task_review.md",
	"feature/test_planning.md",
	"task/development.md",
	"bug/development.md",
	"change/development.md",
	"tech_debt/identified.md",
	"tech_debt/in_progress.md",
	"tech_debt/triaged.md",
	"sprint/planning.md",
	"sprint/active.md",
	"sprint/closing.md",
}

var workflowStateCommands = []string{
	"shark status advance",
	"shark status set",
	"shark task next-status",
	"shark task set-status",
	"shark feature next-status",
	"shark epic next-status",
	"shark claim",
	"shark heartbeat",
	"shark release",
}

// cascadeParentActions cascades while active and dispatches a reviewer afterwards.
var cascadeParentActions = &action.MockActionService{
	GetStatusActionPopulatedFunc: func(ctx context.Context, status string, vars map[string]string) (*action.PopulatedAction, error) {
		switch status {
		case "active":
			return &action.PopulatedAction{
				Action:      "cascade",
				Instruction: "delegate child work",
			}, nil
		case "code_review":
			return &action.PopulatedAction{
				Action:      "spawn_agent",
				AgentType:   "tech-lead",
				Provider:    "anthropic",
				Model:       "sonnet",
				Instruction: "review completed feature E03-F02",
			}, nil
		default:
			return nil, nil
		}
	},
}

// assessmentDispatchCache resolves a feature in assessment with the shipped prompt.
func assessmentDispatchCache(t *testing.T, renderer *templates.OrchestratorRenderer, vars map[string]string) *nextAdapterCache {
	t.Helper()
	actionSvc := &action.MockActionService{
		GetStatusActionPopulatedFunc: func(ctx context.Context, status string, gotVars map[string]string) (*action.PopulatedAction, error) {
			require.Equal(t, "assessment", status)
			rendered, err := renderer.Render("feature/assessment.md", gotVars)
			require.NoError(t, err)
			return &action.PopulatedAction{
				Action:      "spawn_agent",
				AgentType:   "researcher",
				Provider:    "anthropic",
				Model:       "haiku",
				Instruction: rendered,
			}, nil
		},
	}

	return &nextAdapterCache{
		entries: map[string]*nextAdapters{
			"feature": {
				transitioner: fixedNextTransitioner{info: &services.NextStatusInfo{
					CurrentStatus: "assessment",
					IsTerminal:    false,
					AvailableTransitions: []services.TransitionInfoWithAction{
						{TransitionInfo: workflow.TransitionInfo{TargetStatus: "research"}},
					},
				}},
				generator: fixedNextPlaceholders{vars: vars},
				actionSvc: actionSvc,
			},
		},
		actionSvcRoot: actionSvc,
	}
}
