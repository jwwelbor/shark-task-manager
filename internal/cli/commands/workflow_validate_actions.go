package commands

import (
	"fmt"
	"sort"
	"strings"

	"github.com/jwwelbor/shark-task-manager/internal/cli"
	"github.com/jwwelbor/shark-task-manager/internal/config"
	"github.com/spf13/cobra"
)

// workflowValidateActionsCmd validates all orchestrator actions in the workflow.
var workflowValidateActionsCmd = &cobra.Command{
	Use:   "validate-actions",
	Short: "Validate workflow orchestrator actions",
	Long: `Validate that all orchestrator actions in the workflow configuration are properly defined.

This command checks:
- Action schema correctness (valid action types, required fields)
- Completeness (actionable statuses have actions defined)
- spawn_agent actions have required agent_type and skills
- instruction_templates are non-empty and syntactically valid

Use --strict to fail on warnings (any missing actions).
Use --level to validate only a specific entity level (epic, feature, task).

Exit codes:
  0 - Validation passed (or passed with warnings in non-strict mode)
  1 - Validation failed (errors found or warnings in --strict mode)

Examples:
  shark admin workflow validate-actions                  Validate all levels
  shark admin workflow validate-actions --level=task     Validate only task workflow
  shark admin workflow validate-actions --level=epic     Validate only epic workflow
  shark admin workflow validate-actions --strict         Fail on any warnings
  shark admin workflow validate-actions --json           JSON output`,
	RunE: runWorkflowValidateActions,
}

var (
	validateActionsStrict bool
	validateActionsLevel  string
)

func init() {
	workflowCmd.AddCommand(workflowValidateActionsCmd)
	workflowValidateActionsCmd.Flags().BoolVar(&validateActionsStrict, "strict", false,
		"Fail with exit code 1 if any status lacks an orchestrator action")
	workflowValidateActionsCmd.Flags().StringVar(&validateActionsLevel, "level", "",
		"Filter by entity level (epic, feature, task)")
}

// ValidationReport contains the validation results.
type ValidationReport struct {
	Valid         bool                     `json:"valid"`
	StrictMode    bool                     `json:"strict_mode"`
	TotalStatuses int                      `json:"total_statuses"`
	ValidCount    int                      `json:"valid_count"`
	WarningCount  int                      `json:"warning_count"`
	ErrorCount    int                      `json:"error_count"`
	Results       []StatusValidationResult `json:"results"`
}

// StatusValidationResult contains validation result for a single status.
type StatusValidationResult struct {
	Status         string   `json:"status"`
	Valid          bool     `json:"valid"`
	Severity       string   `json:"severity,omitempty"`
	Message        string   `json:"message,omitempty"`
	Recommendation string   `json:"recommendation,omitempty"`
	ActionType     string   `json:"action_type,omitempty"`
	AgentType      string   `json:"agent_type,omitempty"`
	Skills         []string `json:"skills,omitempty"`
}

// MultiLevelValidationReport contains validation results for all entity levels.
type MultiLevelValidationReport struct {
	Valid         bool              `json:"valid"`
	StrictMode    bool              `json:"strict_mode"`
	EpicReport    *ValidationReport `json:"epic_report,omitempty"`
	FeatureReport *ValidationReport `json:"feature_report,omitempty"`
	TaskReport    *ValidationReport `json:"task_report,omitempty"`
	BugReport     *ValidationReport `json:"bug_report,omitempty"`
	ChangeReport  *ValidationReport `json:"change_report,omitempty"`
}

func runWorkflowValidateActions(cmd *cobra.Command, args []string) error {
	if validateActionsLevel != "" {
		validLevels := map[string]bool{"epic": true, "feature": true, "task": true, "bug": true, "change": true}
		if !validLevels[validateActionsLevel] {
			return fmt.Errorf("invalid level %q: must be one of: epic, feature, task, bug, change", validateActionsLevel)
		}
	}

	configPath, err := cli.GetConfigPath()
	if err != nil {
		return fmt.Errorf("failed to get config path: %w", err)
	}
	multiWorkflow := config.LoadMultiLevelWorkflowOrDefault(configPath)

	if validateActionsLevel != "" {
		return runSingleLevelValidateActions(multiWorkflow, validateActionsLevel)
	}
	return runAllLevelValidateActions(multiWorkflow)
}

