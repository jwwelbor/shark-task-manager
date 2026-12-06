package commands

// feature_helpers.go contains presentation/rendering helpers for feature commands.
// These are display-only functions that live in the command layer (not the service layer).

import (
	"fmt"
	"sort"

	"github.com/jwwelbor/shark-task-manager/internal/cli"
	"github.com/jwwelbor/shark-task-manager/internal/config"
	"github.com/jwwelbor/shark-task-manager/internal/formatters"
	"github.com/jwwelbor/shark-task-manager/internal/models"
	"github.com/jwwelbor/shark-task-manager/internal/services"
	"github.com/jwwelbor/shark-task-manager/internal/status"
	"github.com/pterm/pterm"
)

// FeatureWithTaskCount wraps a Feature model with additional task count information
// used for list display.
type FeatureWithTaskCount struct {
	*models.Feature
	TaskCount    int    `json:"task_count"`
	StatusSource string `json:"status_source"`
}

// FeatureListItemJSON is the JSON output structure for feature list items.
type FeatureListItemJSON struct {
	Key            string      `json:"key"`
	Title          string      `json:"title"`
	EpicID         int64       `json:"epic_id"`
	Status         string      `json:"status"`
	StatusOverride bool        `json:"status_override"`
	Health         string      `json:"health"`
	Progress       interface{} `json:"progress"`
	Notes          string      `json:"notes"`
	TaskCount      int         `json:"task_count"`
}

// FeatureTemplateData holds data for rendering a feature markdown template.
type FeatureTemplateData struct {
	EpicKey     string
	FeatureKey  string
	FeatureSlug string
	Title       string
	Description string
	FilePath    string
	Date        string
}

// filterFeaturesByCompletedStatus filters out completed features unless showAll is true
// or an explicit status filter is set.
func filterFeaturesByCompletedStatus(features []FeatureWithTaskCount, showAll bool, statusFilter string) []FeatureWithTaskCount {
	// If an explicit status filter is set, don't apply default filtering
	if statusFilter != "" {
		return features
	}

	// If showAll is true, return all features
	if showAll {
		return features
	}

	// Default behavior: filter out completed features
	filtered := make([]FeatureWithTaskCount, 0, len(features))
	for _, feature := range features {
		if feature.Status != models.FeatureStatusCompleted {
			filtered = append(filtered, feature)
		}
	}
	return filtered
}

// sortFeatures sorts features by the specified field.
//
// For "progress", the sort key must match what renderFeatureListTable and
// outputFeatureListJSON actually display: the live-computed weighted
// progress (status.CalculateProgress over statusBreakdownBatch), not the
// persisted ProgressPct cache. Using the cache here let the displayed
// percentage and the sort order disagree for the same row whenever the
// cache lagged the live task-status breakdown (B047 AC5). cfg is the same
// workflow config the table/JSON renderers receive; when nil (config
// unavailable), sorting falls back to the cached ProgressPct, matching
// their fallback behavior.
func sortFeatures(features []FeatureWithTaskCount, sortBy string, statusBreakdownBatch map[int64]map[models.TaskStatus]int, cfg *config.WorkflowConfig) {
	switch sortBy {
	case "progress":
		progressPcts := make(map[string]float64, len(features))
		for _, feature := range features {
			if cfg == nil {
				progressPcts[feature.Key] = feature.ProgressPct
				continue
			}
			statusCounts := featureStatusCounts(statusBreakdownBatch[feature.ID])
			progressPcts[feature.Key] = status.CalculateProgress(statusCounts, cfg).WeightedPct
		}
		sort.SliceStable(features, func(i, j int) bool {
			left, right := progressPcts[features[i].Key], progressPcts[features[j].Key]
			if left == right {
				return features[i].Key < features[j].Key
			}
			return left < right
		})
	case "status":
		statusOrder := map[models.FeatureStatus]int{
			models.FeatureStatusDraft:     1,
			models.FeatureStatusActive:    2,
			models.FeatureStatusCompleted: 3,
			models.FeatureStatusArchived:  4,
		}
		sort.Slice(features, func(i, j int) bool {
			return statusOrder[features[i].Status] < statusOrder[features[j].Status]
		})
	default: // "", "key"
		sort.Slice(features, func(i, j int) bool {
			return features[i].Key < features[j].Key
		})
	}
}

