// The native rework stop decision shared by shark run, shark next,
// shark run --apply-result and Rider (E42-F02 REQ-F-005). It is derived from
// persisted GateResult history on every read and never stored.

package runner

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"sort"

	"github.com/jwwelbor/shark-task-manager/internal/models"
	"github.com/jwwelbor/shark-task-manager/internal/workflow"
)

// maxReportedBlockers caps the identities a decision reports. Each identity is
// already bounded and screened for credential markers when its GateResult is
// admitted; finding prose is never reported.
const maxReportedBlockers = 20

// maxDiagnosticLength bounds the unknown_evidence diagnostic. Diagnostics are
// fixed phrases, so they carry no source text; the source error is logged.
const maxDiagnosticLength = 160

// ReworkStop is the structured rework stop decision. Text and JSON surfaces
// report the same value; Rider consumes it and never recomputes it.
type ReworkStop struct {
	ShouldPause     bool     `json:"should_pause"`
	Reason          string   `json:"reason,omitempty"`
	Gate            string   `json:"gate,omitempty"`
	Status          string   `json:"status,omitempty"`
	PriorBlockers   []string `json:"prior_blockers,omitempty"`
	CurrentBlockers []string `json:"current_blockers,omitempty"`
	ReworkCount     int      `json:"rework_count,omitempty"`
	ReworkLimit     int      `json:"rework_limit,omitempty"`
	Diagnostic      string   `json:"diagnostic,omitempty"`
}

func (s ReworkStop) paused(reason string) ReworkStop {
	s.ShouldPause, s.Reason = true, reason
	return s
}

// judgeGateWindow applies the persisted progress and ceiling rules to a gate
// window whose latest entry is the judged result. limit is resolved only when
// progress holds, so an invalid ceiling fails only where it would apply.
func judgeGateWindow(window []GateReworkEntry, limit func() (int, error)) (ReworkStop, error) {
	latest := window[len(window)-1]
	stop := ReworkStop{CurrentBlockers: boundedBlockers(latest.Blockers)}
	sets := make([]map[string]struct{}, 0, len(window))
	for _, entry := range window {
		sets = append(sets, entry.Blockers)
	}
	if len(window) > 1 {
		stop.PriorBlockers = boundedBlockers(window[len(window)-2].Blockers)
	}
	if (isReworkRole(latest.Role) && len(latest.Blockers) == 0) || !ReworkHistoryMadeProgress(sets) {
		return stop.paused(noProgressReason(sets)), nil
	}
	n, err := limit()
	if err != nil {
		return ReworkStop{}, err
	}
	stop.ReworkCount, stop.ReworkLimit = trailingReworks(window), n
	if stop.ReworkCount > n {
		return stop.paused(PauseReasonReworkLimit), nil
	}
	return stop, nil
}

// noProgressReason names a rework that did not shrink. An identity that an
// earlier result in the window cleared and the latest result reopened is
// recurring_blocker; unchanged, growing and empty-on-failure sets are
// no_progress.
func noProgressReason(sets []map[string]struct{}) string {
	for id := range sets[len(sets)-1] {
		if reopened(sets[:len(sets)-1], id) {
			return PauseReasonRecurringBlocker
		}
	}
	return PauseReasonNoProgress
}

// reopened reports whether id was open in one result and absent from a later
// one, so its return in the latest result is a recurrence.
func reopened(earlier []map[string]struct{}, id string) bool {
	open := false
	for _, set := range earlier {
		_, present := set[id]
		if open && !present {
			return true
		}
		open = open || present
	}
	return false
}

func boundedBlockers(set map[string]struct{}) []string {
	ids := make([]string, 0, len(set))
	for id := range set {
		ids = append(ids, id)
	}
	sort.Strings(ids)
	if len(ids) > maxReportedBlockers {
		ids = ids[:maxReportedBlockers]
	}
	return ids
}

// ReworkStopEvaluator derives the decision for an entity before any claim or
// launch from the latest GateResult in its current resume window.
type ReworkStopEvaluator struct {
	History     GateResultHistoryReader
	Workflow    *workflow.Service
	ProjectRoot string
}

