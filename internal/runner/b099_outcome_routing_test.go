// B099: a reply without an outcome line holds the entity (repair-plan
// assertions A1 to A7). Every case drives Run.
package runner

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/jwwelbor/shark-task-manager/internal/config"
	"github.com/jwwelbor/shark-task-manager/internal/services"
)

// b099DevOutcomes mirrors the shipped task development step.
var b099DevOutcomes = map[string]string{"pass": "completed", "blocked": "blocked", "on_hold": "on_hold", "fail": "draft"}

// b099Step is a read of status with the given outcome map, in the pass-first
// order the workflow service produces.
func b099Step(status string, outcomes map[string]string, targets ...string) b099Read {
	read := b099Status(status, targets...)
	read.info.EntityKey = b099Key
	read.info.Outcomes = outcomes
	return read
}

func b099Dev() b099Read {
	return b099Step("development", b099DevOutcomes, "completed", "blocked", "on_hold", "draft")
}

type b099Routed struct {
	result       *RunResult
	transitioner *b099Transitioner
	events       []map[string]any
}

// b099Reply runs one development dispatch whose worker prints stdout. The reads
// are the pre-dispatch status, the post-dispatch status and any later ones.
func b099Reply(t *testing.T, stdout string, reads ...b099Read) b099Routed {
	t.Helper()
	return b099ReplyObserved(t, obsEnabled(0), stdout, reads...)
}

// b099ReplyObserved is b099Reply under the given observability config.
func b099ReplyObserved(t *testing.T, obs config.ObservabilityConfig, stdout string, reads ...b099Read) b099Routed {
	t.Helper()
	buf := captureSlog(t)
	transitioner := &b099Transitioner{reads: reads}
	deps := b099Deps(transitioner, b099Actions(map[string]string{"development": config.ActionSpawnAgent, "blocked": config.ActionPause}))
	deps.Dispatchers = b099Dispatch(&DispatchResult{ExitCode: 0, Stdout: stdout}, nil)
	ctrl, err := NewRunController(deps)
	require.NoError(t, err)

	result, err := ctrl.Run(context.Background(), b099Key, RunOptions{
		EntityType: "task", SessionID: "sess-b099", RunID: "run-b099", Observability: obs,
	})

	require.NoError(t, err)
	return b099Routed{result: result, transitioner: transitioner, events: parseEvents(t, buf)}
}

// moved asserts exactly one transition to target recording outcome.
func (r b099Routed) moved(t *testing.T, target, outcome string) {
	t.Helper()
	require.Equal(t, []string{target}, r.transitioner.targets, "run error: %s", r.result.Error)
	b110Witness(t, "routing.options", services.TransitionOptions{
		SessionID: "sess-b099", FromStatus: "development", Outcome: outcome, GuardAdvance: true,
	}, r.transitioner.options[0])
}

// movedExplicit is moved for a worker-declared outcome, which also asks the
// shared flow to supply a reason if the route is backward (B110).
func (r b099Routed) movedExplicit(t *testing.T, target, outcome string) {
	t.Helper()
	require.Equal(t, []string{target}, r.transitioner.targets, "run error: %s", r.result.Error)
	b110Witness(t, "routing.options", services.TransitionOptions{
		SessionID: "sess-b099", FromStatus: "development", Outcome: outcome, GuardAdvance: true,
		SynthesizeBackwardReason: outcome,
	}, r.transitioner.options[0])
}

// rejected asserts a failed outcome stage without a transition.
func (r b099Routed) rejected(t *testing.T, errTexts ...string) {
	t.Helper()
	b110Witness(t, "routing.no-transition", 0, len(r.transitioner.targets))
	assert.Equal(t, "failed", r.result.Outcome)
	assert.Equal(t, "development", r.result.FinalStatus)
	for _, text := range errTexts {
		assert.Contains(t, r.result.Error, text)
	}
	errs := eventsByMsg(r.events, "run.stage.error")
	require.Len(t, errs, 1)
	assert.Equal(t, "outcome", errs[0]["phase"])
}

