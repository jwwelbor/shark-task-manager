package commands

import (
	"fmt"
	"strings"

	"github.com/spf13/cobra"
)

// validateRunModes prevents malformed special operation flags from falling
// through into the ordinary run lifecycle.
func validateRunModes(cmd *cobra.Command) error {
	if (cmd.Flags().Changed("apply-result") || runApplyResultPath != "") && strings.TrimSpace(runApplyResultPath) == "" {
		return fmt.Errorf("--apply-result requires a nonempty value")
	}
	return nil
}
