package commands

import (
	"fmt"
	"strings"
	"time"

	"github.com/jwwelbor/shark-task-manager/internal/cli"
	"github.com/jwwelbor/shark-task-manager/internal/config"
	"github.com/jwwelbor/shark-task-manager/internal/models"
	"github.com/jwwelbor/shark-task-manager/internal/services"
	"github.com/pterm/pterm"
)

var epicListHeaders = []string{"Key", "Title", "Status", "Progress", "Priority", "Size"}

const epicListTitleColIdx = 1

func buildEpicListRows(epics []EpicWithProgress) [][]string {
	rows := make([][]string, 0, len(epics))
	for _, epic := range epics {
		rows = append(rows, []string{
			epic.Key,
			"",
			string(epic.Status),
			fmt.Sprintf("%.0f%%", epic.ProgressPct),
			string(epic.Priority),
			formatSize(epic.Size),
		})
	}
	titleMax := availableTitleWidth(cli.GetConsoleWidth(), epicListHeaders, rows, epicListTitleColIdx)
	for i, epic := range epics {
		rows[i][epicListTitleColIdx] = truncateToWidth(epic.Title, titleMax)
	}
	return rows
}

func renderEpicListTable(epics []EpicWithProgress) {
	tableData := pterm.TableData{epicListHeaders}
	for _, row := range buildEpicListRows(epics) {
		tableData = append(tableData, row)
	}
	_ = pterm.DefaultTable.WithHasHeader().WithData(tableData).Render()
}

func buildEpicPlanningBasicInfo(info *services.EpicDisplayInfo) [][]string {
	epic := info.Epic
	basicInfo := [][]string{
		{"Title", epic.Title},
		{"Status", fmt.Sprintf("%s (workflow)", string(epic.Status))},
	}
	if info.Phase != "" {
		basicInfo = append(basicInfo, []string{"Phase", info.Phase})
	}
	if info.PhaseDescription != "" {
		basicInfo = append(basicInfo, []string{"Phase Description", info.PhaseDescription})
	}
	if epic.Priority != "" {
		basicInfo = append(basicInfo, []string{"Priority", string(epic.Priority)})
	}
	if info.ResolvedPath != "" {
		basicInfo = append(basicInfo, []string{"Path", info.ResolvedPath})
	}
	if epic.Description != nil && *epic.Description != "" {
		basicInfo = append(basicInfo, []string{"Description", *epic.Description})
	}
	if epic.BusinessValue != nil {
		basicInfo = append(basicInfo, []string{"Business Value", string(*epic.BusinessValue)})
	}
	if epic.Size != nil {
		basicInfo = append(basicInfo, []string{"Size", formatSize(epic.Size)})
	}
	return basicInfo
}

func renderEpicPlanningSpecific(info *services.EpicDisplayInfo) {
	if info.WorkflowPosition != nil {
		renderWorkflowPosition(info.WorkflowPosition)
	}
	if len(info.Features) == 0 {
		pterm.Info.Println("No features yet (epic is still being refined)")
		return
	}
	fmt.Println()
	pterm.DefaultSection.Printf("Features (%d total)", len(info.Features))
	fmt.Println()
	tableData := pterm.TableData{{"Key", "Title", "Status", "Tasks", "Phase"}}
	for _, fi := range info.Features {
		phase := fi.Phase
		if phase == "" {
			phase = "-"
		}
		tableData = append(tableData, []string{
			fi.Feature.Key, fi.Feature.Title, string(fi.Feature.Status),
			fmt.Sprintf("%d", fi.TaskCount), phase,
		})
	}
	_ = pterm.DefaultTable.WithHasHeader().WithData(tableData).Render()
}

func renderWorkflowPosition(pos *services.WorkflowPosition) {
	pterm.DefaultSection.Println("Workflow Position")
	fmt.Println()
	for i, st := range pos.Statuses {
		marker := "  "
		if i == pos.CurrentIndex {
			marker = "> "
		}
		label := st
		if i < pos.CurrentIndex {
			label = fmt.Sprintf("%s (done)", st)
		}
		fmt.Printf("%s%s\n", marker, label)
	}
	fmt.Println()
}

