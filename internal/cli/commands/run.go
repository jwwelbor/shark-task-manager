// Package commands provides CLI command implementations.
// This file implements the `shark run <entity-key>` command, which drives an
// entity through its workflow by dispatching AI agents for each status stage.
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
	"github.com/jwwelbor/shark-task-manager/internal/models"
	"github.com/jwwelbor/shark-task-manager/internal/runner"
	"github.com/jwwelbor/shark-task-manager/internal/services"
)

var (
	runDryRun   bool
	runOnce     bool
	runVerbose  bool
	runWorkDir  string
	runWorktree bool
	runSession  string
)

func dispatchPromptAssembler(entityType string) runner.PromptAssembler {
	return runner.PromptAssemblerFunc(func(ctx context.Context, input runner.PromptAssemblyInput) (string, error) {
		prompt, err := assembleDispatchPrompt(input.Instruction, input.AgentType, input.Vars)
		if err == nil && entityType == "bug" {
			workingDir, err := inheritedWorkingDir(input.WorkingDir)
			if err != nil {
				return "", err
			}
			return bugParentProjectInstructions(ctx, prompt, workingDir)
		}
		return prompt, err
	})
}

// inheritedWorkingDir returns the directory an in-process worker will run in.
// Without an explicit one the agent process inherits this process's directory,
// which counts as the parent tree only when it is the project root itself.
func inheritedWorkingDir(workingDir string) (string, error) {
	if workingDir != "" {
		return workingDir, nil
	}
	cwd, err := os.Getwd()
	if err != nil {
		return "", fmt.Errorf("resolve inherited worker working directory: %w", err)
	}
	root, err := cli.FindProjectRoot()
	if err != nil {
		return "", err
	}
	if sameDirectory(cwd, root) {
		return "", nil
	}
	return cwd, nil
}

func sameDirectory(a, b string) bool {
	left, errA := os.Stat(a)
	right, errB := os.Stat(b)
	return errA == nil && errB == nil && os.SameFile(left, right)
}

type runClaimServicer interface {
	services.ParentLeaseTxVerifier
	Claim(ctx context.Context, in services.ClaimInput) (*models.EntityClaim, error)
	Release(ctx context.Context, entityType, entityKey, sessionID, outcome string, force bool) (bool, error)
	Heartbeat(ctx context.Context, entityType, entityKey, sessionID string, progress *float64, note string) error
	Get(ctx context.Context, entityType, entityKey string) (*models.EntityClaim, error)
	TTL() time.Duration
}

// verifyClaimSession is the sole authorization gate for the Rider coordinator
// surface (--apply-result): per REQ-F-002 ("a gate worker cannot claim,
// advance, release, or force-set workflow state through this coordinator's
// surface"), a caller must hold the ACTIVE claim/lease on the target entity
// under the exact session id it supplies. Before this fix, run_apply_result.go
// only checked --session for non-emptiness — any caller could durably mutate
// workflow state (notes, kickbacks, transitions) for any entity by supplying an
// arbitrary non-empty string, without ever having claimed it. This performs the
// real check (existing claim, matching session, not TTL-expired) and fails
// closed with zero writes on any mismatch — callers MUST call this before
// constructing a gatepersist.Coordinator or touching runner.IngestGateResult.
func verifyClaimSession(ctx context.Context, entityType, entityKey, sessionID string) error {
	if strings.TrimSpace(sessionID) == "" {
		return fmt.Errorf("--session=<authorized-session-id> is required")
	}

	svc := getRunClaimService()
	claim, err := svc.Get(ctx, entityType, entityKey)
	if err != nil {
		return fmt.Errorf("verify claim ownership for %s %s: %w", entityType, entityKey, err)
	}
	if claim == nil {
		return fmt.Errorf("no active claim on %s %s: --session does not authorize a coordinator mutation without a live claim", entityType, entityKey)
	}
	if claim.SessionID != sessionID {
		return fmt.Errorf("--session does not match the active claim session on %s %s", entityType, entityKey)
	}
	if claim.IsExpired(time.Now().UTC(), svc.TTL()) {
		return fmt.Errorf("the claim session on %s %s has expired; re-claim the entity before mutating workflow state", entityType, entityKey)
	}
	return nil
}

var runClaimSvcOverride runClaimServicer

func getRunClaimService() runClaimServicer {
	if runClaimSvcOverride != nil {
		return runClaimSvcOverride
	}
	return cli.GetClaimService()
}

var runCmd = &cobra.Command{
	Use:   "run <entity-key>",
	Short: "Run the orchestration loop for an entity",
	Long: `Drive an entity through its workflow by dispatching AI agents.

The run command reads the current status of the entity, looks up the
orchestrator action for that status, dispatches the appropriate AI agent,
and advances the status upon success. The loop continues until the entity
reaches a terminal status or a pause/wait action is encountered. Automatic
parking exits stop with an error; --dry-run stops without simulating the exit.

Examples:
  shark run E07-F01-001          # Run a task through its workflow
  shark run E07-F01              # Run a feature
  shark run E07                  # Run an epic
  shark run B001                 # Run a bug
  shark run CC-001               # Run a change card
  shark run E07-F01-001 --dry-run    # Preview actions without dispatching
  shark run E07-F01-001 --verbose    # Show detailed stage progress
  shark run E07-F01-001 --worktree   # Run agent in an isolated git worktree

Research gates read the worker's report from the checkout the worker used
(--workdir or --worktree) for non-bug entities too.`,
	Args: cobra.ExactArgs(1),
	RunE: runRun,
}

