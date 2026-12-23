package commands

import (
	"bufio"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/jwwelbor/shark-task-manager/internal/cli"
	"github.com/jwwelbor/shark-task-manager/internal/config"
	"github.com/jwwelbor/shark-task-manager/internal/services"
	"github.com/spf13/cobra"
)

// taskNextStatusCmd progresses a task to its next workflow status
var taskNextStatusCmd = &cobra.Command{
	Use:   "next-status <task-key>",
	Short: "Progress task to next workflow status",
	Long: `Progress a task through the workflow by selecting from available transitions.

When a task has multiple valid next statuses, this command shows them interactively
and lets you choose. When it selects automatically, a task in a parking status
(for example blocked or on_hold) resumes the status it was parked from, computed
from status history. If history cannot name it, the command fails; inspect
"shark status history" and use "shark status set".
For automation/scripting, use --status to specify the target directly.

Flags:
  --status=<name>   Transition directly to this status (non-interactive)
  --preview         Show available transitions without making changes
  --force           Bypass workflow validation and unmet task prerequisites
  --reason          Required when --force changes the task status

Examples:
  shark task next-status E07-F16-001              Interactive selection
  shark task next-status E07-F16-001 --preview    Show available transitions
  shark task next-status E07-F16-001 --status=ready_for_code_review  Direct transition
  shark task next-status E07-F16-001 --json       JSON output (for scripting)
  shark task next-status E07-F16-001 --preview --force  Preview with unmet prerequisites
  shark task next-status E07-F16-001 --status=development --force --reason="Administrative override"`,
	Args: cobra.ExactArgs(1),
	RunE: runTaskNextStatus,
}

func init() {
	addTaskNextStatusFlags(taskNextStatusCmd)
}

// addTaskNextStatusFlags registers the `task next-status` flags.
func addTaskNextStatusFlags(cmd *cobra.Command) {
	cmd.Flags().String("status", "", "Target status for direct transition (non-interactive)")
	cmd.Flags().Bool("preview", false, "Show available transitions without making changes")
	cmd.Flags().Bool("force", false, "Bypass workflow validation and unmet task prerequisites")
	cmd.Flags().String("reason", "", "Reason for backward transitions or forced status changes")
	cmd.Flags().String("reason-doc", "", "Path to document detailing rejection reason (relative to project root)")
}

// TransitionChoice represents a valid status transition for display
type TransitionChoice struct {
	Number      int      `json:"number"`
	Status      string   `json:"status"`
	Description string   `json:"description,omitempty"`
	Phase       string   `json:"phase,omitempty"`
	AgentTypes  []string `json:"agent_types,omitempty"`
	Color       string   `json:"color,omitempty"`
}

// NextStatusResult contains the result of a next-status operation
type NextStatusResult struct {
	TaskKey              string             `json:"task_key"`
	CurrentStatus        string             `json:"current_status"`
	CurrentPhase         string             `json:"current_phase,omitempty"`
	AvailableTransitions []TransitionChoice `json:"available_transitions"`
	NewStatus            string             `json:"new_status,omitempty"`
	Transitioned         bool               `json:"transitioned"`
	Message              string             `json:"message,omitempty"`
	AutoUnblocked        []string           `json:"auto_unblocked,omitempty"`
}

// taskNextFlags holds the `task next-status` flag values after validation.
type taskNextFlags struct {
	status       string
	preview      bool
	force        bool
	reason       string
	documentPath string
}

func readTaskNextFlags(cmd *cobra.Command) (taskNextFlags, error) {
	var flags taskNextFlags
	flags.status, _ = cmd.Flags().GetString("status")
	flags.preview, _ = cmd.Flags().GetBool("preview")
	flags.force, _ = cmd.Flags().GetBool("force")
	flags.reason, _ = cmd.Flags().GetString("reason")
	reasonDocFlag, _ := cmd.Flags().GetString("reason-doc")

	var err error
	flags.documentPath, err = resolveReasonDoc(reasonDocFlag)
	return flags, err
}

