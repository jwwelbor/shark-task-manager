// Routing a legacy worker reply to a workflow status.

package runner

import (
	"encoding/json"
	"fmt"
	"strings"

	"github.com/jwwelbor/shark-task-manager/internal/services"
)

// targetStatusForDispatch resolves a worker's optional semantic outcome to a
// configured status. Existing prompts that do not emit an outcome retain the
// pass-first transition contract.
func targetStatusForDispatch(nextInfo *services.NextStatusInfo, stdout string) (string, error) {
	if len(nextInfo.AvailableTransitions) == 0 {
		return "", fmt.Errorf("no transition is available")
	}
	outcome, specified, err := recommendedOutcome(stdout)
	if err != nil {
		return "", err
	}
	if !specified {
		return nextInfo.AvailableTransitions[0].TargetStatus, nil //shark:ordered pass-first contract, see uniqueSortedOutcomeTargets
	}
	target, ok := nextInfo.Outcomes[strings.ToLower(outcome)]
	if !ok {
		return "", fmt.Errorf("agent recommended unknown outcome %q", outcome)
	}
	return target, nil
}

// guardedTransitionOptions supplies the runner's lease and observed source
// status to every parent-driven transition. EntityService only enforces these
// fields when advance_guard is enabled, so legacy workflows keep their existing
// behavior while guarded deployments cannot bypass replay protection.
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
	}
}

// recommendedOutcome extracts the explicit final worker recommendation. It
// intentionally accepts only a whole trimmed line so prose mentioning the
// phrase cannot alter the workflow route.
//
// It also accepts the shark-rider worker-return contract's JSON alternative,
// `{"outcome": "<key>"}` — but only when the last non-empty stdout line is
// that JSON object. This lets workers put a human-readable summary before the
// machine-readable final line while ensuring an outcome-shaped example earlier
// in prose or a fenced block does not alter the workflow route.
//
// A non-nil error means the worker's stdout was recognized as an attempted
// JSON outcome object (it starts with `{`) but failed to parse, or the
// `outcome` field was the wrong type. B046 was filed because a malformed
// outcome silently fell through to the pass-first target instead of
// surfacing a parse error; this mirrors parseQuestionResponseHandoff's
// fail-loud behavior on invalid JSON rather than repeating that mistake.
func recommendedOutcome(stdout string) (string, bool, error) {
	const prefix = "recommended outcome:"
	for _, line := range strings.Split(stdout, "\n") {
		line = strings.TrimSpace(line)
		if len(line) >= len(prefix) && strings.EqualFold(line[:len(prefix)], prefix) {
			return strings.TrimSpace(line[len(prefix):]), true, nil
		}
	}

	var lastNonEmpty string
	for _, line := range strings.Split(stdout, "\n") {
		if line = strings.TrimSpace(line); line != "" {
			lastNonEmpty = line
		}
	}
	if strings.HasPrefix(lastNonEmpty, "{") {
		var body struct {
			Outcome string `json:"outcome"`
		}
		if err := json.Unmarshal([]byte(lastNonEmpty), &body); err != nil {
			return "", false, fmt.Errorf("invalid JSON outcome in worker stdout: %w", err)
		}
		// Report as specified even when empty, matching the text-line
		// format: an empty/unrecognized outcome fails loud downstream in
		// targetStatusForDispatch's outcome lookup rather than silently
		// falling back to the pass-first transition.
		return strings.TrimSpace(body.Outcome), true, nil
	}

	return "", false, nil
}
