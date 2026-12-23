package commands

import (
	"fmt"
	"strings"

	"github.com/jwwelbor/shark-task-manager/internal/cli"
)

func displayValidationReport(report *ValidationReport) {
	fmt.Println("Validating workflow configuration...")
	for _, result := range report.Results {
		printStatusValidationEntry("", result)
		fmt.Println()
	}
	fmt.Println("━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━")
	fmt.Println("Validation Summary")
	fmt.Println("━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━")
	fmt.Printf("Total statuses: %d\nValid: %d\n", report.TotalStatuses, report.ValidCount)
	if report.WarningCount > 0 {
		fmt.Printf("Warnings: %d\n", report.WarningCount)
	}
	if report.ErrorCount > 0 {
		fmt.Printf("Errors: %d\n", report.ErrorCount)
	}
	fmt.Println()
	if report.Valid {
		cli.Success("Validation passed")
		return
	}
	if report.ErrorCount > 0 {
		cli.Error("Validation failed with errors")
		return
	}
	cli.Warning("Validation completed with warnings")
	if !report.StrictMode {
		fmt.Println("Run with --strict to fail on warnings")
	}
}

func displayMultiLevelValidationReport(report *MultiLevelValidationReport) {
	fmt.Println("Validating workflow orchestrator actions...")
	fmt.Println()
	levels := []struct {
		label  string
		report *ValidationReport
	}{
		{"Epic", report.EpicReport},
		{"Feature", report.FeatureReport},
		{"Task", report.TaskReport},
		{"Bug", report.BugReport},
		{"Change", report.ChangeReport},
	}
	for _, lvl := range levels {
		if lvl.report == nil {
			continue
		}
		fmt.Println("━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━")
		fmt.Printf("--- %s Workflow ---\n", lvl.label)
		fmt.Println("━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━")
		displaySingleLevelResults(lvl.report)
		fmt.Println()
	}
	fmt.Println("━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━")
	fmt.Println("Overall Summary")
	fmt.Println("━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━")
	for _, lvl := range levels {
		if lvl.report == nil {
			continue
		}
		status := "VALID"
		if !lvl.report.Valid {
			status = "INVALID"
		}
		fmt.Printf("%-8s %s (%d actions validated)\n", lvl.label+":", status, lvl.report.TotalStatuses)
	}
	fmt.Println()
	if report.Valid {
		cli.Success("Overall: VALID")
		return
	}
	cli.Error("Overall: INVALID")
	if report.StrictMode {
		fmt.Println("(Failed with --strict mode)")
	}
}

func displaySingleLevelResults(report *ValidationReport) {
	if report.TotalStatuses == 0 {
		fmt.Println("  (Using default workflow with no custom orchestrator actions)")
		return
	}
	for _, result := range report.Results {
		printStatusValidationEntry("  ", result)
	}
	fmt.Printf("\n  Summary: %d valid, %d warnings, %d errors\n",
		report.ValidCount, report.WarningCount, report.ErrorCount)
}

func printStatusValidationEntry(indent string, result StatusValidationResult) {
	switch {
	case result.Valid && result.Severity == "":
		fmt.Printf("%s✅ Status %q: Valid\n", indent, result.Status)
		if result.ActionType == "" {
			fmt.Printf("%s   - No orchestrator action (not actionable)\n", indent)
			return
		}
		fmt.Printf("%s   - Action: %s\n", indent, result.ActionType)
		if result.AgentType != "" {
			fmt.Printf("%s   - Agent: %s\n", indent, result.AgentType)
		}
		if len(result.Skills) > 0 {
			skillsList := strings.Join(result.Skills, ", ")
			if len(skillsList) > 50 {
				skillsList = skillsList[:50] + "..."
			}
			fmt.Printf("%s   - Skills: %s\n", indent, skillsList)
		}
	case result.Severity == "warning":
		fmt.Printf("%s⚠️  Status %q: Missing orchestrator_action\n", indent, result.Status)
		fmt.Printf("%s   - %s\n", indent, result.Message)
		if result.Recommendation != "" {
			fmt.Printf("%s   - Recommendation: %s\n", indent, result.Recommendation)
		}
	case result.Severity == "error":
		fmt.Printf("%s❌ Status %q: Invalid orchestrator_action\n", indent, result.Status)
		fmt.Printf("%s   - %s\n", indent, result.Message)
	}
}