func runSingleLevelValidateActions(multiWorkflow *config.MultiLevelWorkflow, level string) error {
	report := validateWorkflowActions(multiWorkflow.GetWorkflowForLevel(level), validateActionsStrict)
	if cli.GlobalConfig.JSON {
		return cli.OutputJSON(report)
	}
	displayValidationReport(report)
	if !report.Valid {
		return cli.NewSilentExitError(1, fmt.Errorf("workflow action validation failed"))
	}
	return nil
}

func runAllLevelValidateActions(multiWorkflow *config.MultiLevelWorkflow) error {
	multiReport := &MultiLevelValidationReport{
		Valid:         true,
		StrictMode:    validateActionsStrict,
		EpicReport:    validateWorkflowActions(multiWorkflow.GetWorkflowForLevel("epic"), validateActionsStrict),
		FeatureReport: validateWorkflowActions(multiWorkflow.GetWorkflowForLevel("feature"), validateActionsStrict),
		TaskReport:    validateWorkflowActions(multiWorkflow.GetWorkflowForLevel("task"), validateActionsStrict),
		BugReport:     validateWorkflowActions(multiWorkflow.GetWorkflowForLevel("bug"), validateActionsStrict),
		ChangeReport:  validateWorkflowActions(multiWorkflow.GetWorkflowForLevel("change"), validateActionsStrict),
	}
	for _, r := range []*ValidationReport{
		multiReport.EpicReport, multiReport.FeatureReport, multiReport.TaskReport,
		multiReport.BugReport, multiReport.ChangeReport,
	} {
		if !r.Valid {
			multiReport.Valid = false
		}
	}
	if cli.GlobalConfig.JSON {
		return cli.OutputJSON(multiReport)
	}
	displayMultiLevelValidationReport(multiReport)
	if !multiReport.Valid {
		return cli.NewSilentExitError(1, fmt.Errorf("workflow action validation failed"))
	}
	return nil
}

func validateWorkflowActions(workflow *config.WorkflowConfig, strict bool) *ValidationReport {
	report := &ValidationReport{StrictMode: strict, Results: make([]StatusValidationResult, 0)}
	statuses := make([]string, 0, len(workflow.StatusMetadata))
	for status := range workflow.StatusMetadata {
		statuses = append(statuses, status)
	}
	sort.Strings(statuses)
	for _, status := range statuses {
		metadata := workflow.StatusMetadata[status]
		result := validateStatusAction(status, &metadata, strict)
		report.Results = append(report.Results, result)
		switch {
		case result.Severity == "error":
			report.ErrorCount++
		case result.Severity == "warning":
			report.WarningCount++
		case result.Valid:
			report.ValidCount++
		}
	}
	report.TotalStatuses = len(statuses)
	report.Valid = report.ErrorCount == 0 && (!strict || report.WarningCount == 0)
	return report
}

func validateStatusAction(status string, metadata *config.StatusMetadata, strict bool) StatusValidationResult {
	result := StatusValidationResult{Status: status, Valid: true}
	if metadata.OrchestratorAction == nil {
		if strings.HasPrefix(status, "ready_for_") {
			result.Valid, result.Severity = false, "warning"
			result.Message = "Missing orchestrator_action (actionable status)"
			result.Recommendation = "Add spawn_agent or wait_for_triage action"
		} else if strict {
			result.Valid, result.Severity = false, "warning"
			result.Message = "Missing orchestrator_action"
		}
		return result
	}
	if err := metadata.OrchestratorAction.ValidateWithContext(status); err != nil {
		result.Valid, result.Severity, result.Message = false, "error", err.Error()
		return result
	}
	action := metadata.OrchestratorAction
	result.ActionType, result.AgentType, result.Skills = action.Action, action.AgentType, action.Skills
	dispatches := action.Action == config.ActionSpawnAgent || action.Action == config.ActionCheckOrResume
	if dispatches && strings.TrimSpace(action.Provider) == "" && strings.TrimSpace(action.Class) == "" {
		result.Valid, result.Severity = false, "warning"
		result.Message = fmt.Sprintf("%s action missing provider or class", action.Action)
		result.Recommendation = "Set class (e.g. deep, balanced, fast) or provider (e.g. anthropic, openai)"
	}
	return result
}