// A1: only a bare outcome line routes; anything else holds the entity.
func TestB099_A1_ReplyWithoutBareLineIsHeld(t *testing.T) {
	for name, stdout := range map[string]string{
		"bold":     "**RECOMMENDED OUTCOME: blocked**",
		"backtick": "`RECOMMENDED OUTCOME: blocked`",
		"list":     "- RECOMMENDED OUTCOME: blocked",
		"quote":    "> RECOMMENDED OUTCOME: blocked",
		"prose":    "Blocked: the EXIT GATE command failed.",
		"empty":    "",
		// A decorated pass is held too: decoration is never parsed (D4).
		"decorated pass": "**RECOMMENDED OUTCOME: pass**",
	} {
		t.Run(name, func(t *testing.T) {
			routed := b099Reply(t, stdout, b099Dev(), b099Dev(), b099Status("blocked"))

			routed.moved(t, "blocked", "blocked")
			assert.Equal(t, "paused", routed.result.Outcome)
			assert.Equal(t, "blocked", routed.result.FinalStatus)
		})
	}
}

// A1 and A2: bare lines route to their configured target.
func TestB099_A2_BareLinesRoute(t *testing.T) {
	for name, tc := range map[string]struct{ stdout, target, outcome string }{
		"pass":                        {"Done.\nRECOMMENDED OUTCOME: pass", "completed", "pass"},
		"blocked":                     {"RECOMMENDED OUTCOME: blocked", "blocked", "blocked"},
		"padded":                      {"  recommended outcome:   Blocked  ", "blocked", "blocked"},
		"repeated equal lines":        {"RECOMMENDED OUTCOME: blocked\nmore\nRECOMMENDED OUTCOME: BLOCKED", "blocked", "blocked"},
		"bare line before final JSON": {"RECOMMENDED OUTCOME: blocked\n{\"outcome\":\"pass\"}", "blocked", "blocked"},
	} {
		t.Run(name, func(t *testing.T) {
			routed := b099Reply(t, tc.stdout, b099Dev(), b099Dev(), b099Status(tc.target))

			routed.movedExplicit(t, tc.target, tc.outcome)
		})
	}
}

// A2: an unknown or conflicting verdict fails the stage.
func TestB099_A2_UnknownOrConflictingLinesFail(t *testing.T) {
	for name, tc := range map[string]struct {
		stdout   string
		errTexts []string
	}{
		"trailing period":   {"RECOMMENDED OUTCOME: blocked.", []string{`unknown outcome "blocked."`}},
		"decorated value":   {"RECOMMENDED OUTCOME: **blocked**", []string{`unknown outcome "**blocked**"`}},
		"pass then blocked": {"RECOMMENDED OUTCOME: pass\nRECOMMENDED OUTCOME: blocked", []string{"conflicting", `"pass"`, `"blocked"`}},
		"blocked then pass": {"RECOMMENDED OUTCOME: blocked\nRECOMMENDED OUTCOME: pass", []string{"conflicting", `"blocked"`, `"pass"`}},
		"empty then pass":   {"RECOMMENDED OUTCOME:\nRECOMMENDED OUTCOME: pass", []string{"conflicting", `""`, `"pass"`}},
	} {
		t.Run(name, func(t *testing.T) {
			b099Reply(t, tc.stdout, b099Dev()).rejected(t, tc.errTexts...)
		})
	}
}

// A3: without a blocked route a missing outcome fails closed.
func TestB099_A3_NoBlockedRouteFailsClosed(t *testing.T) {
	step := b099Step("development", map[string]string{"pass": "completed", "fail": "draft"}, "completed", "draft")

	b099Reply(t, "no verdict", step).rejected(t, `no "blocked" outcome`, "development")
}

// A4: a step without outcomes keeps the pass-first transition.
func TestB099_A4_EmptyOutcomesKeepPassFirst(t *testing.T) {
	for name, outcomes := range map[string]map[string]string{"nil": nil, "empty": {}} {
		t.Run(name, func(t *testing.T) {
			step := b099Step("development", outcomes, "completed", "blocked")

			routed := b099Reply(t, "no verdict", step)

			require.Equal(t, []string{"completed"}, routed.transitioner.targets)
			b110Witness(t, "routing.options", services.TransitionOptions{
				SessionID: "sess-b099", FromStatus: "development", Outcome: "pass", GuardAdvance: true, ExpectedSource: "development",
			}, routed.transitioner.options[0])
			assert.Empty(t, eventsByMsg(routed.events, b099HoldMessage))
		})
	}
}

