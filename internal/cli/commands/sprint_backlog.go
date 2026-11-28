package commands

import (
	"fmt"
	"sort"
	"strings"
	"unicode"

	"github.com/jwwelbor/shark-task-manager/internal/cli"
	"github.com/jwwelbor/shark-task-manager/internal/services"
	wf "github.com/jwwelbor/shark-task-manager/internal/workflow"
	"github.com/spf13/cobra"
)

// runSprintBacklog handles `shark sprint backlog <sprint-key>`.
// F07: supports --view=ordered|grouped and --include-completed flags.
// The view default (ordered for active sprints, grouped otherwise) is determined
// by the service — the CLI passes View="" when --view is not set (AC-T1 equivalent).
func runSprintBacklog(cmd *cobra.Command, args []string) error {
	// Step 1: Parse
	sprintKey := args[0]
	entityType, _ := cmd.Flags().GetString("type")
	blockedOnly, _ := cmd.Flags().GetBool("blocked")

	// F07: view flag — pass "" when not changed so service can auto-detect.
	view := ""
	if cmd.Flags().Changed("view") {
		view, _ = cmd.Flags().GetString("view")
	}

	includeCompleted, _ := cmd.Flags().GetBool("include-completed")
	showAll, _ := cmd.Flags().GetBool("all")
	if showAll {
		includeCompleted = true
	}

	// Step 2: Call service
	svc := getSprintAssignmentService()
	backlog, err := svc.GetSprintBacklog(cmd.Context(), sprintKey, services.BacklogOptions{
		EntityType:       entityType,
		BlockedOnly:      blockedOnly,
		View:             view,
		IncludeCompleted: includeCompleted,
	})
	if err != nil {
		return err
	}

	// Step 3: Format
	if cli.GlobalConfig.JSON {
		return cli.OutputJSON(backlog)
	}
	return printBacklog(backlog)
}

// printBacklog prints the sprint backlog. Dispatches to ordered or grouped view
// based on backlog.View (set by the service).
func printBacklog(backlog *services.SprintBacklog) error {
	if backlog.View == "ordered" {
		return printBacklogOrdered(backlog)
	}
	return printBacklogGrouped(backlog)
}

// formatBacklogSize renders a backlog item's Size pointer for display.
// Returns "-" for nil so unsized entities are visually distinct from
// sized-zero (cx-designer guidance — surfaces sizing-hygiene gaps).
func formatBacklogSize(size *int) string {
	if size == nil {
		return "-"
	}
	return fmt.Sprintf("%d", *size)
}

// sumBacklogSize totals the Size pointers across a slice of backlog items,
// returning the sum, the count of sized items, and the count of unsized items.
func sumBacklogSize(items []*services.BacklogItemView) (total, sized, unsized int) {
	for _, it := range items {
		if it.Size != nil {
			total += *it.Size
			sized++
		} else {
			unsized++
		}
	}
	return total, sized, unsized
}

var (
	backlogOrderedHeaders     = []string{"#", "KEY", "ST", "SIZE", "TITLE"}
	backlogOrderedTitleColIdx = 4
	backlogGroupedHeaders     = []string{"KEY", "ST", "SIZE", "TITLE"}
	backlogGroupedTitleColIdx = 3
)

func workflowLevelForBacklogEntityType(entityType string) string {
	switch strings.ToLower(entityType) {
	case "epic":
		return wf.LevelEpic
	case "feature":
		return wf.LevelFeature
	case "bug":
		return wf.LevelBug
	case "change", "change_card":
		return wf.LevelChange
	case "tech_debt":
		return wf.LevelTechDebt
	default:
		return wf.LevelTask
	}
}

func fallbackStatusToken(status string) string {
	status = strings.TrimSpace(status)
	if status == "" {
		return "?"
	}

	parts := strings.FieldsFunc(status, func(r rune) bool {
		return r == '_' || r == '-' || unicode.IsSpace(r)
	})
	if len(parts) <= 1 {
		runes := []rune(strings.ToUpper(status))
		if len(runes) <= 3 {
			return string(runes)
		}
		return string(runes[:3])
	}

	var b strings.Builder
	for _, part := range parts {
		if part == "" {
			continue
		}
		b.WriteRune(unicode.ToUpper([]rune(part)[0]))
		if b.Len() == 3 {
			break
		}
	}
	if b.Len() == 0 {
		return "?"
	}
	return b.String()
}

