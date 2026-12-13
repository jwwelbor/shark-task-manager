package commands

import (
	"context"
	"fmt"
	"io"
	"os"
	"time"

	"github.com/spf13/cobra"

	cli "github.com/jwwelbor/shark-task-manager/internal/cli"
	"github.com/jwwelbor/shark-task-manager/internal/config"
	"github.com/jwwelbor/shark-task-manager/internal/runner"
	"github.com/jwwelbor/shark-task-manager/internal/services"
)

// runLiveness is the lifecycle boundary between the command and its recorder.
type runLiveness interface {
	Start()
	Observe(runner.RunProgress)
	Stop()
	Finish(*runner.RunResult)
}

var newRunLivenessRecorder = func(root, runID, key string, jsonMode bool, start time.Time) runLiveness {
	return runner.NewLivenessRecorder(root, runID, key, jsonMode, start)
}

var observeRunPreflightEntry = func(*runInvocation) {}

// runInvocation carries one `shark run` invocation's state. Teardown reads its
// fields when it runs, never when it is deferred, so the final result,
// lease and recorder are the ones that exist at return time.
type runInvocation struct {
	args       []string
	obs        config.ObservabilityConfig
	runID      string
	entityType string
	key        string
	harness    services.HarnessIdentity
	start      time.Time
	project    string

	result   *runner.RunResult
	lease    *activeRunLease
	rec      runLiveness
	checkout *runCheckout

	wiring runWiring
}

func newRunInvocation(cmd *cobra.Command, args []string) *runInvocation {
	s := &runInvocation{args: args, runID: generateRunID()}
	if cfg, err := cli.GetConfig(); err == nil {
		s.obs = cfg.GetObservability()
	}
	return s
}

// runRun is deliberately a short sequence: short-circuit surfaces, begin the
// observable run, prepare adapters and the lease, then launch the controller.
func runRun(cmd *cobra.Command, args []string) error {
	s := newRunInvocation(cmd, args)
	if handled, err := s.shortCircuit(cmd); handled || err != nil {
		return err
	}
	if err := s.begin(); err != nil {
		return err
	}
	defer s.teardown(cmd.Context(), os.Stderr)
	if paused, err := s.prepare(cmd.Context()); paused || err != nil {
		return err
	}
	return s.launch(cmd.Context())
}

// shortCircuit resolves the entity and handles the surfaces that never
// dispatch: --resume-run, the tracker ledger and --apply-result.
func (s *runInvocation) shortCircuit(cmd *cobra.Command) (bool, error) {
	if err := validateRunModes(cmd); err != nil {
		return true, err
	}
	entityType, normalizedKey, err := ParseGetArgs(s.args)
	if err != nil {
		return true, fmt.Errorf("invalid entity key %q: %w", s.args[0], err)
	}
	s.entityType, s.key = entityType, normalizedKey
	if handled, err := s.handlePreRouteSpecialAction(cmd); handled || err != nil {
		return true, err
	}
	if entityType == "bug" {
		if err := config.ValidateBugEvidenceRoutes(cli.GetWorkflowService().ForLevel("bug").GetWorkflow()); err != nil {
			return true, fmt.Errorf("invalid bug workflow: %w", err)
		}
	}
	if handled, err := s.handlePostRouteSpecialAction(cmd); handled || err != nil {
		return true, err
	}
	if err := validateExplicitCaptureState(cmd.Context(), entityType, runCandidatePathsFile, runReviewUnitsFile); err != nil {
		return true, err
	}
	s.harness, err = harnessOverrideFromFlags(cmd)
	return err != nil, err
}

func (s *runInvocation) handlePreRouteSpecialAction(cmd *cobra.Command) (bool, error) {
	switch {
	case runReviewPreviewID != "":
		return true, runReviewPreview(cmd, s.entityType, s.key)
	case runResumeID != "":
		return true, runResumeRun(cmd.Context(), s.entityType, s.key)
	default:
		return false, nil
	}
}

func (s *runInvocation) handlePostRouteSpecialAction(cmd *cobra.Command) (bool, error) {
	switch {
	case runTrackerLedgerEnv:
		return true, runTrackerLedgerSetup()
	case runValidateResultPath != "":
		return true, runValidateResult(cmd, s.entityType, s.key)
	case runApplyResultSet():
		return true, runApplyResult(cmd, s.entityType, s.key)
	default:
		return false, nil
	}
}

func validateExplicitCaptureState(ctx context.Context, entityType, pathsFile, unitsFile string) error {
	if pathsFile == "" && unitsFile == "" {
		return nil
	}
	if entityType != "bug" {
		return fmt.Errorf("--candidate-paths-file and --review-units-file require a bug entity")
	}
	return runner.ValidateExplicitCapturePrerequisites(ctx, os.Getenv("DEEP_REVIEW_SKILL_DIR"), pathsFile, unitsFile)
}

// begin emits run.start and starts the liveness recorder before any
// preflight, so a run that pauses at a Question block still leaves a log.
func (s *runInvocation) begin() error {
	s.start = time.Now()
	emitRunStart(s.obs, runStartParams{
		Args: s.args, EntityKey: s.key, EntityType: s.entityType,
		DryRun: runDryRun, Worktree: runWorktree, WorktreePath: runWorkDir, RunID: s.runID,
	})
	root, err := cli.FindProjectRoot()
	if err != nil {
		wrapped := fmt.Errorf("failed to locate project root: %w", err)
		result := &runner.RunResult{EntityKey: s.key, Outcome: "failed", Error: wrapped.Error()}
		emitRunEnd(context.Background(), s.obs, s.runID, result, time.Since(s.start).Milliseconds())
		return wrapped
	}
	s.project = root
	s.rec = newRunLivenessRecorder(s.project, s.runID, s.key, cli.GlobalConfig.JSON, s.start)
	s.rec.Start()
	return nil
}

// teardown releases everything begin and launch acquired, in reverse order of
// acquisition: the checkout, the recorder, the lease, then run.end.
func (s *runInvocation) teardown(ctx context.Context, warn io.Writer) {
	s.checkout.cleanup(warn, s.project, s.result)
	if s.rec != nil {
		s.rec.Stop()
		s.rec.Finish(s.result)
	}
	if s.lease != nil {
		outcome := "failed"
		if s.result != nil && s.result.Outcome != "" {
			outcome = s.result.Outcome
		}
		if err := s.lease.Release(outcome); err != nil {
			// Discard the advisory write error so teardown can finish after release fails.
			_, _ = fmt.Fprintf(warn, "warning: failed to release run claim for %s: %v\n", s.key, err)
		}
	}
	r := s.result
	if r == nil {
		r = &runner.RunResult{EntityKey: s.key, Outcome: "failed", Error: "run did not complete"}
	}
	emitRunEnd(ctx, s.obs, s.runID, r, time.Since(s.start).Milliseconds())
}

// pause records a paused result and prints it.
func (s *runInvocation) pause(status string, block *services.QuestionBlock) error {
	s.result = &runner.RunResult{EntityKey: s.key, FinalStatus: status, Outcome: "paused", QuestionBlock: block}
	return outputRunResult(s.result)
}
