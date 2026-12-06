package commands

import (
	"crypto/sha256"
	"fmt"

	cli "github.com/jwwelbor/shark-task-manager/internal/cli"
	"github.com/jwwelbor/shark-task-manager/internal/gatepersist"
	"github.com/jwwelbor/shark-task-manager/internal/models"
	"github.com/jwwelbor/shark-task-manager/internal/runner"
	"github.com/spf13/cobra"
)

var runValidateResultPath string

func init() {
	runCmd.Flags().StringVar(&runValidateResultPath, "validate-result", "", "Validate a bug development success proposal without applying it")
}

func runValidateResult(cmd *cobra.Command, entityType, entityKey string) error {
	if entityType != "bug" {
		return fmt.Errorf("--validate-result requires a bug")
	}
	if runSession == "" {
		return fmt.Errorf("--validate-result requires --session")
	}
	data, err := readBoundedEnvelopeFile(runValidateResultPath)
	if err != nil {
		return fmt.Errorf("read --validate-result: %w", err)
	}
	next, err := cli.GetBugService().GetNextStatus(cmd.Context(), entityKey)
	if err != nil {
		return err
	}
	req := runner.GateIngestRequest{EnvelopeBytes: data, Coordinator: &gatepersist.Coordinator{}, EntityKey: entityKey, EntityType: models.EntityTypeBug, SourceStatus: next.CurrentStatus, Gate: next.CurrentStatus, OutcomeRoles: next.OutcomeRoles, Outcomes: next.Outcomes}
	if err := runner.ValidateBugDevelopmentProposal(req); err != nil {
		return fmt.Errorf("validate-result: %w", err)
	}
	digest := sha256.Sum256(data)
	return cli.OutputJSON(map[string]string{"result": "valid", "sha256": fmt.Sprintf("%x", digest)})
}
