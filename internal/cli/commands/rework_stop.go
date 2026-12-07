package commands

import (
	"context"
	"fmt"
	"strings"

	cli "github.com/jwwelbor/shark-task-manager/internal/cli"
	"github.com/jwwelbor/shark-task-manager/internal/models"
	"github.com/jwwelbor/shark-task-manager/internal/runner"
)

// reworkStopChecker is the read-only seam keyed next, run and apply-result use
// to report the native rework stop decision (E42-F02 REQ-F-005).
type reworkStopChecker interface {
	Evaluate(ctx context.Context, entityType models.EntityType, key string) (runner.ReworkStop, error)
}

// nativeReworkStop builds the production evaluator over persisted GateResult
// history on each call.
type nativeReworkStop struct{}

func (nativeReworkStop) Evaluate(ctx context.Context, entityType models.EntityType, key string) (runner.ReworkStop, error) {
	root, err := cli.FindProjectRoot()
	if err != nil {
		return runner.ReworkStop{}, fmt.Errorf("locate project root: %w", err)
	}
	notes, err := cli.GetNoteService(ctx)
	if err != nil {
		return runner.ReworkStop{}, fmt.Errorf("build GateResult history reader: %w", err)
	}
	evaluator := runner.ReworkStopEvaluator{
		History:     runner.GateResultHistoryReader{Notes: notes},
		Workflow:    cli.GetWorkflowService(),
		ProjectRoot: root,
	}
	return evaluator.Evaluate(ctx, entityType, key)
}

// reworkStops is the production checker; tests replace it.
var reworkStops reworkStopChecker = nativeReworkStop{}

// reworkPause returns the paused run result for an entity whose persisted
// history stops rework, or nil when it may be claimed and launched.
func reworkPause(ctx context.Context, transitioner runner.EntityTransitioner, entityType, key string) (*runner.RunResult, error) {
	stop, err := reworkStops.Evaluate(ctx, models.EntityType(entityType), key)
	if err != nil {
		return nil, fmt.Errorf("check rework stop for %s: %w", key, err)
	}
	if !stop.ShouldPause {
		return nil, nil
	}
	info, err := transitioner.GetNextStatus(ctx, key)
	if err != nil {
		return nil, fmt.Errorf("read status for %s: %w", key, err)
	}
	return &runner.RunResult{EntityKey: key, FinalStatus: info.CurrentStatus, Outcome: "paused", PauseReason: stop.Reason, ReworkStop: &stop}, nil
}

// preflightReworkStop pauses the top-level run before its claim.
func (s *runInvocation) preflightReworkStop(ctx context.Context) (bool, error) {
	paused, err := reworkPause(ctx, s.wiring.transitioner, s.entityType, s.key)
	if err != nil || paused == nil {
		return err != nil, err
	}
	s.result = paused
	return true, outputRunResult(paused)
}

// renderReworkStop is the text form of the decision the JSON output carries.
func renderReworkStop(stop *runner.ReworkStop) string {
	if stop == nil || !stop.ShouldPause {
		return ""
	}
	line := fmt.Sprintf("  Paused:     %s (gate=%s", stop.Reason, stop.Gate)
	if len(stop.CurrentBlockers) > 0 {
		line += ", blockers=" + strings.Join(stop.CurrentBlockers, ",")
	}
	if stop.ReworkLimit > 0 {
		line += fmt.Sprintf(", reworks=%d/%d", stop.ReworkCount, stop.ReworkLimit)
	}
	if stop.Diagnostic != "" {
		line += ", diagnostic=" + stop.Diagnostic
	}
	return line + ")\n"
}
