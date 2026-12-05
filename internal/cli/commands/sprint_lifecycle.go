package commands

import (
	"bytes"
	"fmt"
	"strings"
	"text/template"
	"time"

	"github.com/jwwelbor/shark-task-manager/internal/cli"
	"github.com/jwwelbor/shark-task-manager/internal/fileops"
	"github.com/jwwelbor/shark-task-manager/internal/models"
	"github.com/jwwelbor/shark-task-manager/internal/services"
	"github.com/jwwelbor/shark-task-manager/internal/templates"
	"github.com/spf13/cobra"
)

// runSprintCreate handles the `shark sprint create` command.
func runSprintCreate(cmd *cobra.Command, args []string) error {
	// Step 1: Parse arguments
	name := strings.TrimSpace(args[0])
	if name == "" {
		return fmt.Errorf("sprint name cannot be empty")
	}

	startStr, _ := cmd.Flags().GetString("start")
	endStr, _ := cmd.Flags().GetString("end")
	goal, _ := cmd.Flags().GetString("goal")

	// Parse dates
	startDate, err := time.Parse("2006-01-02", startStr)
	if err != nil {
		return fmt.Errorf("invalid start date format (use YYYY-MM-DD): %w", err)
	}

	endDate, err := time.Parse("2006-01-02", endStr)
	if err != nil {
		return fmt.Errorf("invalid end date format (use YYYY-MM-DD): %w", err)
	}

	// Step 2: Call service
	svc := getSprintLifecycleService()
	input := services.CreateSprintInput{
		Name:      name,
		Goal:      goal,
		StartDate: startDate,
		EndDate:   endDate,
	}

	sprint, err := svc.CreateSprint(cmd.Context(), input)
	if err != nil {
		return err
	}

	writeSprintFile(sprint)

	// Step 3: Format output
	if cli.GlobalConfig.JSON {
		return cli.OutputJSON(sprint)
	}

	cli.Success(fmt.Sprintf("Created sprint %s: %s", sprint.Key, sprint.Name))
	return nil
}

// writeSprintFile writes the sprint markdown file. Failures are non-fatal: they
// are reported as warnings and never block sprint creation.
func writeSprintFile(sprint *models.Sprint) {
	projectRoot, err := cli.FindProjectRoot()
	if err != nil {
		cli.Warning(fmt.Sprintf("sprint created but markdown file skipped: could not find project root: %v", err))
		return
	}
	content, err := renderSprintTemplate(sprint)
	if err != nil {
		cli.Warning(fmt.Sprintf("sprint created but template failed: %v", err))
		return
	}
	writer := fileops.NewEntityFileWriter()
	if _, err := writer.WriteEntityFile(fileops.WriteOptions{
		Content:        content,
		ProjectRoot:    projectRoot,
		FilePath:       sprint.FilePath,
		Verbose:        cli.GlobalConfig.Verbose,
		EntityType:     "sprint",
		UseAtomicWrite: false,
		Logger:         func(msg string) { cli.Info(msg) },
	}); err != nil {
		cli.Warning(fmt.Sprintf("sprint created but file not written: %v", err))
	}
}

type sprintTemplateData struct {
	SprintKey string
	Name      string
	Goal      string
	StartDate string
	EndDate   string
	Date      string
}

func renderSprintTemplate(sprint *models.Sprint) ([]byte, error) {
	raw, err := templates.ReadFileTemplate("sprint.md")
	if err != nil {
		return nil, fmt.Errorf("sprint template not found: %w (run 'shark admin install-shark-data' to customize file templates)", err)
	}
	data := sprintTemplateData{
		SprintKey: sprint.Key,
		Name:      sprint.Name,
		Goal:      sprint.Goal,
		StartDate: sprint.StartDate.Format("2006-01-02"),
		EndDate:   sprint.EndDate.Format("2006-01-02"),
		Date:      time.Now().Format("2006-01-02"),
	}
	tmpl, err := template.New("sprint").Parse(string(raw))
	if err != nil {
		return nil, fmt.Errorf("failed to parse sprint template: %w", err)
	}
	var buf bytes.Buffer
	if err := tmpl.Execute(&buf, data); err != nil {
		return nil, fmt.Errorf("failed to render sprint template: %w", err)
	}
	return buf.Bytes(), nil
}

