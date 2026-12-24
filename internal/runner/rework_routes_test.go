package runner

// TC-C01, TC-C08, TC-C11, TC-C19: which routes the repeat guard observes, and
// where the outcome of its failure key comes from.

import (
	"errors"
	"slices"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/jwwelbor/shark-task-manager/internal/config"
	"github.com/jwwelbor/shark-task-manager/internal/gateresult"
	"github.com/jwwelbor/shark-task-manager/internal/services"
	"github.com/jwwelbor/shark-task-manager/internal/workflow"
)

// record collects the failure keys the production Run path builds.
func (rig *reworkRig) record() *[]reworkKey {
	keys := &[]reworkKey{}
	rig.ctrl.reworkRecorder = func(key reworkKey) { *keys = append(*keys, key) }
	return keys
}

func (rig *reworkRig) sameCandidate() {
	rig.ctrl.reworkCandidate = fixedCandidate("same-candidate")
}

// bugSelfRoutes are route_rework outcomes the earlier bug stop handles.
var bugSelfRoutes = []reworkCase{
	{level: "bug", source: "development", outcome: "fail", target: "development"},
}

func TestB092_C01_C11_RouteReworkInventory(t *testing.T) {
	want := map[string]string{}
	for _, tc := range append(slices.Clone(reworkMatrix), bugSelfRoutes...) {
		if tc.role != legacyRole {
			want[tc.name()] = tc.target
		}
	}
	found := map[string]string{}
	root := workflow.NewService("")
	for _, level := range append(slices.Clone(rolelessReworkLevels), "sprint", "question") {
		for name, step := range root.ForLevel(level).GetWorkflow().Steps {
			for outcome, role := range step.OutcomeRoles {
				if role == string(gateresult.RoleRouteRework) {
					found[level+" "+name+" "+outcome] = step.Outcomes[outcome]
				}
			}
		}
	}
	assert.Equal(t, want, found)
}

func TestB092_C14_BugSelfRoutesKeepTheEarlierStop(t *testing.T) {
	routes := append(slices.Clone(bugSelfRoutes), reworkCase{level: "bug", source: "research", outcome: "fail", target: "research"})
	for _, tc := range routes {
		t.Run(tc.name(), func(t *testing.T) {
			rig := newReworkRig(t, tc.level, tc.source)
			rig.script(tc.source, tc.outcome)
			keys := rig.record()
			rig.ctrl.reworkCandidate = failingCandidate

			result := rig.run()

			assert.Equal(t, "paused", result.Outcome, "run error: %s", result.Error)
			assert.Equal(t, tc.target, result.FinalStatus)
			assert.Equal(t, []string{tc.source}, rig.statuses())
			assert.Empty(t, *keys)
			rig.assertBaselineTuples(t)
		})
	}
}

func TestB092_C08_C17_UnobservedReplies(t *testing.T) {
	for _, tc := range []struct{ name, reply, outcome, final string }{
		{"defaulted hold", "no verdict", "paused", "blocked"},
		{"explicit blocked", "RECOMMENDED OUTCOME: blocked", "paused", "blocked"},
		{"explicit on hold", "RECOMMENDED OUTCOME: on_hold", "paused", "on_hold"},
		{"malformed reply", "{bad", "failed", "development"},
		{"conflicting reply", "RECOMMENDED OUTCOME: fail\nRECOMMENDED OUTCOME: pass", "failed", "development"},
		{"unknown outcome", "RECOMMENDED OUTCOME: nonsense", "failed", "development"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			rig := newReworkRig(t, "task", "development")
			rig.reply = func(string, int) string { return tc.reply }
			keys := rig.record()

			result := rig.run()

			assert.Equal(t, tc.outcome, result.Outcome, "run error: %s", result.Error)
			assert.Equal(t, tc.final, result.FinalStatus)
			assert.Equal(t, []string{"development"}, rig.statuses())
			assert.Empty(t, *keys)
		})
	}
}

func TestB092_C17_FailedTransitionKeepsItsError(t *testing.T) {
	rig := newReworkRig(t, "task", "development")
	rig.script("development", "fail")
	rig.transitionErr = errors.New("injected transition failure")
	keys := rig.record()

	result := rig.run()

	assert.Equal(t, "failed", result.Outcome)
	assert.Contains(t, result.Error, "injected transition failure")
	assert.Equal(t, "development", result.FinalStatus)
	assert.Empty(t, *keys)
}

// Feature research simple and standard move forward, so they are not rework.
func TestB092_C08_C18_ForwardOutcomesAreNotObserved(t *testing.T) {
	for _, outcome := range []string{"simple", "standard"} {
		t.Run(outcome, func(t *testing.T) {
			rig := newReworkRig(t, "feature", "research")
			rig.script("research", outcome)
			keys := rig.record()

			rig.run()

			require.NotEmpty(t, rig.statuses())
			assert.Empty(t, *keys)
		})
	}
}

func TestB092_C08_IneligibleRoutes(t *testing.T) {
	ctrl := newReworkRig(t, "task", "development").ctrl
	step := &services.NextStatusInfo{CurrentStatus: "development", OutcomeRoles: map[string]gateresult.OutcomeRole{"fail": gateresult.RoleKickbackRework}}
	_, declared := ctrl.legacyReworkRole("task", step, "fail", false, "draft")
	assert.False(t, declared, "an incompatible declared role decides alone")
	step.OutcomeRoles = nil
	for name, got := range map[string]bool{
		"pass-first without a key": eligibleLegacy(ctrl, step, "", false),
		"defaulted hold":           eligibleLegacy(ctrl, step, "fail", true),
	} {
		assert.False(t, got, name)
	}
	assert.True(t, eligibleLegacy(ctrl, step, "fail", false))
}