func init() {
	runCmd.Flags().BoolVar(&runDryRun, "dry-run", false, "Preview actions without dispatching agents or advancing status")
	runCmd.Flags().BoolVar(&runOnce, "once", false, "Stop after dispatching at most one worker (permits leading advance_status and trailing cascade auto-advance)")
	runCmd.Flags().BoolVar(&runVerbose, "verbose", false, "Show detailed stage progress")
	runCmd.Flags().StringVar(&runWorkDir, "workdir", "", "Working directory override for agent processes")
	runCmd.Flags().BoolVar(&runWorktree, "worktree", false, "Create an isolated git worktree for agent dispatch; bug worktrees are retained for evidence")
	runCmd.Flags().String(
		"harness",
		"",
		"Override the resolved harness type (e.g. claude, codex); wins over the active claim and SHARK_HARNESS",
	)
	runCmd.Flags().String(
		"harness-version",
		"",
		"Override the resolved harness version; wins over the active claim and SHARK_HARNESS_VERSION",
	)
	runCmd.Flags().String(
		"harness-model",
		"",
		"Override the resolved harness model; wins over the active claim and SHARK_HARNESS_MODEL",
	)
	runCmd.Flags().StringVar(&runSession, "session", "", "Authorized session id for --apply-result")
	runCmd.Flags().String("route", "", "Override the resolved model class or <launcher>:<model> route for the next worker step")
	runCmd.Flags().String("allow-same-model", "", "Allow a colliding --route on an independent_of review step with an audit reason (1..500 UTF-8 bytes; requires --route)")
	cli.RootCmd.AddCommand(runCmd)
}

func outputRunResult(result *runner.RunResult) error {
	if cli.GlobalConfig.JSON {
		return cli.OutputJSON(result)
	}

	fmt.Printf("Run complete for %s\n", result.EntityKey)
	fmt.Printf("  Outcome:    %s\n", result.Outcome)
	fmt.Printf("  Status:     %s\n", result.FinalStatus)
	fmt.Printf("  Stages:     %d completed\n", result.StagesCompleted)
	fmt.Printf("  Duration:   %s\n", result.TotalDuration)
	fmt.Print(renderReworkStop(result.ReworkStop))
	if result.Error != "" {
		fmt.Printf("  Error:      %s\n", result.Error)
	}
	if result.RefusedReplyPath != "" {
		fmt.Printf("  Reply kept: %s\n", result.RefusedReplyPath)
	}

	if len(result.Stages) > 0 {
		fmt.Println("\nStage details:")
		for i, stage := range result.Stages {
			fmt.Printf("  [%d] %s (%s", i+1, stage.Status, stage.Action)
			if stage.AgentType != "" {
				fmt.Printf(", agent=%s", stage.AgentType)
			}
			if stage.Provider != "" {
				fmt.Printf(", provider=%s", stage.Provider)
			}
			fmt.Printf(", exit=%d, duration=%s)\n", stage.ExitCode, stage.Duration)
			if stage.OutputSummary != "" {
				fmt.Printf("      output: %s\n", runner.TruncateOutput(stage.OutputSummary, 120))
			}
			if stage.GateStatus != nil {
				fmt.Printf("      gate:   phase=%s op=%s retirement=%s elapsed=%.1fs result=%s\n",
					stage.GateStatus.WorkerPhase, stage.GateStatus.NestedOperation,
					stage.GateStatus.RetirementState, stage.GateStatus.ElapsedSeconds,
					stage.GateStatus.ResultLocation)
			}
		}
	}

	return nil
}

func (s *runInvocation) observeProgress(p runner.RunProgress) {
	if s.rec != nil {
		s.rec.Observe(p)
	}
	writeRunRouteProgress(os.Stderr, p)
}

func writeRunRouteProgress(w io.Writer, p runner.RunProgress) {
	switch p.Phase {
	case "action":
		if p.Route == "" {
			return
		}
		if p.ModelClass != "" {
			// Advisory stderr diagnostic; write error cannot affect the primary run result.
			_, _ = fmt.Fprintf(w, "route: %s class=%s source=%s (%s %s)\n", p.Route, p.ModelClass, p.RouteSource, p.EntityKey, p.Status)
		} else {
			_, _ = fmt.Fprintf(w, "route: %s source=%s (%s %s)\n", p.Route, p.RouteSource, p.EntityKey, p.Status)
		}
	case "route_fallback":
		if p.Route == "" {
			return
		}
		// Advisory stderr diagnostic; write error cannot affect the primary run result.
		_, _ = fmt.Fprintf(w, "route fallback: %s -> %s reason=%s attempt=%d (%s %s)\n", p.Route, p.NextRoute, p.FailureClass, p.Attempt, p.EntityKey, p.Status)
	}
}
