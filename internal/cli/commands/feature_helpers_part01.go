package commands

// feature_helpers.go contains presentation/rendering helpers for feature commands.
// These are display-only functions that live in the command layer (not the service layer).

import (
	"fmt"
	"strings"

	"github.com/jwwelbor/shark-task-manager/internal/cli"
	"github.com/jwwelbor/shark-task-manager/internal/config"
	"github.com/jwwelbor/shark-task-manager/internal/formatters"
	"github.com/jwwelbor/shark-task-manager/internal/models"
	"github.com/jwwelbor/shark-task-manager/internal/status"
	"github.com/jwwelbor/shark-task-manager/internal/workflow"
	"github.com/pterm/pterm"
)

// healthLevel is a typed enum for feature health, decoupled from any
// particular display representation (emoji, color, suffix).
type healthLevel int

const (
	healthHealthy healthLevel = iota // on track
	healthWarning                    // 1-2 blocking tasks
	healthAtRisk                     // 3+ blocking tasks
)

// healthLevelFromCounts derives a healthLevel from a feature's task status
// breakdown. When cfg is nil it falls back to hardcoded behavior matching
// the legacy calculateHealthIndicator implementation.
func healthLevelFromCounts(statusCounts map[string]int, cfg *config.WorkflowConfig) healthLevel {
	if cfg == nil {
		blockedCount := statusCounts[string(models.TaskStatus("blocked"))]
		switch {
		case blockedCount >= 3:
			return healthAtRisk
		case blockedCount >= 1 || statusCounts["ready_for_approval"] > 0:
			return healthWarning
		default:
			return healthHealthy
		}
	}

	blockingCount := 0
	for s, count := range statusCounts {
		if meta, ok := cfg.StatusMetadata[s]; ok && meta.BlocksFeature {
			blockingCount += count
		}
	}
	switch {
	case blockingCount >= 3:
		return healthAtRisk
	case blockingCount >= 1:
		return healthWarning
	default:
		return healthHealthy
	}
}

// healthSuffix returns a non-color signal appended to the Status text so
// colorblind users (and --no-color terminals) still see degraded health
// without relying on hue. Empty for healthy features.
func healthSuffix(l healthLevel) string {
	switch l {
	case healthAtRisk:
		return "!!"
	case healthWarning:
		return "!"
	default:
		return ""
	}
}

// colorByHealthLevel wraps text in an ANSI color matching the health level.
//
// Palette is bright blue (healthy) / yellow (attention) / red (at-risk),
// chosen for distinguishability under red-green color blindness: blue and
// red sit on opposite ends of the spectrum and remain distinct where
// red/green confusion would otherwise collapse them. The "!" / "!!"
// suffix from healthSuffix provides a non-color signal as a second layer
// of redundancy.
//
// Returns text unchanged when useColor is false.
func colorByHealthLevel(text string, l healthLevel, useColor bool) string {
	if !useColor {
		return text
	}
	var color string
	switch l {
	case healthAtRisk:
		color = cli.ColorRed
	case healthWarning:
		color = cli.ColorYellow
	default:
		color = cli.ColorBrightBlue
	}
	return color + text + cli.ColorReset
}

// calculateHealthIndicator calculates health emoji based on status breakdown.
// Returns: 🔴 (at risk, 3+ blocked), 🟡 (attention needed), or 🟢 (healthy).
//
// Retained for the JSON output path (`outputFeatureListJSON`), which exposes
// the emoji string in the `health` field of the API response.
func calculateHealthIndicator(statusCounts map[string]int, cfg *config.WorkflowConfig) string {
	switch healthLevelFromCounts(statusCounts, cfg) {
	case healthAtRisk:
		return "🔴"
	case healthWarning:
		return "🟡"
	default:
		return "🟢"
	}
}