func renderEpicPlanningWithTags(info *services.EpicDisplayInfo, tags []string) {
	basicInfo := appendTagsToBasicInfo(buildEpicPlanningBasicInfo(info), tags)
	RenderEntity(EntityDisplayOptions{
		EntityType:         "epic",
		Key:                info.Epic.Key,
		Status:             string(info.Epic.Status),
		BasicInfo:          basicInfo,
		ValidTransitions:   info.ValidTransitions,
		OrchestratorAction: info.OrchestratorAction,
		RelatedDocs:        info.RelatedDocs,
		Notes:              info.Notes,
		ContextData:        info.ContextData,
		RenderSpecific: func() {
			renderEpicPlanningSpecific(info)
		},
	})
}

func buildEpicAggregationBasicInfo(epic *models.Epic, progress float64, path, filename string) [][]string {
	info := [][]string{
		{"Title", epic.Title},
		{"Status", fmt.Sprintf("%s (calculated)", string(epic.Status))},
		{"Priority", string(epic.Priority)},
		{"Progress", fmt.Sprintf("%.0f%%", progress)},
	}
	if path != "" {
		info = append(info, []string{"Path", path})
	}
	if filename != "" {
		info = append(info, []string{"Filename", filename})
	}
	if epic.Description != nil && *epic.Description != "" {
		info = append(info, []string{"Description", *epic.Description})
	}
	if epic.BusinessValue != nil {
		info = append(info, []string{"Business Value", string(*epic.BusinessValue)})
	}
	if epic.Size != nil {
		info = append(info, []string{"Size", formatSize(epic.Size)})
	}
	return info
}

func renderRollupTable(title string, rollup map[string]int) {
	if len(rollup) == 0 {
		return
	}
	pterm.DefaultSection.Println(title)
	fmt.Println()
	rollupInfo := make([][]string, 0, len(rollup))
	for st, count := range rollup {
		rollupInfo = append(rollupInfo, []string{strings.ToTitle(st), fmt.Sprintf("%d", count)})
	}
	_ = pterm.DefaultTable.WithData(rollupInfo).Render()
	fmt.Println()
}

func renderEpicImpediments(blockedTasks []*models.Task, approvalBacklogCount int) {
	if len(blockedTasks) == 0 && approvalBacklogCount == 0 {
		return
	}
	pterm.DefaultSection.Println("Impediments & Risks")
	fmt.Println()
	if len(blockedTasks) > 0 {
		fmt.Printf("Blocked Tasks (%d):\n", len(blockedTasks))
		for _, task := range blockedTasks {
			fmt.Printf("  - %s: %s%s%s\n", task.Key, task.Title, formatBlockedAge(task), formatBlockedReason(task))
		}
	}
	if approvalBacklogCount > 0 {
		fmt.Printf("Approval Backlog: %d task(s) waiting for review\n", approvalBacklogCount)
	}
	fmt.Println()
}

func formatBlockedReason(task *models.Task) string {
	if task.BlockedReason != nil && *task.BlockedReason != "" {
		return fmt.Sprintf(" - %s", *task.BlockedReason)
	}
	return ""
}

func formatBlockedAge(task *models.Task) string {
	if !task.BlockedAt.Valid || task.BlockedAt.Time.IsZero() {
		return ""
	}
	ageDuration := time.Since(task.BlockedAt.Time)
	if ageDuration.Hours() < 1 {
		return fmt.Sprintf(" (<%d min old)", int(ageDuration.Minutes()))
	}
	if ageDuration.Hours() < 24 {
		return fmt.Sprintf(" (%.1f hours old)", ageDuration.Hours())
	}
	return fmt.Sprintf(" (%.1f days old)", ageDuration.Hours()/24)
}