// resolveReasonDoc validates the --reason-doc path; an empty flag is allowed.
func resolveReasonDoc(reasonDoc string) (string, error) {
	if reasonDoc == "" {
		return "", nil
	}
	if err := ValidateRejectionReasonDocPath(reasonDoc); err != nil {
		return "", silentCLIError(1, fmt.Sprintf("Invalid document path: %s", err.Error()), err)
	}

	projectRoot, findErr := cli.FindProjectRoot()
	if findErr != nil {
		return "", fmt.Errorf("failed to find project root: %w", findErr)
	}

	fullPath := filepath.Join(projectRoot, reasonDoc)
	if _, statErr := os.Stat(fullPath); os.IsNotExist(statErr) {
		cli.Error(fmt.Sprintf("Document not found: %s", reasonDoc))
		if !cli.GlobalConfig.JSON {
			cli.Info(fmt.Sprintf("Looked for file at: %s", fullPath))
		}
		return "", cli.NewSilentExitError(1, statErr)
	}
	return reasonDoc, nil
}

// buildTaskNextResult builds the result and transition choices from the
// service response.
func buildTaskNextResult(info *services.NextStatusInfo) NextStatusResult {
	result := NextStatusResult{
		TaskKey:       info.EntityKey,
		CurrentStatus: info.CurrentStatus,
		CurrentPhase:  info.CurrentPhase,
	}
	for i, t := range info.AvailableTransitions {
		result.AvailableTransitions = append(result.AvailableTransitions, TransitionChoice{
			Number:      i + 1,
			Status:      t.TargetStatus,
			Description: t.Description,
			Phase:       t.Phase,
			AgentTypes:  t.AgentTypes,
			Color:       t.Color,
		})
	}
	return result
}

// taskNextRun is the state of one `task next-status` invocation.
type taskNextRun struct {
	svc     taskNextStatusService
	cmd     *cobra.Command
	taskKey string
	flags   taskNextFlags
	info    *services.NextStatusInfo
	result  NextStatusResult
}

func runTaskNextStatus(cmd *cobra.Command, args []string) error {
	// Step 1: Parse arguments
	taskKey, err := NormalizeTaskKey(args[0])
	if err != nil {
		return fmt.Errorf("invalid task key: %w", err)
	}
	flags, err := readTaskNextFlags(cmd)
	if err != nil {
		return err
	}

	// Step 2: Call service to get current status and available transitions
	svc, err := safeCallGetter(newTaskNextStatusService)
	if err != nil {
		return err
	}
	getNextStatus := svc.GetNextStatus
	if flags.force {
		getNextStatus = svc.GetNextStatusIgnoringUnmetDependencies
	}
	info, err := getNextStatus(cmd.Context(), taskKey)
	if err != nil {
		return fmt.Errorf("failed to get task status: %w", err)
	}
	run := &taskNextRun{svc: svc, cmd: cmd, taskKey: taskKey, flags: flags, info: info, result: buildTaskNextResult(info)}

	// Step 3: Choose the mode. A terminal status only ends the command when no
	// transitions are listed.
	switch {
	case len(info.AvailableTransitions) == 0:
		run.result.Message = noTransitionMessage("Task", info)
		return reportNoTransition(run.result.Message, run.result)
	case flags.preview:
		return run.preview()
	case flags.status != "":
		return run.direct()
	case len(info.AvailableTransitions) == 1, !taskInteractiveMode():
		return run.auto()
	default:
		return run.interactive()
	}
}

// transition performs the status change to targetStatus.
func (r *taskNextRun) transition(targetStatus string) error {
	return doTransition(r.svc, r.cmd, r.taskKey, targetStatus, r.flags.force, r.flags.reason, r.flags.documentPath, &r.result)
}

// printChoices prints the task header and its available transitions.
func (r *taskNextRun) printChoices() {
	printStatusHeader("Task", r.info)
	fmt.Println()
	fmt.Println("Available transitions:")
	printTransitions(r.result.AvailableTransitions)
	fmt.Println()
}

// preview shows transitions without making changes.
func (r *taskNextRun) preview() error {
	r.result.Message = "Preview mode - no changes made"

	if cli.GlobalConfig.JSON {
		return cli.OutputJSON(r.result)
	}

	r.printChoices()
	fmt.Println("Use 'shark task next-status " + r.info.EntityKey + "' to transition")
	return nil
}

// direct handles --status, validating it against the available transitions.
func (r *taskNextRun) direct() error {
	targetStatus := r.flags.status
	canonical, valid := findTransition(r.info.AvailableTransitions, targetStatus)
	if valid {
		targetStatus = canonical
	}
	if !valid && !r.flags.force {
		return rejectTransition(r.info, targetStatus)
	}
	return r.transition(targetStatus)
}