// generateNotesColumn generates status summary notes for feature list.
// Shows counts of tasks in blocking statuses (blocks_feature: true).
func generateNotesColumn(statusCounts map[string]int, cfg *config.WorkflowConfig) string {
	if cfg == nil {
		return legacyFeatureNotes(statusCounts)
	}

	// Config-driven approach: show statuses with blocks_feature: true
	parts := []string{}
	for s, count := range statusCounts {
		if count > 0 {
			if meta, ok := cfg.StatusMetadata[s]; ok && meta.BlocksFeature {
				// Use a friendly label (e.g., "ready_for_approval" -> "ready")
				label := s
				if strings.HasPrefix(s, "ready_for_") {
					label = strings.TrimPrefix(s, "ready_for_")
				}
				parts = append(parts, fmt.Sprintf("%d %s", count, label))
			}
		}
	}

	// Return formatted notes
	if len(parts) == 0 {
		return "[on track]"
	}
	return fmt.Sprintf("[%s]", strings.Join(parts, ", "))
}

// buildFeatureBasicInfo assembles the key-value info table for aggregation mode feature display.
func buildFeatureBasicInfo(feature *models.Feature, data *FeatureGetData) [][]string {
	colorEnabled := !cli.GlobalConfig.NoColor && data.WorkflowService != nil

	// Format feature status with color if available
	featureStatusDisplay := string(feature.Status)
	if colorEnabled {
		formatted := data.WorkflowService.FormatStatusForDisplay(string(feature.Status), true)
		featureStatusDisplay = formatted.Colored
	}
	if feature.StatusOverride {
		featureStatusDisplay += " (manual override)"
	} else {
		featureStatusDisplay += " (calculated)"
	}

	// Feature info - use weighted progress for display
	progressDisplay := fmt.Sprintf("%.0f%%", feature.ProgressPct)
	if data.ProgressInfo != nil {
		progressDisplay = fmt.Sprintf("%.0f%%", data.ProgressInfo.WeightedPct)
	}

	info := [][]string{
		{"Title", feature.Title},
		{"Epic ID", fmt.Sprintf("%d", feature.EpicID)},
		{"Status", featureStatusDisplay},
		{"Progress", progressDisplay},
	}

	if data.DirPath != "" {
		info = append(info, []string{"Path", data.DirPath})
	}

	if data.Filename != "" {
		info = append(info, []string{"Filename", data.Filename})
	}

	if feature.Description != nil && *feature.Description != "" {
		info = append(info, []string{"Description", *feature.Description})
	}
	// E07-F42 REQ-F-006: human display uses "<label> (<num>)" or omits the row entirely.
	if feature.Size != nil {
		info = append(info, []string{"Size", formatSize(feature.Size)})
	}

	return info
}

// renderFeatureAggregationWithTags renders feature details with optional tag display.
// tags==nil means tagSvc unavailable (no Tags line). Empty slice renders "Tags: (none)".
func renderFeatureAggregationWithTags(feature *models.Feature, data *FeatureGetData, orchestratorAction *config.PopulatedAction, tags []string) {
	validTransitions := GetValidTransitions(string(feature.Status), data.WorkflowCfg)

	basicInfo := buildFeatureBasicInfo(feature, data)
	basicInfo = appendTagsToBasicInfo(basicInfo, tags)
	RenderEntity(EntityDisplayOptions{
		EntityType:         "feature",
		Key:                feature.Key,
		Status:             string(feature.Status),
		BasicInfo:          basicInfo,
		ValidTransitions:   validTransitions,
		OrchestratorAction: orchestratorAction,
		RelatedDocs:        data.RelatedDocs,
		Notes:              data.Notes,
		ContextData:        data.ContextData,
		RenderSpecific: func() {
			colorEnabled := !cli.GlobalConfig.NoColor && data.WorkflowService != nil

			// Task status breakdown (workflow-ordered with colored status names)
			renderFeatureStatusBreakdown(data.StatusBreakdown, data.WorkflowService, colorEnabled)

			// Progress breakdown section (weighted vs completion)
			renderFeatureProgressBreakdown(data.ProgressInfo)

			// Work summary section (who's doing what)
			renderFeatureWorkSummary(data.WorkSummary)

			// Action items section (tasks needing attention)
			renderFeatureActionItems(data.ActionItems)

			// Check if all tasks are completed. Use the computed progress value
			// (same source as the Progress row/breakdown above), not the raw
			// persisted cache, so this banner never disagrees with the rest of
			// the page (B047 AC5).
			readinessPct := feature.ProgressPct
			if data.ProgressInfo != nil {
				readinessPct = data.ProgressInfo.WeightedPct
			}
			if len(data.Tasks) > 0 && readinessPct >= 100.0 {
				fmt.Println()
				pterm.Success.Println("All tasks completed! Feature is ready for approval.")
			}

			// Tasks section
			if len(data.Tasks) == 0 {
				fmt.Println()
				pterm.Info.Println("No tasks found for this feature")
				return
			}

			fmt.Println()
			pterm.DefaultSection.Printf("Tasks (%d total)", len(data.Tasks))

			// Use centralized task table formatter
			tableConfig := formatters.FeatureGetTaskTableConfig()
			tableConfig.ColorEnabled = colorEnabled
			_ = formatters.RenderTaskTable(data.Tasks, data.WorkflowService, tableConfig)
		},
	})
}

