package commands

import (
	"context"
	"fmt"
	"io"
	"os"
	"strings"
	"time"

	"github.com/spf13/cobra"

	cli "github.com/jwwelbor/shark-task-manager/internal/cli"
	"github.com/jwwelbor/shark-task-manager/internal/config"
	"github.com/jwwelbor/shark-task-manager/internal/routing"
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
	args              []string
	obs               config.ObservabilityConfig
	runID             string
	entityType        string
	key               string
	harness           services.HarnessIdentity
	routeOverride     string
	allowSameModel    string
	allowSameModelSet bool
	start             time.Time
	project           string

	result   *runner.RunResult
	lease    *activeRunLease
	rec      runLiveness
	worktree *sessionWorktree

	wiring runWiring
}

type sessionWorktree struct {
	creator    runner.WorktreeCreator
	path       string
	entityType string
}

func (w *sessionWorktree) cleanup(warn io.Writer) {
	if w == nil {
		return
	}
	if w.entityType == "bug" {
		fmt.Fprintf(warn, "bug worktree retained for evidence and review: %s\n", w.path)
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	if err := w.creator.RemoveWorktree(ctx, w.path); err != nil {
		// Discard the advisory write error so the completed run result remains intact.
		_, _ = fmt.Fprintf(warn, "warning: failed to remove worktree %s: %v\n", w.path, err)
	}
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

// shortCircuit resolves the entity and handles --apply-result.
func (s *runInvocation) shortCircuit(cmd *cobra.Command) (bool, error) {
	if err := validateRunModes(cmd); err != nil {
		return true, err
	}
	entityType, normalizedKey, err := ParseGetArgs(s.args)
	if err != nil {
		return true, fmt.Errorf("invalid entity key %q: %w", s.args[0], err)
	}
	s.entityType, s.key = entityType, normalizedKey
	if entityType == "bug" {
		if err := config.ValidateBugEvidenceRoutes(cli.GetWorkflowService().ForLevel("bug").GetWorkflow()); err != nil {
			return true, fmt.Errorf("invalid bug workflow: %w", err)
		}
	}
	if runApplyResultSet() {
		return true, runApplyResult(cmd, entityType, normalizedKey)
	}
	s.harness, err = harnessOverrideFromFlags(cmd)
	if err != nil {
		return true, err
	}
	if err := s.parseRouteFlags(cmd); err != nil {
		return true, err
	}
	return false, nil
}

func (s *runInvocation) parseRouteFlags(cmd *cobra.Command) error {
	rawRoute, err := cmd.Flags().GetString("route")
	if err != nil {
		return fmt.Errorf("read --route flag: %w", err)
	}
	s.routeOverride = strings.TrimSpace(rawRoute)
	if s.routeOverride != "" {
		if _, err := routing.ParseTarget(s.routeOverride); err != nil {
			return err
		}
	}
	return s.parseAllowSameModelFlag(cmd)
}

func (s *runInvocation) parseAllowSameModelFlag(cmd *cobra.Command) error {
	if cmd.Flags().Lookup("allow-same-model") == nil || !cmd.Flags().Changed("allow-same-model") {
		return nil
	}
	rawAllow, err := cmd.Flags().GetString("allow-same-model")
	if err != nil {
		return fmt.Errorf("read --allow-same-model flag: %w", err)
	}
	if s.routeOverride == "" {
		return fmt.Errorf("--allow-same-model requires --route")
	}
	if err := routing.ValidateOverrideReason(rawAllow); err != nil {
		return err
	}
	s.allowSameModel = rawAllow
	s.allowSameModelSet = true
	return nil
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
	s.worktree.cleanup(warn)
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

// pauseWithRouteBlock records a pre-claim strict independence pause and prints it.
func (s *runInvocation) pauseWithRouteBlock(status string, block *routing.RouteBlock) error {
	s.result = &runner.RunResult{
		EntityKey:   s.key,
		FinalStatus: status,
		Stages:      make([]runner.StageLog, 0),
		Outcome:     "paused",
		Error:       formatRouteBlockMessage(block),
	}
	return outputRunResult(s.result)
}
