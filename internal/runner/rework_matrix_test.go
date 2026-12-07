package runner

// TC-C09, TC-C10, TC-C11: every shipped rework route runs one full configured
// cycle and pauses when it repeats unchanged. The expected dispatches are
// literal, taken from the shipped workflows at the review baseline.

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
)

type reworkCase struct {
	level, source, outcome, target, role string
	// cycle lists the dispatched steps from the source back to the source.
	cycle string
}

const legacyRole, gateRole = legacyRouteRework, "route_rework"

var reworkMatrix = []reworkCase{
	{"bug", "plan_review", "fail", "repair_plan", gateRole, "plan_review repair_plan"},
	{"bug", "plan_review", "replan", "repair_plan", gateRole, "plan_review repair_plan"},
	{"bug", "plan_review", "needs_research", "research", gateRole, "plan_review research repair_plan"},
	{"bug", "repair_plan", "needs_research", "research", gateRole, "repair_plan research"},
	{"bug", "development", "replan", "repair_plan", gateRole, "development repair_plan plan_review"},
	{"bug", "development", "review_plan", "plan_review", gateRole, "development plan_review"},
	{"bug", "development", "needs_research", "research", gateRole, "development research repair_plan plan_review"},
	{"bug", "code_review", "fail", "development", gateRole, "code_review development"},
	{"bug", "code_review", "replan", "repair_plan", gateRole, "code_review repair_plan plan_review development"},
	{"bug", "code_review", "review_plan", "plan_review", gateRole, "code_review plan_review development"},
	{"bug", "code_review", "needs_research", "research", gateRole, "code_review research repair_plan plan_review development"},
	{"bug", "qa", "fail", "development", gateRole, "qa development code_review"},
	{"bug", "qa", "replan", "repair_plan", gateRole, "qa repair_plan plan_review development code_review"},
	{"bug", "qa", "review_code", "code_review", gateRole, "qa code_review"},
	{"bug", "qa", "review_plan", "plan_review", gateRole, "qa plan_review development code_review"},
	{"bug", "qa", "needs_research", "research", gateRole, "qa research repair_plan plan_review development code_review"},
	{"change", "research", "fail", "draft", legacyRole, "research"},
	{"change", "development", "fail", "draft", gateRole, "development research"},
	{"change", "code_review", "fail", "development", gateRole, "code_review development"},
	{"change", "qa", "fail", "development", gateRole, "qa development code_review"},
	{"epic", "assessment", "fail", "draft", legacyRole, "assessment"},
	{"epic", "refinement", "fail", "draft", legacyRole, "refinement assessment"},
	{"epic", "research", "fail", "refinement", legacyRole, "research refinement"},
	{"epic", "design", "fail", "research", legacyRole, "design research"},
	{"epic", "design", "needs_refinement", "refinement", legacyRole, "design refinement research"},
	{"epic", "decomposition", "fail", "design", legacyRole, "decomposition design"},
	{"epic", "integration_review", "fail", "active", legacyRole, "integration_review"},
	{"feature", "assessment", "fail", "draft", legacyRole, "assessment"},
	{"feature", "research", "fail", "assessment", legacyRole, "research assessment"},
	{"feature", "specification", "fail", "research", gateRole, "specification research"},
	{"feature", "test_planning", "fail", "specification", gateRole, "test_planning specification"},
	{"feature", "task_generation", "fail", "test_planning", legacyRole, "task_generation test_planning"},
	{"feature", "task_review", "fail", "task_generation", gateRole, "task_review task_generation"},
	{"feature", "approval", "fail", "active", gateRole, "approval code_review"},
	{"task", "development", "fail", "draft", legacyRole, "development"},
	{"tech_debt", "research", "fail", "identified", legacyRole, "research"},
	{"tech_debt", "triaged", "fail", "identified", gateRole, "triaged research"},
	{"tech_debt", "in_progress", "fail", "identified", gateRole, "in_progress research triaged"},
}

// goalPhaseReworks are the shipped GateResult rework routes that leave a phase
// other than planning or research for a planning or research step (E42-F02
// AC-003). They pause before the next launch instead of running the cycle
// again. Legacy routes keep their behavior (REQ-NF-002).
var goalPhaseReworks = map[string]bool{
	"bug development replan": true, "bug development review_plan": true, "bug development needs_research": true,
	"bug code_review replan": true, "bug code_review review_plan": true, "bug code_review needs_research": true,
	"bug qa replan": true, "bug qa review_plan": true, "bug qa needs_research": true,
	"change development fail": true, "feature specification fail": true,
	"tech_debt triaged fail": true, "tech_debt in_progress fail": true,
}