func colorizeBacklogStatusToken(token, colorName string) string {
	if cli.GlobalConfig.NoColor || colorName == "" {
		return token
	}

	colorCodes := map[string]string{
		"red":     "\033[31m",
		"green":   "\033[32m",
		"yellow":  "\033[33m",
		"blue":    "\033[34m",
		"magenta": "\033[35m",
		"cyan":    "\033[36m",
		"white":   "\033[37m",
		"gray":    "\033[90m",
		"orange":  "\033[38;5;208m",
		"purple":  "\033[38;5;141m",
	}

	colorCode, found := colorCodes[colorName]
	if !found {
		return token
	}
	return colorCode + token + "\033[0m"
}

func resolveBacklogStatus(item *services.BacklogItemView) (string, string) {
	workflowSvc := cli.GetWorkflowService().ForLevel(workflowLevelForBacklogEntityType(item.EntityType))
	meta := workflowSvc.GetStatusMetadata(item.Status)

	token := meta.DisplayToken
	if token == "" {
		token = fallbackStatusToken(item.Status)
	}
	return token, meta.Color
}

func formatBacklogStatus(item *services.BacklogItemView) string {
	token, color := resolveBacklogStatus(item)
	return colorizeBacklogStatusToken(token, color)
}

func formatBacklogStatusLegend(items []*services.BacklogItemView) string {
	if len(items) == 0 {
		return ""
	}

	type legendEntry struct {
		color    string
		statuses map[string]struct{}
	}
	byToken := make(map[string]*legendEntry)
	for _, item := range items {
		token, color := resolveBacklogStatus(item)
		entry, exists := byToken[token]
		if !exists {
			entry = &legendEntry{
				color:    color,
				statuses: make(map[string]struct{}),
			}
			byToken[token] = entry
		}
		// Entity levels may color one token differently; show it uncolored then.
		if entry.color != color {
			entry.color = ""
		}
		if item.Status != "" {
			entry.statuses[item.Status] = struct{}{}
		}
	}

	tokens := make([]string, 0, len(byToken))
	for token := range byToken {
		tokens = append(tokens, token)
	}
	sort.Strings(tokens)

	parts := make([]string, 0, len(tokens))
	for _, token := range tokens {
		entry := byToken[token]
		statuses := make([]string, 0, len(entry.statuses))
		for st := range entry.statuses {
			statuses = append(statuses, st)
		}
		sort.Strings(statuses)
		label := strings.Join(statuses, "/")
		if label == "" {
			label = "?"
		}
		parts = append(parts, fmt.Sprintf("%s=%s", colorizeBacklogStatusToken(token, entry.color), label))
	}
	return "ST: " + strings.Join(parts, "  ")
}

