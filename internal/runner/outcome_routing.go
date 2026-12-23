// Routing a legacy worker reply to a workflow status.
//
// Deprecation boundary: non-gate_result_v1 line-scanned outcome parsing
// (RECOMMENDED OUTCOME: lines and trailing JSON outcome objects) is deprecated
// for new workflows, which should use the gate_result_v1 contract instead. These
// helpers are retained for shipped workflow spawn_agent steps still on the
// legacy result contract (17 of 32 shipped steps) as well as existing
// internal/runner/ and tests/contracts/ test suites (41 files reference
// RECOMMENDED OUTCOME).
//
// Note: guardedTransitionOptions in this file is NOT deprecated; it is active
// lease-guard infrastructure (see its doc comment below).

package runner

import (
	"encoding/json"
	"errors"
	"fmt"
	"sort"
	"strings"

	"github.com/jwwelbor/shark-task-manager/internal/services"
)

// blockedOutcome is the route-vocabulary key that holds an entity whose worker
// gave no verdict.
const blockedOutcome = "blocked"

// targetStatusForDispatch resolves a legacy worker reply to a target status and
// the outcome key that selected it. An explicit outcome resolves against the
// post-dispatch nextInfo. Without one, a step that declares outcomes holds the
// entity at the dispatched step's "blocked" target; a step without outcomes
// (a legacy status_flow workflow) keeps the pass-first transition and reports
// no key. held is true only for that defaulted hold, which the caller logs.
func targetStatusForDispatch(stepInfo, nextInfo *services.NextStatusInfo, stdout string) (target, outcomeKey string, held bool, err error) {
	if len(nextInfo.AvailableTransitions) == 0 {
		return "", "", false, fmt.Errorf("no transition is available")
	}
	outcome, specified, err := recommendedOutcome(stdout)
	if err != nil {
		return "", "", false, err
	}
	if specified {
		key := strings.ToLower(outcome)
		target, ok := nextInfo.Outcomes[key]
		if !ok {
			return "", "", false, &unknownOutcomeError{outcome: outcome}
		}
		return target, key, false, nil
	}
	if len(stepInfo.Outcomes) == 0 {
		return nextInfo.AvailableTransitions[0].TargetStatus, "", false, nil //shark:ordered pass-first contract, see uniqueSortedOutcomeTargets
	}
	target, outcomeKey, err = heldTarget(stepInfo)
	return target, outcomeKey, err == nil, err
}

// heldTarget routes a reply without an outcome to the dispatched step's blocked
// target, read from the step pinned before dispatch so a mid-dispatch move
// cannot change the default.
func heldTarget(stepInfo *services.NextStatusInfo) (string, string, error) {
	target, ok := stepInfo.Outcomes[blockedOutcome]
	if !ok {
		return "", "", fmt.Errorf("agent reply has no outcome line and step %q has no %q outcome", stepInfo.CurrentStatus, blockedOutcome)
	}
	return target, blockedOutcome, nil
}

// guardedTransitionOptions supplies the runner's lease and observed source
// status to every parent-driven transition. EntityService only enforces these
// fields when advance_guard is enabled, so legacy workflows keep their existing
// behavior while guarded deployments cannot bypass replay protection.
//
// Active infrastructure (NOT deprecated — OB-01): called by 3 production
// sites:
//   - controller_advance.go:48
//   - controller_cascade.go:230
//   - controller_spawn_result.go:302
func guardedTransitionOptions(runOpts RunOptions, fromStatus, targetStatus string, nextInfo *services.NextStatusInfo) services.TransitionOptions {
	outcome := "pass"
	for candidate, target := range nextInfo.Outcomes {
		if strings.EqualFold(target, targetStatus) {
			outcome = candidate
			break
		}
	}
	return services.TransitionOptions{
		SessionID:    runOpts.SessionID,
		FromStatus:   fromStatus,
		Outcome:      outcome,
		GuardAdvance: true,
		ResearchRoot: runOpts.ResearchRoot,
	}
}