// A5: the default comes from the dispatched step, even when the entity moved to
// a parking step without outcomes while the worker ran.
func TestB099_A5_DefaultComesFromTheDispatchedStep(t *testing.T) {
	parked := b099Step("on_hold", nil, "development", "cancelled")

	routed := b099Reply(t, "no verdict", b099Dev(), parked, b099Status("blocked"))

	routed.moved(t, "blocked", "blocked")
}

// A5: an explicit outcome still resolves against the post-dispatch read.
func TestB099_A5_ExplicitOutcomeResolvesAgainstThePostDispatchRead(t *testing.T) {
	parked := b099Step("on_hold", nil, "development", "cancelled")

	b099Reply(t, "RECOMMENDED OUTCOME: pass", b099Dev(), parked).rejected(t, `unknown outcome "pass"`)
}

// A6: two keys sharing a target record the declared or defaulted key on every
// run, not whichever the reverse map lookup yields.
func TestB099_A6_TransitionRecordsTheRoutedKey(t *testing.T) {
	outcomes := map[string]string{"pass": "completed", "fail": "on_hold", "blocked": "on_hold"}
	step := b099Step("development", outcomes, "completed", "on_hold")
	for stdout, want := range map[string]string{
		"no verdict":                         "blocked",
		"RECOMMENDED OUTCOME: blocked":       "blocked",
		"RECOMMENDED OUTCOME: fail":          "fail",
		"RECOMMENDED OUTCOME: FAIL":          "fail",
		`{"outcome": "fail"}`:                "fail",
		"summary\n{\"outcome\":\"blocked\"}": "blocked",
	} {
		t.Run(stdout, func(t *testing.T) {
			for run := 0; run < 50; run++ {
				routed := b099Reply(t, stdout, step, step, b099Status("on_hold"))

				if stdout == "no verdict" {
					routed.moved(t, "on_hold", want)
				} else {
					routed.movedExplicit(t, "on_hold", want)
				}
				if t.Failed() {
					return
				}
			}
		})
	}
}

const b099HoldMessage = "worker reply has no outcome line; holding the entity"

// A7: a defaulted hold logs one warning; an explicit outcome logs none. The
// transition carries no reason (asserted by moved).
func TestB099_A7_DefaultedHoldLogsOneWarning(t *testing.T) {
	held := b099Reply(t, "no verdict", b099Dev(), b099Dev(), b099Status("blocked"))
	held.moved(t, "blocked", "blocked")

	warnings := eventsByMsg(held.events, b099HoldMessage)
	require.Len(t, warnings, 1)
	assert.Equal(t, "WARN", warnings[0]["level"])
	assert.Equal(t, b099Key, warnings[0]["entity_key"])
	assert.Equal(t, "development", warnings[0]["status"])
	assert.Equal(t, "blocked", warnings[0]["target_status"])
	assert.Equal(t, "run-b099", warnings[0]["run_id"])

	explicit := b099Reply(t, "RECOMMENDED OUTCOME: blocked", b099Dev(), b099Dev(), b099Status("blocked"))
	explicit.movedExplicit(t, "blocked", "blocked")
	assert.Empty(t, eventsByMsg(explicit.events, b099HoldMessage))
}

// A7: the process logger can be enabled by environment while the run's config
// has observability disabled, so the runner never gates the hold warning.
func TestB099_A7_HoldWarningIsNotGatedByRunObservability(t *testing.T) {
	held := b099ReplyObserved(t, config.ObservabilityConfig{}, "no verdict", b099Dev(), b099Dev(), b099Status("blocked"))

	warnings := eventsByMsg(held.events, b099HoldMessage)
	require.Len(t, warnings, 1)
	assert.Equal(t, "run-b099", warnings[0]["run_id"])
}