func renderEpicAggregationSpecific(featureRollup, taskRollup map[string]int, blockedTasks []*models.Task, approvalBacklogCount int, features []FeatureWithDetails) {
	renderRollupTable("Feature Status Rollup", featureRollup)
	renderRollupTable("Task Rollup", taskRollup)
	renderEpicImpediments(blockedTasks, approvalBacklogCount)

	if len(features) == 0 {
		pterm.Info.Println("No features found for this epic")
		return
	}
	pterm.DefaultSection.Println("Features")
	fmt.Println()
	headers := []string{"Key", "Title", "Status", "Progress", "Tasks"}
	const titleColIdx = 1
	titles := make([]string, len(features))
	rows := make([][]string, 0, len(features))
	for i, feature := range features {
		titles[i] = feature.Title
		progress, taskDisplay := fmt.Sprintf("%.0f%%", feature.ProgressPct), fmt.Sprintf("%d", feature.TaskCount)
		if feature.IsPlanning {
			progress, taskDisplay = "(planning)", "-"
		}
		rows = append(rows, []string{feature.Key, "", string(feature.Status), progress, taskDisplay})
	}
	titleMax := availableTitleWidth(cli.GetConsoleWidth(), headers, rows, titleColIdx)
	for i := range rows {
		rows[i][titleColIdx] = truncateToWidth(titles[i], titleMax)
	}
	tableData := pterm.TableData{headers}
	for _, r := range rows {
		tableData = append(tableData, r)
	}
	_ = pterm.DefaultTable.WithHasHeader().WithData(tableData).Render()
}

func renderEpicDetailsWithTags(epic *models.Epic, data *EpicGetData, orchestratorAction *config.PopulatedAction, tags []string) {
	validTransitions := GetValidTransitions(string(epic.Status), data.WorkflowCfg)
	basicInfo := appendTagsToBasicInfo(buildEpicAggregationBasicInfo(epic, data.EpicProgress, data.DirPath, data.Filename), tags)
	RenderEntity(EntityDisplayOptions{
		EntityType:         "epic",
		Key:                epic.Key,
		Status:             string(epic.Status),
		BasicInfo:          basicInfo,
		ValidTransitions:   validTransitions,
		OrchestratorAction: orchestratorAction,
		RelatedDocs:        data.RelatedDocs,
		Notes:              data.EpicNotes,
		ContextData:        data.EpicContext,
		RenderSpecific: func() {
			renderEpicAggregationSpecific(data.FeatureRollup, data.TaskRollup, data.BlockedTasks, data.ApprovalBacklogCount, data.FeaturesWithDetails)
		},
	})
}

func formatStatusBreakdownParts(breakdown map[string]int, statuses []string) []string {
	var parts []string
	for _, st := range statuses {
		if count, ok := breakdown[st]; ok && count > 0 {
			parts = append(parts, fmt.Sprintf("%d %s", count, st))
		}
	}
	return parts
}

func renderIncompleteEpicCompletion(result *services.EpicCompleteResult) error {
	if cli.GlobalConfig.JSON {
		if err := cli.OutputJSON(result); err != nil {
			return err
		}
		return cli.NewSilentExitError(3, fmt.Errorf("cannot complete epic with incomplete tasks"))
	}
	cli.Warning("Cannot complete epic with incomplete tasks")
	fmt.Printf("\nTotal tasks: %d\nStatus breakdown: ", result.TotalCount)
	fmt.Println(strings.Join(formatStatusBreakdownParts(result.StatusBreakdown, []string{"todo", "in_progress", "blocked", "ready_for_review"}), ", "))
	fmt.Println("\nFeature breakdown:")
	for featureKey, d := range result.IncompleteDetails {
		printFeatureIncompleteLine(featureKey, d)
	}
	fmt.Println()
	cli.Info("Use --force to complete all tasks regardless of status")
	return cli.NewSilentExitError(3, fmt.Errorf("cannot complete epic with incomplete tasks"))
}

func printFeatureIncompleteLine(featureKey string, d services.FeatureIncompleteDetails) {
	if d.IncompleteCount == 0 {
		fmt.Printf("  %s: %d tasks (all ready_for_review or completed)\n", featureKey, d.TotalTasks)
		return
	}
	fmt.Printf("  %s: %d tasks (%d incomplete)", featureKey, d.TotalTasks, d.IncompleteCount)
	if parts := formatStatusBreakdownParts(d.StatusBreakdown, []string{"todo", "in_progress", "blocked"}); len(parts) > 0 {
		fmt.Printf(" (%s)", strings.Join(parts, ", "))
	}
	fmt.Println()
}
