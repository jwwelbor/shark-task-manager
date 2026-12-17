package runner

import (
	"context"
	"errors"
	"fmt"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// TC-C02/TC-C03: the configured rework cycle runs once, then the unchanged
// repeat pauses at the applied target with nothing further dispatched.
func TestB092_C02_C03_UnchangedRepeatPauses(t *testing.T) {
	for _, tc := range []struct {
		name, level, start, source, outcome, final string
		want                                       []string
		reason                                     string
	}{
		// E42-F02 TC-003: a gate rework from development into a planning
		// step pauses at once as a goal change instead of looping back.
		{"tech debt gate", "tech_debt", "triaged", "triaged", "fail", "identified", []string{"triaged"}, PauseReasonGoalPhaseChange},
		{"task legacy", "task", "development", "development", "fail", "draft", []string{"development", "development"}, PauseReasonNoProgress},
		{"change gate", "change", "development", "development", "fail", "draft", []string{"development"}, PauseReasonGoalPhaseChange},
		{"epic needs refinement", "epic", "design", "design", "needs_refinement", "refinement", []string{"design", "refinement", "research", "design"}, PauseReasonNoProgress},
	} {
		t.Run(tc.name, func(t *testing.T) {
			rig := newReworkRig(t, tc.level, tc.start)
			rig.script(tc.source, tc.outcome)

			result := rig.run()

			assert.Equal(t, "paused", result.Outcome, "run error: %s", result.Error)
			assert.Equal(t, tc.final, result.FinalStatus)
			assert.Equal(t, tc.final, rig.items.status[rig.key])
			assert.Equal(t, tc.want, rig.statuses())
			assert.Equal(t, tc.reason, result.PauseReason)
		})
	}
}

func TestB092_C04_ChangedCandidateAndEvidenceAllowRetry(t *testing.T) {
	t.Run("candidate changes", func(t *testing.T) {
		rig := newReworkRig(t, "task", "development")
		rig.script("development", "fail")
		candidates := []string{"candidate-a", "candidate-b", "candidate-a"}
		n := 0
		rig.ctrl.reworkCandidate = func(testContext context.Context, _ RunOptions, _ checkoutPin) (string, error) {
			value := candidates[n]
			n++
			return value, nil
		}
		result := rig.run()
		assert.Equal(t, "paused", result.Outcome)
		assert.Equal(t, []string{"development", "development", "development"}, rig.statuses())
	})

	t.Run("failure evidence changes", func(t *testing.T) {
		rig := newReworkRig(t, "task", "development")
		rig.reply = func(status string, visit int) string {
			if status == "development" {
				return fmt.Sprintf("finding-%d\nRECOMMENDED OUTCOME: fail", min(visit, 2))
			}
			return "RECOMMENDED OUTCOME: pass"
		}
		rig.ctrl.reworkCandidate = func(context.Context, RunOptions, checkoutPin) (string, error) {
			return "same-candidate", nil
		}
		result := rig.run()
		assert.Equal(t, "paused", result.Outcome)
		assert.Equal(t, []string{"development", "development", "development"}, rig.statuses())
	})
}

func TestB092_C11_SharedTargetOutcomeKeysStayDistinct(t *testing.T) {
	rig := newCustomBugReworkRig(t, sharedTargetBugYAML, "code_review")
	var keys []reworkKey
	rig.ctrl.reworkRecorder = func(key reworkKey) { keys = append(keys, key) }
	rig.reply = func(status string, visit int) string {
		outcome := "pass"
		if status == "code_review" {
			switch visit {
			case 1:
				outcome = "fail"
			default:
				outcome = "replan"
			}
		}
		return rig.render(status, outcome, "same finding")
	}
	rig.ctrl.reworkCandidate = func(context.Context, RunOptions, checkoutPin) (string, error) {
		return "same-candidate", nil
	}
	result := rig.run()
	assert.Equal(t, "paused", result.Outcome)
	assert.Equal(t, "development", result.FinalStatus)
	assert.Equal(t, []string{"code_review", "development", "code_review", "development", "code_review"}, rig.statuses())
	assert.Equal(t, []string{"fail", "replan", "replan"}, []string{keys[0].Outcome, keys[1].Outcome, keys[2].Outcome})
	assert.NotEqual(t, keys[0], keys[1])
	assert.Equal(t, keys[1], keys[2])
}

func TestB092_C13_C14_RunLocalStateAndBugSelfRoute(t *testing.T) {
	t.Run("new invocation gets a fresh allowance", func(t *testing.T) {
		rig := newReworkRig(t, "task", "development")
		rig.script("development", "fail")
		rig.ctrl.reworkCandidate = func(context.Context, RunOptions, checkoutPin) (string, error) {
			return "same-candidate", nil
		}
		first := rig.run()
		require.Equal(t, "paused", first.Outcome)
		before := len(rig.dispatched)
		second := rig.run()
		require.Equal(t, "paused", second.Outcome)
		require.Equal(t, before+2, len(rig.dispatched))
	})

	t.Run("bug self-route wins when identity fails", func(t *testing.T) {
		rig := newReworkRig(t, "bug", "development")
		rig.script("development", "fail")
		calls := 0
		rig.ctrl.reworkCandidate = func(context.Context, RunOptions, checkoutPin) (string, error) {
			calls++
			return "", errors.New("injected identity failure")
		}
		result := rig.run()
		require.Equal(t, "paused", result.Outcome)
		require.Equal(t, "development", result.FinalStatus)
		require.Zero(t, calls)
		require.Equal(t, []string{"development"}, rig.statuses())
	})
}

func TestB092_C17_IdentityFailureStopsAtAppliedTarget(t *testing.T) {
	rig := newReworkRig(t, "task", "development")
	rig.script("development", "fail")
	rig.ctrl.reworkCandidate = func(context.Context, RunOptions, checkoutPin) (string, error) {
		return "", errors.New("injected identity failure")
	}
	result := rig.run()
	require.Equal(t, "failed", result.Outcome)
	require.Equal(t, "draft", result.FinalStatus)
	require.Contains(t, result.Error, "cannot be checked for progress")
	require.Equal(t, []string{"development"}, rig.statuses())
}