// renderFeatureStatusBreakdown renders the task status breakdown table.
func renderFeatureStatusBreakdown(statusBreakdown []workflow.StatusCount, workflowService *workflow.Service, colorEnabled bool) {
	if len(statusBreakdown) == 0 {
		return
	}
	pterm.DefaultSection.Println("Task Status Breakdown")
	breakdownData := pterm.TableData{
		{"Status", "Count", "Phase"},
	}
	for _, sc := range statusBreakdown {
		statusDisplay := sc.Status
		if colorEnabled {
			statusDisplay = workflowService.FormatStatusCount(sc, true)
		}
		breakdownData = append(breakdownData, []string{
			statusDisplay,
			fmt.Sprintf("%d", sc.Count),
			sc.Phase,
		})
	}
	_ = pterm.DefaultTable.WithHasHeader().WithData(breakdownData).Render()
}

// renderFeatureProgressBreakdown renders the progress breakdown section.
func renderFeatureProgressBreakdown(progressInfo *status.ProgressInfo) {
	if progressInfo == nil {
		return
	}
	pterm.DefaultSection.Println("Progress Breakdown")
	progressData := pterm.TableData{
		{"Metric", "Value", "Ratio"},
		{"Weighted Progress", fmt.Sprintf("%.0f%%", progressInfo.WeightedPct), progressInfo.WeightedRatio},
		{"Completion", fmt.Sprintf("%.0f%%", progressInfo.CompletionPct), progressInfo.CompletionRatio},
	}
	_ = pterm.DefaultTable.WithHasHeader().WithData(progressData).Render()
}

// renderFeatureWorkSummary renders the work summary section.
func renderFeatureWorkSummary(workSummary *status.WorkSummary) {
	if workSummary == nil || workSummary.TotalTasks == 0 {
		return
	}
	pterm.DefaultSection.Println("Work Summary")
	workData := [][]string{}
	if workSummary.CompletedTasks > 0 {
		workData = append(workData, []string{"\u2705 Completed", fmt.Sprintf("%d/%d", workSummary.CompletedTasks, workSummary.TotalTasks)})
	}
	if workSummary.AgentWork > 0 {
		workData = append(workData, []string{"\U0001F916 Agent Work", fmt.Sprintf("%d tasks", workSummary.AgentWork)})
	}
	if workSummary.HumanWork > 0 {
		workData = append(workData, []string{"\U0001F464 Human Work", fmt.Sprintf("%d tasks", workSummary.HumanWork)})
	}
	if workSummary.BlockedWork > 0 {
		workData = append(workData, []string{"\U0001F6AB Blocked", fmt.Sprintf("%d tasks", workSummary.BlockedWork)})
	}
	if workSummary.NotStarted > 0 {
		workData = append(workData, []string{"\u231B Not Started", fmt.Sprintf("%d tasks", workSummary.NotStarted)})
	}
	if len(workData) > 0 {
		_ = pterm.DefaultTable.WithData(workData).Render()
	}
}

func legacyFeatureNotes(statusCounts map[string]int) string {
	// Fallback to hardcoded behavior if no config
	parts := []string{}
	if blocked := statusCounts[string(models.TaskStatus("blocked"))]; blocked > 0 {
		parts = append(parts, fmt.Sprintf("%d blocked", blocked))
	}
	if ready := statusCounts["ready_for_approval"]; ready > 0 {
		parts = append(parts, fmt.Sprintf("%d ready", ready))
	}
	if len(parts) == 0 {
		return "[on track]"
	}
	return fmt.Sprintf("[%s]", strings.Join(parts, ", "))
}