// runSprintGet handles the `shark sprint get` command.
func runSprintGet(cmd *cobra.Command, args []string) error {
	// Step 1: Parse
	key := args[0]
	ctx := cmd.Context()

	// Step 2: Call service
	svc := getSprintLifecycleService()
	sprint, err := svc.GetSprint(ctx, key)
	if err != nil {
		return err
	}

	// Step 3: Format output
	if cli.GlobalConfig.JSON {
		return cli.OutputJSON(sprint)
	}

	// Human-readable output
	info := [][]string{
		{"Key", sprint.Key},
		{"Name", sprint.Name},
		{"Status", string(sprint.Status)},
		{"Start Date", sprint.StartDate.Format("2006-01-02")},
		{"End Date", sprint.EndDate.Format("2006-01-02")},
	}

	if sprint.Goal != "" {
		info = append(info, []string{"Goal", sprint.Goal})
	}

	info = append(info, []string{"Created", sprint.CreatedAt.Format(time.RFC3339)})
	info = append(info, []string{"Updated", sprint.UpdatedAt.Format(time.RFC3339)})

	RenderEntity(EntityDisplayOptions{
		EntityType: "sprint",
		Key:        sprint.Key,
		Status:     string(sprint.Status),
		BasicInfo:  info,
	})
	return nil
}

// runSprintList handles the `shark sprint list` command.
func runSprintList(cmd *cobra.Command, args []string) error {
	// Step 1: Parse
	statusStr, _ := cmd.Flags().GetString("status")

	var filters *services.SprintListFilters
	if statusStr != "" {
		filters = &services.SprintListFilters{
			Status: statusStr,
		}
	}

	// Step 2: Call service
	svc := getSprintLifecycleService()
	sprints, err := svc.ListSprints(cmd.Context(), filters)
	if err != nil {
		return err
	}

	// Step 3: Format output
	if cli.GlobalConfig.JSON {
		return cli.OutputJSON(sprints)
	}

	if len(sprints) == 0 {
		cli.Info("No sprints found")
		return nil
	}

	return printSprintTable(sprints)
}

// runSprintUpdate handles the `shark sprint update` command.
func runSprintUpdate(cmd *cobra.Command, args []string) error {
	// Step 1: Parse
	key := args[0]

	updates := services.UpdateSprintInput{}

	if cmd.Flags().Changed("name") {
		name, _ := cmd.Flags().GetString("name")
		updates.Name = &name
	}

	if cmd.Flags().Changed("goal") {
		goal, _ := cmd.Flags().GetString("goal")
		updates.Goal = &goal
	}

	if cmd.Flags().Changed("end") {
		endStr, _ := cmd.Flags().GetString("end")
		endDate, err := time.Parse("2006-01-02", endStr)
		if err != nil {
			return fmt.Errorf("invalid end date format (use YYYY-MM-DD): %w", err)
		}
		updates.EndDate = &endDate
	}

	if updates.Name == nil && updates.Goal == nil && updates.EndDate == nil {
		return fmt.Errorf("at least one update flag is required (--name, --goal, or --end)")
	}

	// Step 2: Call service
	svc := getSprintLifecycleService()
	sprint, err := svc.UpdateSprint(cmd.Context(), key, updates)
	if err != nil {
		return err
	}

	// Step 3: Format output
	if cli.GlobalConfig.JSON {
		return cli.OutputJSON(sprint)
	}

	cli.Success(fmt.Sprintf("Updated sprint %s", sprint.Key))
	return nil
}

// runSprintDelete handles the `shark sprint delete` command.
func runSprintDelete(cmd *cobra.Command, args []string) error {
	// Step 1: Parse
	key := args[0]
	force, _ := cmd.Flags().GetBool("force")

	svc := getSprintLifecycleService()

	// Confirm deletion unless --force
	if !force {
		sprint, err := svc.GetSprint(cmd.Context(), key)
		if err != nil {
			return err
		}
		if !confirmSprintDelete(sprint) {
			cli.Info("Delete cancelled")
			return nil
		}
	}

	// Step 2: Call service
	if err := svc.DeleteSprint(cmd.Context(), key); err != nil {
		return err
	}

	// Step 3: Format output
	if cli.GlobalConfig.JSON {
		return cli.OutputJSON(map[string]string{"deleted": key})
	}

	cli.Success(fmt.Sprintf("Deleted sprint %s", key))
	return nil
}

// runSprintStart handles the `shark sprint start` command.
func runSprintStart(cmd *cobra.Command, args []string) error {
	// Step 1: Parse
	key := args[0]

	// Step 2: Call service
	svc := getSprintLifecycleService()
	sprint, err := svc.StartSprint(cmd.Context(), key)
	if err != nil {
		return err
	}

	// Step 3: Format output
	if cli.GlobalConfig.JSON {
		// REQ-F-009 AC-T1: warning is omitted in --json mode; JSON contract is unchanged.
		return cli.OutputJSON(sprint)
	}

	cli.Success(fmt.Sprintf("Started sprint %s (%s)", sprint.Key, sprint.Name))

	// REQ-F-009: soft warning when any active assignment has sprint_order = NULL.
	// Non-blocking: failure to count doesn't prevent sprint start output.
	nullCount, countErr := svc.CountNullSprintOrder(cmd.Context(), sprint.Key)
	if countErr == nil && nullCount > 0 {
		// Advisory only: the sprint already started, so a failed stdout write
		// must not change the result; the write error is discarded.
		_, _ = fmt.Printf("Warning: %d items have no sprint order. Use `shark sprint reorder` to set pull priority.\n", nullCount)
	}

	return nil
}