// taskInteractiveMode reports whether the project config turns prompts on. A
// config that cannot be read keeps the automatic path, with a warning.
func taskInteractiveMode() bool {
	configPath, err := cli.GetConfigPath()
	if err != nil {
		return false
	}
	cfg, err := config.NewManager(configPath).Load()
	if err != nil {
		slog.Warn("could not read interactive_mode; selecting automatically", "config", configPath, "error", err)
		return false
	}
	return cfg.IsInteractiveModeEnabled()
}

// auto selects the default transition (non-interactive mode).
func (r *taskNextRun) auto() error {
	if cli.GlobalConfig.JSON {
		return r.requireStatusFlag()
	}

	targetStatus, err := resolveDefaultAdvanceTarget(r.cmd.Context(), "task", r.info)
	if err != nil {
		return err
	}
	cli.Info(fmt.Sprintf("Auto-selected next status: %s (from %d options)", targetStatus, len(r.info.AvailableTransitions)))
	return r.transition(targetStatus)
}

// requireStatusFlag answers a JSON call that did not name a target.
func (r *taskNextRun) requireStatusFlag() error {
	r.result.Message = "Use --status=<name> to specify target status for JSON output"
	return cli.OutputJSON(r.result)
}

// interactive prompts the operator to choose a transition.
func (r *taskNextRun) interactive() error {
	if cli.GlobalConfig.JSON {
		return r.requireStatusFlag()
	}

	r.printChoices()

	selection, err := promptForSelection(len(r.info.AvailableTransitions))
	if err != nil {
		cli.Info("Cancelled - no changes made")
		return nil
	}

	return r.transition(r.info.AvailableTransitions[selection-1].TargetStatus)
}

// doTransition calls the service to perform the actual status transition.
func doTransition(svc taskNextStatusService, cmd *cobra.Command, taskKey, targetStatus string, force bool, reason, documentPath string, result *NextStatusResult) error {
	opts := services.TransitionOptions{
		Force:        force,
		Reason:       reason,
		DocumentPath: documentPath,
	}

	transResult, err := svc.TransitionStatus(cmd.Context(), taskKey, targetStatus, opts)
	if err != nil {
		return fmt.Errorf("failed to transition status: %w", err)
	}

	result.NewStatus = transResult.ToStatus
	result.Transitioned = transResult.Transitioned

	// Extract auto-unblocked keys from message if present
	if strings.Contains(transResult.Message, "auto-unblocked:") {
		parts := strings.SplitN(transResult.Message, "auto-unblocked:", 2)
		if len(parts) == 2 {
			for _, k := range strings.Split(strings.TrimSuffix(strings.TrimSpace(parts[1]), ")"), ", ") {
				k = strings.TrimSpace(k)
				if k != "" {
					result.AutoUnblocked = append(result.AutoUnblocked, k)
				}
			}
		}
	}

	if cli.GlobalConfig.JSON {
		result.Message = transResult.Message
		return cli.OutputJSON(result)
	}

	cli.Success(fmt.Sprintf("Transitioned: %s -> %s", result.CurrentStatus, result.NewStatus))
	displayAutoUnblockedTasks(result.AutoUnblocked)
	return nil
}

// printTransitions prints available transitions in a formatted list
func printTransitions(transitions []TransitionChoice) {
	for _, t := range transitions {
		fmt.Printf("  %d) %s", t.Number, t.Status)
		if t.Phase != "" {
			fmt.Printf(" (phase: %s)", t.Phase)
		}
		fmt.Println()
		if t.Description != "" {
			fmt.Printf("     \"%s\"\n", t.Description)
		}
		if len(t.AgentTypes) > 0 {
			fmt.Printf("     Agents: %s\n", strings.Join(t.AgentTypes, ", "))
		}
		fmt.Println()
	}
}

// promptForSelection prompts user to select a transition number
func promptForSelection(max int) (int, error) {
	reader := bufio.NewReader(os.Stdin)
	fmt.Printf("Enter selection [1-%d] or Ctrl+C to cancel: ", max)

	input, err := reader.ReadString('\n')
	if err != nil {
		return 0, err
	}

	input = strings.TrimSpace(input)
	selection, err := strconv.Atoi(input)
	if err != nil || selection < 1 || selection > max {
		return 0, fmt.Errorf("invalid selection")
	}

	return selection, nil
}
