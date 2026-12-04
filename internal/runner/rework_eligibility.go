// Which applied failure routes the run-local repeat guard observes (B092).

package runner

import (
	"slices"
	"strings"

	"github.com/jwwelbor/shark-task-manager/internal/config"
	"github.com/jwwelbor/shark-task-manager/internal/gateresult"
	"github.com/jwwelbor/shark-task-manager/internal/services"
	"github.com/jwwelbor/shark-task-manager/internal/workflow"
)

// legacyRouteRework is the stored role of an eligible route that declares none.
const legacyRouteRework = "legacy_route_rework"

// rolelessReworkLevels are the workflows whose undeclared back-routes count.
var rolelessReworkLevels = []string{
	workflow.LevelBug, workflow.LevelChange, workflow.LevelEpic,
	workflow.LevelFeature, workflow.LevelTask, workflow.LevelTechDebt,
}

// nonReworkOutcomes never count as rework when a route declares no role.
var nonReworkOutcomes = []string{"pass", blockedOutcome, "on_hold", "cancelled"}

// legacyReworkRole reports whether a legacy reply took a rework route, and the
// role to record for it. outcome is empty or held when the reply named none. A
// declared role decides alone; an undeclared one is judged from the route.
func (c *RunController) legacyReworkRole(level string, step *services.NextStatusInfo, outcome string, held bool, target string) (string, bool) {
	if outcome == "" || held {
		return "", false
	}
	if role, declared := step.OutcomeRoles[outcome]; declared {
		return string(role), role == gateresult.RoleRouteRework
	}
	flow := c.workflowSvc.ForLevel(level)
	if !rolelessRework(flow, step.CurrentStatus, outcome, target) {
		return "", false
	}
	return legacyRouteRework, true
}

// rolelessRework reports whether an undeclared outcome sends work backwards: to
// the source itself, or to a step that passes its way back to the source.
func rolelessRework(flow *workflow.Service, source, outcome, target string) bool {
	if !slices.Contains(rolelessReworkLevels, flow.GetLevel()) || slices.Contains(nonReworkOutcomes, outcome) {
		return false
	}
	if flow.IsTerminalStatus(target) || flow.IsParkingStatus(target) {
		return false
	}
	return passesBackTo(flow, target, flow.NormalizeStatus(source))
}

// passesBackTo follows only configured pass routes from a status, through steps
// the run loop can move on from, visiting each once.
func passesBackTo(flow *workflow.Service, from, source string) bool {
	visited := map[string]bool{}
	for current := flow.NormalizeStatus(from); current != ""; {
		if strings.EqualFold(current, source) {
			return true
		}
		if visited[strings.ToLower(current)] || !runnableStep(flow, current) {
			return false
		}
		visited[strings.ToLower(current)] = true
		current = flow.NormalizeStatus(flow.GetOutcomes(current)["pass"])
	}
	return false
}

func runnableStep(flow *workflow.Service, status string) bool {
	step, ok := flow.GetWorkflow().GetStep(status)
	if !ok {
		return false
	}
	switch step.Action {
	case config.ActionSpawnAgent, config.ActionCheckOrResume, config.ActionAdvanceStatus, config.ActionCascade:
		return true
	default:
		return false
	}
}