// printBacklogOrdered prints the sprint pull queue in ordered view (spec §3.5).
//
// Columns: `# | KEY | ST | SIZE | TITLE`. ST uses workflow metadata
// `display_token` when configured and a deterministic fallback when absent.
// AGENT (always empty) and TYPE (already encoded in the KEY prefix:
// E##-F##-### = task, B### = bug, CC-### = change, TD-### = tech-debt)
// were dropped. SIZE is included so operators can size-gate their pulls
// ("can I fit this in before standup?"). TITLE truncates to fit
// console_width via availableTitleWidth, matching other list views.
//
// Position column: integer for ordered items, "~" for unordered items,
// "!N" for blocked items at position N.
func printBacklogOrdered(backlog *services.SprintBacklog) error {
	total, _, unsized := sumBacklogSize(backlog.Items)
	fmt.Printf("\nPull Queue: %s (%s)  —  %.0f%% complete (%d/%d, %d pts",
		backlog.SprintKey, backlog.SprintName,
		backlog.CompletionPercent, backlog.CompletedCount, backlog.TotalCount, total)
	if unsized > 0 {
		fmt.Printf(", %d unsized", unsized)
	}
	fmt.Print(")\n\n")

	if len(backlog.Items) == 0 {
		cli.Info("No entities assigned to this sprint.")
		return nil
	}

	rows := make([][]string, 0, len(backlog.Items))
	for _, item := range backlog.Items {
		posStr := "~"
		if item.SprintOrder != nil {
			posStr = fmt.Sprintf("%d", *item.SprintOrder)
			if strings.Contains(strings.ToLower(item.Status), "blocked") {
				posStr = fmt.Sprintf("!%d", *item.SprintOrder)
			}
		}
		rows = append(rows, []string{
			posStr,
			item.Key,
			formatBacklogStatus(item),
			formatBacklogSize(item.Size),
			"", // title placeholder; filled below once console width is known
		})
	}
	titleMax := availableTitleWidth(cli.GetConsoleWidth(), backlogOrderedHeaders, rows, backlogOrderedTitleColIdx)
	for i, item := range backlog.Items {
		rows[i][backlogOrderedTitleColIdx] = truncateToWidth(item.Title, titleMax)
	}
	cli.OutputTable(backlogOrderedHeaders, rows)
	if legend := formatBacklogStatusLegend(backlog.Items); legend != "" {
		fmt.Println(legend)
	}
	fmt.Println()
	return nil
}

func printBacklogGroup(group *services.BacklogGroup) {
	groupTotal, _, groupUnsized := sumBacklogSize(group.Items)
	fmt.Printf("--- %s (%d items, %d pts", group.StatusCategory, len(group.Items), groupTotal)
	if groupUnsized > 0 {
		fmt.Printf(", %d unsized", groupUnsized)
	}
	fmt.Println(") ---")

	rows := make([][]string, 0, len(group.Items))
	for _, item := range group.Items {
		rows = append(rows, []string{
			item.Key,
			formatBacklogStatus(item),
			formatBacklogSize(item.Size),
			"", // title placeholder
		})
	}
	titleMax := availableTitleWidth(cli.GetConsoleWidth(), backlogGroupedHeaders, rows, backlogGroupedTitleColIdx)
	for i, item := range group.Items {
		rows[i][backlogGroupedTitleColIdx] = truncateToWidth(item.Title, titleMax)
	}
	cli.OutputTable(backlogGroupedHeaders, rows)
	fmt.Println()
}

// printBacklogGrouped prints the sprint backlog as human-readable grouped sections.
//
// Per group, columns are `KEY | ST | SIZE | TITLE`. ST uses workflow metadata
// `display_token` when configured and a deterministic fallback when absent.
// Position (meaningless within a status bucket) and TYPE (encoded in the
// KEY prefix) were dropped. Each group header includes a per-bucket size
// subtotal so the reader can see how loaded each status bucket is without
// mentally aggregating.
func printBacklogGrouped(backlog *services.SprintBacklog) error {
	// Aggregate totals across all groups for the header summary.
	var grandTotal, grandUnsized int
	for _, g := range backlog.Groups {
		t, _, u := sumBacklogSize(g.Items)
		grandTotal += t
		grandUnsized += u
	}
	fmt.Printf("\nBacklog: %s (%s)  —  %.0f%% complete (%d/%d, %d pts",
		backlog.SprintKey, backlog.SprintName,
		backlog.CompletionPercent, backlog.CompletedCount, backlog.TotalCount, grandTotal)
	if grandUnsized > 0 {
		fmt.Printf(", %d unsized", grandUnsized)
	}
	fmt.Print(")\n\n")

	if backlog.TotalCount == 0 {
		cli.Info("No entities assigned to this sprint.")
		return nil
	}

	var legendItems []*services.BacklogItemView
	for _, group := range backlog.Groups {
		if len(group.Items) == 0 {
			continue
		}
		legendItems = append(legendItems, group.Items...)
		printBacklogGroup(group)
	}
	if legend := formatBacklogStatusLegend(legendItems); legend != "" {
		fmt.Printf("%s\n\n", legend)
	}
	return nil
}