// featureStatusCounts converts one feature's task-status batch into the
// string-keyed shape shared by list sorting, table rendering, and JSON output.
func featureStatusCounts(statusBreakdown map[models.TaskStatus]int) map[string]int {
	statusCounts := make(map[string]int, len(statusBreakdown))
	for taskStatus, count := range statusBreakdown {
		statusCounts[string(taskStatus)] = count
	}
	return statusCounts
}

// featureListProgressDisplay is the single feature-list table presentation
// rule for configured task-status progress. Keeping it separate makes the
// table's canonical-workflow dependency directly testable without coupling
// tests to pterm's cached output writer.
func featureListProgressDisplay(feature FeatureWithTaskCount, statusCounts map[string]int, cfg *config.WorkflowConfig) string {
	if cfg == nil {
		return fmt.Sprintf("%.0f%%", feature.ProgressPct)
	}
	progress := status.CalculateProgress(statusCounts, cfg)
	return fmt.Sprintf("%.0f%% (%s)", progress.WeightedPct, progress.WeightedRatio)
}

// buildFeaturePlanningBasicInfo assembles the key-value info table for planning mode feature display.
func buildFeaturePlanningBasicInfo(info *services.FeatureDisplayInfo) [][]string {
	feature := info.Feature
	basicInfo := [][]string{
		{"Title", feature.Title},
		{"Epic ID", fmt.Sprintf("%d", feature.EpicID)},
		{"Status", fmt.Sprintf("%s (workflow)", string(feature.Status))},
	}

	if info.Phase != "" {
		basicInfo = append(basicInfo, []string{"Phase", info.Phase})
	}

	if info.PhaseDescription != "" {
		basicInfo = append(basicInfo, []string{"Phase Description", info.PhaseDescription})
	}

	if info.ResolvedPath != "" {
		basicInfo = append(basicInfo, []string{"Path", info.ResolvedPath})
	}

	if feature.Description != nil && *feature.Description != "" {
		basicInfo = append(basicInfo, []string{"Description", *feature.Description})
	}
	// E07-F42 REQ-F-006: human display uses "<label> (<num>)" or omits the row entirely.
	if feature.Size != nil {
		basicInfo = append(basicInfo, []string{"Size", formatSize(feature.Size)})
	}

	return basicInfo
}

// renderFeaturePlanningWithTags renders a feature in planning mode with optional tag display.
// tags==nil means tagSvc unavailable (no Tags line). Empty slice renders "Tags: (none)".
func renderFeaturePlanningWithTags(info *services.FeatureDisplayInfo, tags []string) {
	basicInfo := buildFeaturePlanningBasicInfo(info)
	basicInfo = appendTagsToBasicInfo(basicInfo, tags)
	RenderEntity(EntityDisplayOptions{
		EntityType:         "feature",
		Key:                info.Feature.Key,
		Status:             string(info.Feature.Status),
		BasicInfo:          basicInfo,
		ValidTransitions:   info.ValidTransitions,
		OrchestratorAction: info.OrchestratorAction,
		RelatedDocs:        info.RelatedDocs,
		Notes:              info.Notes,
		ContextData:        info.ContextData,
		RenderSpecific: func() {
			// Workflow position
			renderFeatureWorkflowPosition(info.WorkflowPosition)

			// Planning mode tasks
			renderFeatureTasksSection(info.Tasks)
		},
	})
}

// renderFeatureWorkflowPosition renders the workflow position section.
func renderFeatureWorkflowPosition(wp *services.WorkflowPosition) {
	if wp == nil {
		return
	}
	pterm.DefaultSection.Println("Workflow Position")
	fmt.Println()

	for i, st := range wp.Statuses {
		marker := "  "
		if i == wp.CurrentIndex {
			marker = "> "
		}
		label := st
		if i < wp.CurrentIndex {
			label = fmt.Sprintf("%s (done)", st)
		}
		fmt.Printf("%s%s\n", marker, label)
	}
	fmt.Println()
}

