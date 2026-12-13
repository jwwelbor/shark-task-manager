package commands

import (
	"fmt"
	"strings"

	"github.com/spf13/cobra"
)

type runModeSpec struct {
	name, value string
	active      bool
}

// validateRunModes prevents malformed or conflicting special operations,
// explicit capture options, and inapplicable companion flags from falling
// through silently into the ordinary run lifecycle.
func validateRunModes(cmd *cobra.Command) error {
	special := []runModeSpec{
		{"review-preview", runReviewPreviewID, runModeActive(cmd, "review-preview", runReviewPreviewID)},
		{"resume-run", runResumeID, cmd.Flags().Changed("resume-run") || runResumeID != ""},
		{"validate-result", runValidateResultPath, cmd.Flags().Changed("validate-result") || runValidateResultPath != ""},
		{"apply-result", runApplyResultPath, cmd.Flags().Changed("apply-result") || runApplyResultPath != ""},
		{"tracker-ledger-env", "enabled", cmd.Flags().Changed("tracker-ledger-env") || runTrackerLedgerEnv},
	}
	specialActive, activeName := countActiveSpecialModes(special)
	if specialActive > 1 {
		return fmt.Errorf("conflicting run operation flags")
	}
	for _, mode := range special {
		if mode.active && strings.TrimSpace(mode.value) == "" {
			return fmt.Errorf("--%s requires a nonempty value", mode.name)
		}
	}
	if err := validateRunCaptureFlags(cmd, activeName); err != nil {
		return err
	}
	return validateRunCompanionFlags(cmd, special, activeName)
}

func countActiveSpecialModes(modes []runModeSpec) (int, string) {
	count := 0
	activeName := ""
	for _, m := range modes {
		if m.active {
			count++
			activeName = m.name
		}
	}
	return count, activeName
}

func validateRunCaptureFlags(cmd *cobra.Command, activeSpecial string) error {
	captureFlags := []runModeSpec{
		{"candidate-paths-file", runCandidatePathsFile, runModeActive(cmd, "candidate-paths-file", runCandidatePathsFile)},
		{"review-units-file", runReviewUnitsFile, runModeActive(cmd, "review-units-file", runReviewUnitsFile)},
	}
	dryRunActive := cmd.Flags().Changed("dry-run") || runDryRun
	for _, f := range captureFlags {
		if !f.active {
			continue
		}
		if strings.TrimSpace(f.value) == "" {
			return fmt.Errorf("--%s requires a nonempty value", f.name)
		}
		if activeSpecial != "" {
			return fmt.Errorf("--%s cannot be combined with --%s", f.name, activeSpecial)
		}
		if dryRunActive {
			return fmt.Errorf("--%s cannot be combined with --dry-run", f.name)
		}
	}
	return nil
}

func validateRunCompanionFlags(cmd *cobra.Command, special []runModeSpec, activeSpecial string) error {
	modeSet := make(map[string]bool, len(special))
	for _, m := range special {
		modeSet[m.name] = m.active
	}
	companions := []struct {
		name, value, allowedDesc string
		active, allowed          bool
	}{
		{"parent-triage-observation", runParentTriageObservationPath, "--apply-result",
			runModeActive(cmd, "parent-triage-observation", runParentTriageObservationPath), modeSet["apply-result"]},
		{"run-id", runApplyRunID, "--apply-result or --tracker-ledger-env",
			runModeActive(cmd, "run-id", runApplyRunID), modeSet["apply-result"] || modeSet["tracker-ledger-env"]},
		{"session", runSession, "--apply-result, --resume-run, or --validate-result",
			runModeActive(cmd, "session", runSession), modeSet["apply-result"] || modeSet["resume-run"] || modeSet["validate-result"]},
	}
	for _, c := range companions {
		if err := validateCompanionFlag(c.name, c.value, c.allowedDesc, c.active, c.allowed); err != nil {
			return err
		}
	}
	if (cmd.Flags().Changed("worktree") || runWorktree) && activeSpecial != "" {
		return fmt.Errorf("--worktree cannot be combined with --%s", activeSpecial)
	}
	return nil
}

func validateCompanionFlag(name, value, allowedDesc string, active, allowed bool) error {
	if !active {
		return nil
	}
	if strings.TrimSpace(value) == "" {
		return fmt.Errorf("--%s requires a nonempty value", name)
	}
	if !allowed {
		return fmt.Errorf("--%s requires %s", name, allowedDesc)
	}
	return nil
}

func runModeActive(cmd *cobra.Command, name, value string) bool {
	return cmd.Flags().Changed(name) || value != ""
}