// evidenceError is a failed evidence, history, identity or config read. Its
// diagnostic is a fixed bounded phrase; the source error stays in the log.
type evidenceError struct {
	diagnostic string
	err        error
}

func (e *evidenceError) Error() string { return e.diagnostic + ": " + e.err.Error() }
func (e *evidenceError) Unwrap() error { return e.err }

// Evaluate returns a continue decision when the window holds no GateResult or
// its latest result is not a rework, so legacy and fresh entities dispatch
// unchanged. Evidence that cannot be read or trusted is an unknown_evidence
// pause, never a continue; a cancelled context stays an error.
func (e ReworkStopEvaluator) Evaluate(ctx context.Context, entityType models.EntityType, key string) (ReworkStop, error) {
	stop, err := e.evaluate(ctx, entityType, key)
	if evidence, ok := unknownEvidence(ctx, err); ok {
		return unknownEvidenceStop(stop, evidence, string(entityType), key), nil
	}
	return stop, err
}

// unknownEvidence reports whether err is an evidence read failure that
// decides a pause. A cancelled context stays an error.
func unknownEvidence(ctx context.Context, err error) (*evidenceError, bool) {
	var evidence *evidenceError
	if err == nil || ctx.Err() != nil || !errors.As(err, &evidence) {
		return nil, false
	}
	return evidence, true
}

// unknownEvidenceStop logs only the fixed evidence classification and returns the
// unknown_evidence pause with its fixed diagnostic. Every caller, including a
// live run after an applied rework, reports this one decision.
func unknownEvidenceStop(stop ReworkStop, evidence *evidenceError, entityType, key string) ReworkStop {
	slog.Warn("rework stop: evidence is unknown, pausing before dispatch",
		"entity_type", entityType, "entity_key", key, "gate", stop.Gate,
		"evidence_class", evidence.diagnostic)
	stop = stop.paused(PauseReasonUnknownEvidence)
	stop.Diagnostic = evidence.diagnostic
	return stop
}

// evidenceLimit resolves the effective rework_limit lazily; an invalid
// ceiling is unknown evidence.
func evidenceLimit(svc *workflow.Service, entityType, gate string) func() (int, error) {
	return func() (int, error) {
		n, err := resolveReworkLimit(svc, entityType, gate)
		if err != nil {
			return 0, &evidenceError{"the effective rework_limit is invalid", err}
		}
		return n, nil
	}
}

func (e ReworkStopEvaluator) evaluate(ctx context.Context, entityType models.EntityType, key string) (ReworkStop, error) {
	latest, found, err := e.History.latestGateSummary(ctx, entityType, key)
	if err != nil {
		return ReworkStop{}, &evidenceError{"persisted gate history is unreadable or malformed", err}
	}
	if !found || !isReworkRole(latest.Role) {
		return ReworkStop{}, nil
	}
	target, ok := e.Workflow.ForLevel(string(entityType)).GetOutcomes(latest.Gate)[latest.OutcomeKey]
	if !ok {
		return ReworkStop{Gate: latest.Gate}, &evidenceError{"the latest rework outcome is not configured at its gate",
			fmt.Errorf("outcome %q of gate %s is not configured", latest.OutcomeKey, latest.Gate)}
	}
	phaseChanged, err := goalPhaseChange(e.Workflow, string(entityType), latest.Gate, target)
	if err != nil {
		return ReworkStop{Gate: latest.Gate, Status: target}, &evidenceError{"goal phase metadata is missing or indeterminate", err}
	}
	if phaseChanged {
		return ReworkStop{Gate: latest.Gate, Status: target}.paused(PauseReasonGoalPhaseChange), nil
	}
	window, err := e.History.ReadGateReworkWindow(ctx, e.ProjectRoot, entityType, key, latest.Gate)
	if err != nil {
		return ReworkStop{Gate: latest.Gate, Status: target}, &evidenceError{"persisted blocker history is unreadable or malformed",
			fmt.Errorf("read persisted blocker history: %w", err)}
	}
	stop, err := judgeGateWindow(window, evidenceLimit(e.Workflow, string(entityType), latest.Gate))
	stop.Gate, stop.Status = latest.Gate, target
	return stop, err
}