// renderFeatureTasksSection renders the tasks section for planning mode.
func renderFeatureTasksSection(tasks []*models.Task) {
	if len(tasks) == 0 {
		pterm.Info.Println("No tasks yet (feature is still being refined)")
		return
	}

	fmt.Println()
	pterm.DefaultSection.Printf("Tasks (%d total)", len(tasks))

	// Use centralized task table formatter
	workflowService := cli.GetWorkflowService()
	tableConfig := formatters.FeatureGetTaskTableConfig()
	tableConfig.ColorEnabled = !cli.GlobalConfig.NoColor
	_ = formatters.RenderTaskTable(tasks, workflowService, tableConfig)
}

// renderFeatureListTable renders features as a table.
//
// Health is folded into the Status column: status text is colored by health
// and a `!` / `!!` suffix is appended for non-color signal so colorblind
// users still see the warning without relying on hue. A legend is printed
// below the table when any non-healthy row is shown.
func renderFeatureListTable(features []FeatureWithTaskCount, statusBreakdownBatch map[int64]map[models.TaskStatus]int, cfg *config.WorkflowConfig) {
	// E07-F42: Size column added to feature list table (REQ-F-006).
	headers := []string{"Key", "Title", "Progress", "Status", "Size"}
	const titleColIdx = 1

	if statusBreakdownBatch == nil {
		statusBreakdownBatch = make(map[int64]map[models.TaskStatus]int)
	}

	titles, rows, worstLevel := featureListRows(features, statusBreakdownBatch, cfg)

	titleMax := availableTitleWidth(cli.GetConsoleWidth(), headers, rows, titleColIdx)
	for i := range rows {
		rows[i][titleColIdx] = truncateToWidth(titles[i], titleMax)
	}

	tableData := pterm.TableData{headers}
	for _, r := range rows {
		tableData = append(tableData, r)
	}

	// Render table
	_ = pterm.DefaultTable.WithHasHeader().WithData(tableData).Render()

	// Print legend below the table when any non-healthy row was shown,
	// so the meaning of "!" / "!!" and the color is discoverable at the
	// point of use (not buried in --help).
	if worstLevel > healthHealthy {
		fmt.Println(healthLegend(!cli.GlobalConfig.NoColor))
	}
}

// healthLegend returns a one-line key explaining the "!" / "!!" suffixes
// used in the Status column. When useColor is true the markers are colored
// to match the corresponding row coloring.
func healthLegend(useColor bool) string {
	warn := colorByHealthLevel("!", healthWarning, useColor)
	risk := colorByHealthLevel("!!", healthAtRisk, useColor)
	return fmt.Sprintf("  key:  %s = attention   %s = at-risk", warn, risk)
}

func featureListRows(features []FeatureWithTaskCount, statusBreakdownBatch map[int64]map[models.TaskStatus]int, cfg *config.WorkflowConfig) ([]string, [][]string, healthLevel) {
	// First pass: build rows with empty title cells. Title widths are
	// computed below via availableTitleWidth from the other columns
	// (key, progress, status incl. ANSI color, size).
	titles := make([]string, len(features))
	rows := make([][]string, 0, len(features))
	worstLevel := healthHealthy
	for i, feature := range features {
		titles[i] = feature.Title

		// Get status breakdown from batch result
		statusBreakdown := statusBreakdownBatch[feature.ID]
		if statusBreakdown == nil {
			statusBreakdown = make(map[models.TaskStatus]int)
		}

		// Convert to string-keyed map for progress calculation
		statusCounts := featureStatusCounts(statusBreakdown)

		// Calculate health (folded into Status column color + suffix).
		level := healthLevelFromCounts(statusCounts, cfg)
		if level > worstLevel {
			worstLevel = level
		}

		progressDisplay := featureListProgressDisplay(feature, statusCounts, cfg)

		// Status text + manual-override indicator + non-color health signal.
		statusText := string(feature.Status)
		if feature.StatusOverride {
			statusText += "*"
		}
		statusText += healthSuffix(level)
		statusDisplay := colorByHealthLevel(statusText, level, !cli.GlobalConfig.NoColor)

		rows = append(rows, []string{
			feature.Key,
			"", // title placeholder
			progressDisplay,
			statusDisplay,
			formatSize(feature.Size), // E07-F42 REQ-F-006: Size column
		})
	}

	return titles, rows, worstLevel
}