func eligibleLegacy(ctrl *RunController, step *services.NextStatusInfo, outcome string, held bool) bool {
	_, eligible := ctrl.legacyReworkRole("task", step, outcome, held, "draft")
	return eligible
}

// The named exclusions keep their configured shape.
func TestB092_C08_C09_ExcludedRoutes(t *testing.T) {
	root := workflow.NewService("")
	for _, gate := range [][2]string{{"epic", "feature_review"}, {"feature", "code_review"}, {"feature", "qa"}} {
		roles := root.ForLevel(gate[0]).GetOutcomeRoles(gate[1])
		assert.Equal(t, gateresult.RoleKickbackRework, roles["fail"], strings.Join(gate[:], " "))
	}
	for level, target := range map[string]string{"feature": "task_review", "epic": "feature_review"} {
		step, ok := root.ForLevel(level).GetWorkflow().GetStep("active")
		require.True(t, ok)
		assert.Equal(t, config.ActionCascade, step.Action, level)
		assert.Equal(t, target, step.Outcomes["fail"], level)
	}
}

const sharedTargetBugYAML = `version: "1.0"
start: development
steps:
  development:
    phase: development
    action: spawn_agent
    agent: developer
    provider: anthropic
    model: sonnet
    skills: [debugging, test-driven-development]
    prompt: bug/development.md
    result_contract: gate_result_v1
    outcomes:
      pass: code_review
      fail: development
    outcome_roles:
      pass: success
      fail: route_rework
  code_review:
    phase: review
    action: spawn_agent
    agent: tech-lead
    provider: anthropic
    model: sonnet
    effort: high
    skills: [quality]
    prompt: bug/code_review.md
    result_contract: gate_result_v1
    outcomes:
      pass: completed
      fail: development
      replan: development
    outcome_roles:
      pass: success
      fail: route_rework
      replan: route_rework
  completed:
    phase: done
    action: archive
    terminal: true
    primary: true
`

func TestB092_C19_SharedTargetEligiblePairs(t *testing.T) {
	root := workflow.NewService("")
	var pairs []string
	for _, level := range rolelessReworkLevels {
		pairs = append(pairs, sharedTargets(level, root.ForLevel(level))...)
	}
	assert.Empty(t, pairs)

	rig := newCustomBugReworkRig(t, sharedTargetBugYAML, "code_review")
	assert.Equal(t, []string{"bug code_review development fail,replan"}, sharedTargets("bug", rig.service))
}

// sharedTargets lists the targets that two eligible keys of one step share.
func sharedTargets(level string, flow *workflow.Service) []string {
	keys := map[string][]string{}
	eachWorkerOutcome(flow, func(step, outcome, target string, declared bool) {
		eligible := rolelessRework(flow, step, outcome, target)
		if declared {
			eligible = flow.GetOutcomeRoles(step)[outcome] == gateresult.RoleRouteRework
		}
		if eligible {
			name := level + " " + step + " " + target
			keys[name] = append(keys[name], outcome)
		}
	})
	var shared []string
	for name, outcomes := range keys {
		if len(outcomes) > 1 {
			slices.Sort(outcomes)
			shared = append(shared, name+" "+strings.Join(outcomes, ","))
		}
	}
	slices.Sort(shared)
	return shared
}

// TC-C19: fail and replan share a target. The key's outcome must come from the
// validated result, so every one of many fresh runs records the same keys.
func TestB092_C19_FailureKeyOutcomeComesFromTheResult(t *testing.T) {
	const iterations = 200
	rig := newCustomBugReworkRig(t, sharedTargetBugYAML, "code_review")
	for i := range iterations {
		if !runSharedTargetSequence(t, rig) {
			t.Fatalf("iteration %d failed", i)
		}
	}
}

func runSharedTargetSequence(t *testing.T, rig *reworkRig) bool {
	t.Helper()
	rig.items.status[rig.key], rig.visits, rig.dispatched = "code_review", map[string]int{}, nil
	rig.notes, rig.lease = &fakeNoteWriter{}, &fakeLeaseReleaser{}
	rig.build()
	rig.sameCandidate()
	keys := rig.record()
	rig.reply = func(status string, visit int) string {
		outcome := "pass"
		if status == "code_review" {
			outcome = "replan"
			if visit == 1 {
				outcome = "fail"
			}
		}
		return rig.render(status, outcome, "same finding")
	}

	result := rig.run()

	var outcomes []string
	for _, key := range *keys {
		outcomes = append(outcomes, key.Outcome)
	}
	rig.assertBaselineTuples(t)
	return assert.Equal(t, []string{"fail", "replan", "replan"}, outcomes) &&
		assert.NotEqual(t, (*keys)[0], (*keys)[1]) &&
		assert.Equal(t, (*keys)[1], (*keys)[2]) &&
		assert.Equal(t, "paused", result.Outcome, "run error: %s", result.Error) &&
		assert.Equal(t, "development", result.FinalStatus) &&
		assert.Equal(t, []string{"code_review", "development", "code_review", "development", "code_review"}, rig.statuses())
}