// Deprecated: for new workflows use gate_result_v1 instead. Non-gate_result_v1
// line-scanned outcome parsing ("RECOMMENDED OUTCOME:" and trailing JSON outcome
// objects) is retained for shipped workflow spawn_agent steps still on the
// legacy result contract (17 of 32 shipped steps) as well as existing
// internal/runner/ and tests/contracts/ suites.
//
// recommendedOutcome extracts the explicit final worker recommendation. It
// intentionally accepts only a whole trimmed line so prose mentioning the
// phrase cannot alter the workflow route. Decorated lines are not parsed.
//
// It also accepts the shark-rider worker-return contract's JSON alternative,
// `{"outcome": "<key>"}` — but only when the last non-empty stdout line is
// that JSON object. This lets workers put a human-readable summary before the
// machine-readable final line while ensuring an outcome-shaped example earlier
// in prose or a fenced block does not alter the workflow route. A bare outcome
// line takes precedence over the JSON object.
//
// A non-nil error means the bare lines disagree, or the worker's stdout was
// recognized as an attempted JSON outcome object (it starts with `{`) but
// failed to parse, or the `outcome` field was the wrong type. B046 was filed
// because a malformed outcome silently fell through to the pass-first target
// instead of surfacing a parse error; this mirrors
// parseQuestionResponseHandoff's fail-loud behavior on invalid JSON rather than
// repeating that mistake.
func recommendedOutcome(stdout string) (string, bool, error) {
	outcome, specified, err := outcomeFromLines(stdout)
	if err != nil || specified {
		return outcome, specified, err
	}
	return outcomeFromFinalJSON(stdout)
}

// outcomeFromLines reads every bare outcome line. They must all agree, ignoring
// case: taking the first or the last one could turn a held verdict into a pass
// when a reply quotes an example.
func outcomeFromLines(stdout string) (string, bool, error) {
	const prefix = "recommended outcome:"
	outcome, found := "", false
	for _, line := range strings.Split(stdout, "\n") {
		line = strings.TrimSpace(line)
		if len(line) < len(prefix) || !strings.EqualFold(line[:len(prefix)], prefix) {
			continue
		}
		value := strings.TrimSpace(line[len(prefix):])
		if found && !strings.EqualFold(value, outcome) {
			return "", false, &conflictingOutcomeLinesError{first: outcome, second: value}
		}
		outcome, found = value, true
	}
	return outcome, found, nil
}

// outcomeFromFinalJSON reads the JSON alternative from the last non-empty line.
func outcomeFromFinalJSON(stdout string) (string, bool, error) {
	var lastNonEmpty string
	for _, line := range strings.Split(stdout, "\n") {
		if line = strings.TrimSpace(line); line != "" {
			lastNonEmpty = line
		}
	}
	if !strings.HasPrefix(lastNonEmpty, "{") {
		return "", false, nil
	}
	var body struct {
		Outcome string `json:"outcome"`
	}
	if err := json.Unmarshal([]byte(lastNonEmpty), &body); err != nil {
		return "", false, &invalidOutcomeJSONError{cause: err}
	}
	// Report as specified even when empty, matching the text-line
	// format: an empty/unrecognized outcome fails loud downstream in
	// targetStatusForDispatch's outcome lookup rather than silently
	// falling back to the pass-first transition.
	return strings.TrimSpace(body.Outcome), true, nil
}

type conflictingOutcomeLinesError struct{ first, second string }

func (e *conflictingOutcomeLinesError) Error() string {
	return fmt.Sprintf("conflicting outcome lines in worker stdout: %q and %q", e.first, e.second)
}

type invalidOutcomeJSONError struct{ cause error }

func (e *invalidOutcomeJSONError) Error() string {
	return fmt.Sprintf("invalid JSON outcome in worker stdout: %v", e.cause)
}

func (e *invalidOutcomeJSONError) Unwrap() error { return e.cause }

type unknownOutcomeError struct{ outcome string }

func (e *unknownOutcomeError) Error() string {
	return fmt.Sprintf("agent recommended unknown outcome %q", e.outcome)
}

// safeDecodedOutcomeError removes worker-controlled values from diagnostics
// produced while routing a decoded provider envelope. Outcome names in a
// conflict may only be shown when they match the pinned dispatch vocabulary.
func safeDecodedOutcomeError(stepInfo *services.NextStatusInfo, err error) string {
	var conflict *conflictingOutcomeLinesError
	if errors.As(err, &conflict) {
		return "conflicting outcome lines: first " + decodedOutcomeLabel(stepInfo, conflict.first) +
			", second " + decodedOutcomeLabel(stepInfo, conflict.second)
	}
	var invalidJSON *invalidOutcomeJSONError
	if errors.As(err, &invalidJSON) {
		return "invalid outcome reply"
	}
	var unknown *unknownOutcomeError
	if errors.As(err, &unknown) {
		return decodedOutcomeLabel(stepInfo, unknown.outcome)
	}
	return "invalid outcome reply"
}

func decodedOutcomeLabel(stepInfo *services.NextStatusInfo, value string) string {
	value = strings.TrimSpace(value)
	if value == "" {
		return "empty outcome"
	}
	if stepInfo == nil {
		return "unrecognized outcome"
	}
	keys := make([]string, 0, len(stepInfo.Outcomes))
	for key := range stepInfo.Outcomes {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	for _, key := range keys {
		if strings.EqualFold(key, value) {
			return key
		}
	}
	return "unrecognized outcome"
}
