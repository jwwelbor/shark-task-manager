package commands

import (
	"fmt"
	"strings"

	"github.com/spf13/cobra"
)

// validateRunModes prevents malformed or conflicting special operations from
// falling through into the ordinary run lifecycle.
func validateRunModes(cmd *cobra.Command) error {
	modes := []struct {
		name, value string
		active      bool
	}{
		{"review-preview", runReviewPreviewID, runModeActive(cmd, "review-preview", runReviewPreviewID)},
		{"resume-run", runResumeID, cmd.Flags().Changed("resume-run") || runResumeID != ""},
		{"validate-result", runValidateResultPath, cmd.Flags().Changed("validate-result") || runValidateResultPath != ""},
		{"apply-result", runApplyResultPath, cmd.Flags().Changed("apply-result") || runApplyResultPath != ""},
		{"tracker-ledger-env", "enabled", runTrackerLedgerEnv},
	}
	count := 0
	for _, mode := range modes {
		if mode.active {
			count++
		}
	}
	if count > 1 {
		return fmt.Errorf("conflicting run operation flags")
	}
	for _, mode := range modes {
		if mode.active && strings.TrimSpace(mode.value) == "" {
			return fmt.Errorf("--%s requires a nonempty value", mode.name)
		}
	}
	return nil
}

func runModeActive(cmd *cobra.Command, name, value string) bool {
	return cmd.Flags().Changed(name) || value != ""
}