// reworkBaselineTuples are the shipped dispatch settings at the baseline, as
// agent|provider|model|effort|skills with empty fields for absent settings.
var reworkBaselineTuples = map[string]string{
	"bug code_review":         "tech-lead|anthropic|opus||quality",
	"bug development":         "developer|anthropic|sonnet||debugging,test-driven-development",
	"bug plan_review":         "tech-lead|anthropic|opus||",
	"bug qa":                  "qa|anthropic|sonnet||quality",
	"bug repair_plan":         "architect|anthropic|sonnet||",
	"bug research":            "researcher|anthropic|haiku||research",
	"change code_review":      "tech-lead|anthropic|opus||quality",
	"change development":      "developer|anthropic|sonnet||implementation",
	"change qa":               "qa|anthropic|sonnet||quality",
	"change research":         "researcher|anthropic|haiku||research",
	"epic assessment":         "researcher|anthropic|haiku|low|assessment,research",
	"epic decomposition":      "product-manager|anthropic|sonnet||specification-writing",
	"epic design":             "architect|anthropic|opus|high|architecture,quality",
	"epic feature_review":     "uat-agent|openai|||quality,specification-writing",
	"epic integration_review": "uat-agent|openai|||quality,specification-writing",
	"epic refinement":         "business-analyst|anthropic|opus|high|specification-writing",
	"epic research":           "researcher|anthropic|sonnet||research",
	"feature approval":        "uat-agent|openai|||quality,uat",
	"feature assessment":      "researcher|anthropic|haiku|low|assessment,research",
	"feature code_review":     "tech-lead|anthropic|sonnet|xhigh|quality",
	"feature qa":              "qa|anthropic|sonnet|high|quality,test-driven-development",
	"feature research":        "researcher|anthropic|sonnet||research",
	"feature specification":   "architect|anthropic|opus|high|architecture,specification-writing",
	"feature task_generation": "product-manager|anthropic|sonnet||specification-writing",
	"feature task_review":     "uat-agent|openai|||quality,specification-writing",
	"feature test_planning":   "qa|anthropic|sonnet||quality,test-driven-development",
	"task development":        "developer|anthropic|sonnet|high|implementation,test-driven-development",
	"tech_debt in_progress":   "developer|anthropic|sonnet||implementation,test-driven-development",
	"tech_debt research":      "researcher|anthropic|haiku||research",
	"tech_debt triaged":       "developer|anthropic|sonnet||implementation,test-driven-development",
}

func (tc reworkCase) name() string {
	return strings.Join([]string{tc.level, tc.source, tc.outcome}, " ")
}

func TestB092_C09_C10_C11_C13_ShippedReworkRoutes(t *testing.T) {
	for _, tc := range reworkMatrix {
		t.Run(tc.name(), func(t *testing.T) {
			rig := newReworkRig(t, tc.level, tc.source)
			rig.script(tc.source, tc.outcome)
			var keys []reworkKey
			rig.ctrl.reworkRecorder = func(key reworkKey) { keys = append(keys, key) }
			rig.beforeReply = func(status string, _ int) {
				assert.False(t, rig.lease.released, "lease released while %s was still to run", status)
			}

			result := rig.run()

			cycle := strings.Fields(tc.cycle)
			want := append(append([]string{}, cycle...), cycle...)[:len(cycle)+1]
			reason := PauseReasonNoProgress
			if goalPhaseReworks[tc.name()] {
				want, reason = cycle[:1], PauseReasonGoalPhaseChange
			}
			assert.Equal(t, want, rig.statuses())
			assert.Equal(t, "paused", result.Outcome, "run error: %s", result.Error)
			assert.Equal(t, reason, result.PauseReason)
			assert.Equal(t, tc.target, result.FinalStatus)
			assert.Equal(t, tc.target, rig.items.status[rig.key])
			failure := reworkKey{tc.level, rig.key, tc.source, rig.action(tc.source), tc.outcome, tc.role, tc.target}
			assert.Contains(t, keys, failure)
			assert.Equal(t, failure, keys[len(keys)-1])
			rig.assertBaselineTuples(t)
			gateDispatches := 0
			for _, dispatch := range rig.dispatched {
				if rig.service.GetResultContract(dispatch.status) == resultContractGateResultV1 {
					gateDispatches++
				}
			}
			assert.Equal(t, gateDispatches, len(rig.notes.notes), "one persisted gate note per structured dispatch")
			assert.Equal(t, gateDispatches, rig.gateMoves, "one applied transition per structured dispatch")
			if rig.service.GetResultContract(tc.source) == resultContractGateResultV1 {
				assert.True(t, rig.lease.released, "repeated structured result retires its concluded run")
			}
		})
	}
}

func (rig *reworkRig) action(status string) string {
	step, _ := rig.service.GetWorkflow().GetStep(status)
	return step.Action
}

// assertBaselineTuples checks every dispatch, first and repeated alike.
func (rig *reworkRig) assertBaselineTuples(t *testing.T) {
	t.Helper()
	for _, d := range rig.dispatched {
		got := strings.Join([]string{d.tuple.agent, d.tuple.provider, d.tuple.model, d.tuple.effort, d.tuple.skills}, "|")
		name := rig.level + " " + d.status
		assert.Equal(t, reworkBaselineTuples[name], got, name)
		assert.Equal(t, d.tuple.model, d.input.Model, name)
	}
}
