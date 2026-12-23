package commands

import (
	"context"
	"fmt"
	"strings"

	"github.com/jwwelbor/shark-task-manager/internal/cli"
	"github.com/jwwelbor/shark-task-manager/internal/services"
)

// entityTransitioner is an interface for performing status transitions on entities.
type entityTransitioner interface {
	TransitionStatus(ctx context.Context, key string, targetStatus string, opts services.TransitionOptions) (*services.TransitionResult, error)
}

func printNextInstructions(entityKey string) {
	cli.Info(fmt.Sprintf("Run `shark next %s --json` to get your next instructions.", entityKey))
}

// performEntityTransition executes a status transition via the service layer.
func performEntityTransition(ctx context.Context, svc entityTransitioner, entityKey string, targetStatus string, opts services.TransitionOptions, result *EntityNextStatusResult) error {
	if opts.Force {
		cli.Warning("Workflow validation bypassed with --force")
	}

	transResult, err := svc.TransitionStatus(ctx, entityKey, targetStatus, opts)
	if err != nil {
		return fmt.Errorf("failed to transition status: %w", err)
	}

	result.NewStatus = transResult.ToStatus
	result.Transitioned = true

	if cli.GlobalConfig.JSON {
		result.Message = fmt.Sprintf("Transitioned: %s -> %s", transResult.FromStatus, transResult.ToStatus)
		result.IsBackward = transResult.IsBackward
		result.Reason = transResult.Reason
		result.ChildCount = transResult.ChildCount
		return cli.OutputJSON(result)
	}

	cli.Success(fmt.Sprintf("Transitioned: %s -> %s", transResult.FromStatus, transResult.ToStatus))
	if transResult.IsBackward && transResult.Reason != "" {
		cli.Info(fmt.Sprintf("Reason: %s", transResult.Reason))
	}
	if transResult.ChildCount > 0 {
		cli.Warning(fmt.Sprintf("%d child entities remain in current states.", transResult.ChildCount))
	}
	printNextInstructions(result.EntityKey)
	return nil
}

// EntityNextStatusResult contains the result of a next-status operation for epics/features.
type EntityNextStatusResult struct {
	EntityType           string                   `json:"entity_type"`
	EntityKey            string                   `json:"entity_key"`
	CurrentStatus        string                   `json:"current_status"`
	CurrentPhase         string                   `json:"current_phase,omitempty"`
	AvailableTransitions []EntityTransitionChoice `json:"available_transitions"`
	NewStatus            string                   `json:"new_status,omitempty"`
	Transitioned         bool                     `json:"transitioned"`
	Message              string                   `json:"message,omitempty"`
	IsBackward           bool                     `json:"is_backward,omitempty"`
	Reason               string                   `json:"reason,omitempty"`
	ChildCount           int                      `json:"child_count,omitempty"`
}

// EntityTransitionChoice represents a valid status transition for display.
type EntityTransitionChoice struct {
	Number      int    `json:"number"`
	Status      string `json:"status"`
	Description string `json:"description,omitempty"`
	Phase       string `json:"phase,omitempty"`
}

// buildNextStatusResult constructs an EntityNextStatusResult from service info.
func buildNextStatusResult(entityType string, info *services.NextStatusInfo) *EntityNextStatusResult {
	result := &EntityNextStatusResult{
		EntityType:    entityType,
		EntityKey:     info.EntityKey,
		CurrentStatus: info.CurrentStatus,
		CurrentPhase:  info.CurrentPhase,
	}

	for i, t := range info.AvailableTransitions {
		result.AvailableTransitions = append(result.AvailableTransitions, EntityTransitionChoice{
			Number:      i + 1,
			Status:      t.TargetStatus,
			Description: t.Description,
			Phase:       t.Phase,
		})
	}

	return result
}

// printEntityTransitions prints available transitions in a formatted list.
func printEntityTransitions(transitions []EntityTransitionChoice) {
	for _, t := range transitions {
		fmt.Printf("  %d) %s", t.Number, t.Status)
		if t.Phase != "" {
			fmt.Printf(" (phase: %s)", t.Phase)
		}
		fmt.Println()
		if t.Description != "" {
			fmt.Printf("     \"%s\"\n", t.Description)
		}
		fmt.Println()
	}
}

// noTransitionMessage explains why an entity cannot move, or returns "" when it
// can. A terminal status is reported even when transitions are listed.
func noTransitionMessage(displayName string, info *services.NextStatusInfo) string {
	if info.IsTerminal {
		return fmt.Sprintf("%s is in terminal status '%s' - no transitions available", displayName, info.CurrentStatus)
	}
	if len(info.AvailableTransitions) == 0 {
		return fmt.Sprintf("No valid transitions from status '%s'", info.CurrentStatus)
	}
	return ""
}

// reportNoTransition outputs the result of a command that did not transition.
func reportNoTransition(message string, result interface{}) error {
	if cli.GlobalConfig.JSON {
		return cli.OutputJSON(result)
	}
	cli.Warning(message)
	return nil
}

// printStatusHeader prints an entity's key, current status and phase.
func printStatusHeader(displayName string, info *services.NextStatusInfo) {
	fmt.Printf("\n%s: %s\n", displayName, info.EntityKey)
	fmt.Printf("Current status: %s", info.CurrentStatus)
	if info.CurrentPhase != "" {
		fmt.Printf(" (phase: %s)", info.CurrentPhase)
	}
	fmt.Println()
}

// findTransition returns the listed target matching status without regard to
// case, in its canonical spelling.
func findTransition(transitions []services.TransitionInfoWithAction, status string) (string, bool) {
	for _, t := range transitions {
		if strings.EqualFold(t.TargetStatus, status) {
			return t.TargetStatus, true
		}
	}
	return "", false
}

// rejectTransition reports a target that is not a valid transition.
func rejectTransition(info *services.NextStatusInfo, targetStatus string) error {
	cli.Error(fmt.Sprintf("Invalid transition: '%s' -> '%s'", info.CurrentStatus, targetStatus))
	if !cli.GlobalConfig.JSON {
		fmt.Println()
		fmt.Println("Valid transitions from current status:")
		for _, t := range info.AvailableTransitions {
			fmt.Printf("  - %s\n", t.TargetStatus)
		}
		fmt.Println()
		fmt.Println("Use --force to bypass workflow validation")
	}
	return cli.NewSilentExitError(1, fmt.Errorf("invalid transition"))
}

// printTransitionSummary prints the human result of setting a status.
func printTransitionSummary(displayName string, result *services.TransitionResult) {
	cli.Success(fmt.Sprintf("%s %s: %s -> %s", displayName, result.EntityKey, result.FromStatus, result.ToStatus))
	if result.IsBackward && result.Reason != "" {
		cli.Info(fmt.Sprintf("Reason: %s", result.Reason))
	}
	if result.IsForced {
		cli.Warning("Workflow validation was bypassed with --force")
	}
	if result.ChildCount > 0 {
		cli.Warning(fmt.Sprintf("%d child entities remain in current states.", result.ChildCount))
	}
	printNextInstructions(result.EntityKey)
}
