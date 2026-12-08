// Package commands provides CLI command implementations.
// This file implements the `shark run <entity-key>` command, which drives an
// entity through its workflow by dispatching AI agents for each status stage.
package commands

import (
	"context"
	"fmt"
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
	runDryRun             bool
	runVerbose            bool
	runWorkDir            string
	runCandidatePathsFile string
	runReviewUnitsFile    string
	runReviewPreviewID    string
	runWorktree           bool
	runResumeID           string
	runSession            string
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

// verifyClaimSession is the sole authorization gate for a Rider coordinator
// surface (--apply-result, --resume-run): per REQ-F-002 ("a gate worker
// cannot claim, advance, release, or force-set workflow state through this
// coordinator's surface"), a caller must hold the ACTIVE claim/lease on the
// target entity under the exact session id it supplies. Before this fix,
// run_apply_result.go and run_resume.go only checked --session for
// non-emptiness — any caller could durably mutate workflow state (notes,
// kickbacks, transitions) for any entity by supplying an arbitrary non-empty
// string, without ever having claimed it. This performs the real check
// (existing claim, matching session, not TTL-expired) and fails closed with
// zero writes on any mismatch — callers MUST call this before constructing a
// gatepersist.Coordinator or touching runner.IngestGateResult at all.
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
(--workdir or --worktree) for non-bug entities too. If an accepted result
cannot apply its transition, an automatically created worktree is kept and
the entity key, per-stage run ID and checkout path are printed. Claim the
reported entity to obtain a new active session, then run:

  shark run <entity-key> --resume-run=<stage-run-id> --session=<active-session-id>

The resume uses the checkout recorded in the run, so --workdir is rejected
with --resume-run for non-bug entities. After the transition applies, only
the checkout Shark created is removed; a --workdir you selected is untouched.`,
	Args: cobra.ExactArgs(1),
	RunE: runRun,
}

func init() {
	runCmd.Flags().BoolVar(&runDryRun, "dry-run", false, "Preview actions without dispatching agents or advancing status")
	runCmd.Flags().BoolVar(&runVerbose, "verbose", false, "Show detailed stage progress")
	runCmd.Flags().StringVar(&runReviewPreviewID, "review-preview", "", "Preview a parent-captured review run without dispatching")
	runCmd.Flags().StringVar(&runReviewUnitsFile, "review-units-file", "", "Parent-owned JSON map of per-angle review units and closed inputs")
	runCmd.Flags().StringVar(&runCandidatePathsFile, "candidate-paths-file", "", "Parent-selected JSON array of repository-relative review paths")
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
	runCmd.Flags().StringVar(&runResumeID, "resume-run", "", "Resume an existing GateResult run using its stored result and an active session. Applies a pending transition or verifies an applied one without launching a worker. For a gate_result_v1 stage dispatched by the core runner, the run_id to pass is the PER-STAGE id from that stage's status output (GateStatus.run_id / applyResultOutput.run_id), which is <invocation run_id>-<entity-key>-g<stage-iteration> (see gateStageRunID in internal/runner/controller.go; the entity-key component keeps cascade siblings dispatching the same stage number from colliding on one run directory) — not the bare run_id `shark run` logged at invocation start. Read it back from that stage's output rather than reconstructing it (code-review round-7 Finding 1: each gate_result_v1 stage in one invocation gets its own persistence directory).")
	runCmd.Flags().StringVar(&runSession, "session", "", "Authorized session id for --resume-run")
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
	if len(result.Stages) > 0 {
		fmt.Println("\nStage details:")
		for i, stage := range result.Stages {
			fmt.Print(renderRunStage(i, stage))
		}
	}

	return nil
}

func renderRunStage(index int, stage runner.StageLog) string {
	var rendered strings.Builder
	rendered.WriteString(fmt.Sprintf("  [%d] %s (%s", index+1, stage.Status, stage.Action))
	if stage.AgentType != "" {
		rendered.WriteString(fmt.Sprintf(", agent=%s", stage.AgentType))
	}
	if stage.Provider != "" {
		rendered.WriteString(fmt.Sprintf(", provider=%s", stage.Provider))
	}
	if stage.WouldDispatch {
		rendered.WriteString(fmt.Sprintf(", would dispatch, availability=not checked, no worker launched, duration=%s)\n", stage.Duration))
	} else if stage.Simulated {
		rendered.WriteString(fmt.Sprintf(", simulated, no action executed, duration=%s)\n", stage.Duration))
	} else if stage.ExitCode != nil {
		rendered.WriteString(fmt.Sprintf(", exit=%d, duration=%s)\n", *stage.ExitCode, stage.Duration))
	} else {
		rendered.WriteString(fmt.Sprintf(", duration=%s)\n", stage.Duration))
	}
	if stage.OutputSummary != "" {
		rendered.WriteString(fmt.Sprintf("      output: %s\n", runner.TruncateOutput(stage.OutputSummary, 120)))
	}
	if stage.GateStatus != nil {
		rendered.WriteString(fmt.Sprintf("      gate:   phase=%s op=%s retirement=%s elapsed=%.1fs result=%s\n",
			stage.GateStatus.WorkerPhase, stage.GateStatus.NestedOperation,
			stage.GateStatus.RetirementState, stage.GateStatus.ElapsedSeconds,
			stage.GateStatus.ResultLocation))
	}
	return rendered.String()
}