// runSprintClose handles the `shark sprint close` command.
// Delegates to CloseSprintWithCarryover for atomic close + carryover support (T-E19-F03-007).
func runSprintClose(cmd *cobra.Command, args []string) error {
	// Step 1: Parse
	key := args[0]
	carryoverFlag, _ := cmd.Flags().GetString("carryover")

	// Step 2: Call service
	svc := getSprintLifecycleService()
	result, err := svc.CloseSprintWithCarryover(cmd.Context(), key, services.CarryoverMode(carryoverFlag))
	if err != nil {
		return err
	}

	// Step 3: Format output
	if cli.GlobalConfig.JSON {
		return cli.OutputJSON(result)
	}

	cli.Success(fmt.Sprintf("Closed sprint %s (%s)", result.Sprint.Key, result.Sprint.Name))
	fmt.Printf("  Completed: %d  Carried over: %d  Dropped: %d\n",
		result.CompletedCount, result.CarriedOverCount, result.DroppedCount)
	if result.NextSprintKey != "" {
		fmt.Printf("  Incomplete entities moved to: %s\n", result.NextSprintKey)
	}
	// Print order-preserved status (TC-022): present for both carryover modes.
	if result.CarryoverPreserved {
		fmt.Println("  Order preserved: yes")
	} else {
		fmt.Println("  Order preserved: no")
	}
	return nil
}

func runSprintGoalReview(cmd *cobra.Command, args []string) error {
	goal, _ := cmd.Flags().GetString("goal")
	before, _ := cmd.Flags().GetString("before")
	after, _ := cmd.Flags().GetString("after")
	reviewer, _ := cmd.Flags().GetString("reviewer")
	outcome, _ := cmd.Flags().GetString("outcome")
	review, err := getSprintLifecycleService().SubmitSprintGoalReview(cmd.Context(), services.SubmitSprintGoalReviewInput{SprintKey: args[0], Goal: goal, BeforeResult: before, AfterResult: after, Reviewer: reviewer, Outcome: models.SprintGoalReviewOutcome(outcome)})
	if err != nil {
		return err
	}
	if cli.GlobalConfig.JSON {
		return cli.OutputJSON(review)
	}
	cli.Success(fmt.Sprintf("Recorded %s goal review for sprint %s", review.Outcome, args[0]))
	return nil
}

// runSprintArchive handles the `shark sprint archive` command.
func runSprintArchive(cmd *cobra.Command, args []string) error {
	// Step 1: Parse
	key := args[0]

	// Step 2: Call service
	svc := getSprintLifecycleService()
	sprint, err := svc.ArchiveSprint(cmd.Context(), key)
	if err != nil {
		return err
	}

	// Step 3: Format output
	if cli.GlobalConfig.JSON {
		return cli.OutputJSON(sprint)
	}

	cli.Success(fmt.Sprintf("Archived sprint %s (%s)", sprint.Key, sprint.Name))
	return nil
}

// confirmSprintDelete prompts the user to confirm deletion of a sprint.
func confirmSprintDelete(sprint *models.Sprint) bool {
	fmt.Printf("Delete sprint %s (%s)? This action cannot be undone. (yes/no): ", sprint.Key, sprint.Name)
	var response string
	_, _ = fmt.Scanln(&response)
	return strings.ToLower(response) == "yes"
}

// sprintListHeaders / sprintListNameColIdx define the sprint list table layout.
// NAME is the variable-width column; truncated to fit console width.
var sprintListHeaders = []string{"KEY", "NAME", "STATUS", "START DATE", "END DATE"}

const sprintListNameColIdx = 1

// printSprintTable formats and prints sprints as a table.
// NAME column is truncated to fit the configured console_width, matching
// the pattern used by epic/feature/task/bug list views.
func printSprintTable(sprints []*models.Sprint) error {
	rows := make([][]string, 0, len(sprints))
	for _, s := range sprints {
		rows = append(rows, []string{
			s.Key,
			"", // name placeholder; filled below after width is computed
			string(s.Status),
			s.StartDate.Format("2006-01-02"),
			s.EndDate.Format("2006-01-02"),
		})
	}

	nameMax := availableTitleWidth(cli.GetConsoleWidth(), sprintListHeaders, rows, sprintListNameColIdx)
	for i, s := range sprints {
		rows[i][sprintListNameColIdx] = truncateToWidth(s.Name, nameMax)
	}

	cli.OutputTable(sprintListHeaders, rows)
	return nil
}
