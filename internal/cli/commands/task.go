package commands

import (
	"context"
	"fmt"

	"github.com/jwwelbor/shark-task-manager/internal/cli"
	"github.com/jwwelbor/shark-task-manager/internal/models"
	"github.com/jwwelbor/shark-task-manager/internal/services"
	"github.com/spf13/cobra"
)

// taskGetServicer is the narrow interface consumed by runTaskGet.
// It covers only the two methods that command uses, enabling test injection.
type taskGetServicer interface {
	GetTaskWithTags(ctx context.Context, key string) (*models.Task, []string, error)
	GetTaskDisplayData(ctx context.Context, task *models.Task) (*services.TaskDisplayData, error)
}

// taskListServicer is the narrow interface consumed by runTaskList.
type taskListServicer interface {
	ListTasks(ctx context.Context, filters services.TaskFilters) ([]*models.Task, error)
}

// taskListSvcOverride is non-nil only during tests.
var taskListSvcOverride taskListServicer

func getTaskListService() taskListServicer {
	if taskListSvcOverride != nil {
		return taskListSvcOverride
	}
	return cli.GetTaskService()
}

// taskGetSvcOverride is non-nil only during tests.
var taskGetSvcOverride taskGetServicer

// getTaskGetService returns the service to use for runTaskGet, preferring the
// test override so that unit tests can inject a mock without a real database.
func getTaskGetService() taskGetServicer {
	if taskGetSvcOverride != nil {
		return taskGetSvcOverride
	}
	return cli.GetTaskServiceWithDocs()
}

// taskCreateServicer is the narrow interface consumed by runTaskCreate.
// E07-F42: split out from the full TaskService to enable test injection for
// create-command tests (e.g., --size flag integration tests).
type taskCreateServicer interface {
	CreateTask(ctx context.Context, input services.CreateTaskInput) (*models.Task, bool, error)
}

// taskCreateSvcOverride is non-nil only during tests.
var taskCreateSvcOverride taskCreateServicer

// getTaskCreateService returns the service to use for runTaskCreate.
func getTaskCreateService() taskCreateServicer {
	if taskCreateSvcOverride != nil {
		return taskCreateSvcOverride
	}
	return cli.GetTaskService()
}

// taskUpdateServicer is the narrow interface consumed by runTaskUpdate.
type taskUpdateServicer interface {
	UpdateTask(ctx context.Context, key string, updates services.TaskUpdates) (*models.Task, error)
}

// taskUpdateSvcOverride is non-nil only during tests.
var taskUpdateSvcOverride taskUpdateServicer

func getTaskUpdateService() taskUpdateServicer {
	if taskUpdateSvcOverride != nil {
		return taskUpdateSvcOverride
	}
	return cli.GetTaskService()
}

var taskCmd = &cobra.Command{Use: "task", Short: "Manage tasks", GroupID: "advanced",
	Long: "Task lifecycle operations: list, create, update, and manage task status."}

var taskListCmd = &cobra.Command{
	Use: "list [EPIC] [FEATURE]", Short: "List tasks",
	Long: "List tasks filtered by status, epic, feature, or agent. Completed tasks hidden by default (use --all).",
	RunE: runTaskList,
}

var taskGetCmd = &cobra.Command{
	Use: "get <task-key>", Short: "Get task details", Args: cobra.ExactArgs(1), RunE: runTaskGet,
}

var taskCreateCmd = &cobra.Command{
	Use:   "create [EPIC] [FEATURE] <title> [flags]",
	Short: "Create a new task",
	Long:  "Create a task with auto key generation.\n\nExamples:\n  shark task create E07 F20 \"Implement auth\"\n  shark task create E07-F20 \"User Service\" --agent=backend --order=2",
	Args:  cobra.RangeArgs(1, 3),
	RunE:  runTaskCreate,
}

var taskDeleteCmd = &cobra.Command{
	Use: "delete <task-key>", Short: "Delete a task",
	Long: "Delete a task (WARNING: cannot be undone, history deleted via CASCADE).",
	Args: cobra.ExactArgs(1), RunE: runTaskDelete,
}

var taskUpdateCmd = &cobra.Command{
	Use:   "update <task-key>",
	Short: "Update a task's properties",
	Long:  "Update task properties (title, description, priority, agent, etc).\n\nExamples:\n  shark task update T-E04-F01-001 --title \"New Title\"\n  shark task update T-E04-F01-001 --priority 1 --agent backend",
	Args:  cobra.ExactArgs(1),
	RunE:  runTaskUpdate,
}

var taskSetStatusCmd = &cobra.Command{
	Use: "set-status <task-key> <status>", Short: "Set task to specific status",
	Long: "Set task status with workflow validation. Use --force to bypass validation.",
	Args: cobra.ExactArgs(2), RunE: runTaskSetStatus,
}

// runTaskList lists tasks with optional filters.
func runTaskList(cmd *cobra.Command, args []string) error {
	return runTaskListWithService(cmd, args, getTaskListService())
}

func runTaskListWithService(cmd *cobra.Command, args []string, svc taskListServicer) error {
	epicKey, _ := cmd.Flags().GetString("epic")
	featureKey, _ := cmd.Flags().GetString("feature")
	var err error
	epicKey, featureKey, err = taskListPositionalFilters(args, epicKey, featureKey)
	if err != nil {
		return err
	}
	status, _ := cmd.Flags().GetString("status")
	agentType, _ := cmd.Flags().GetString("agent")
	showAll, _ := cmd.Flags().GetBool("show-all")
	allFlag, _ := cmd.Flags().GetBool("all")
	showAll = showAll || allFlag
	blocked, _ := cmd.Flags().GetBool("blocked")
	minPriority, _ := cmd.Flags().GetInt("priority-min")
	maxPriority, _ := cmd.Flags().GetInt("priority-max")
	hasRejections, _ := cmd.Flags().GetBool("has-rejections")
	// E28-F05 REQ-F-010: read the repeatable --tag flag.
	// nil when no --tag flags were supplied (AC-T2).
	var tagFilter []string
	if rawTags, err := cmd.Flags().GetStringSlice("tag"); err == nil && len(rawTags) > 0 {
		tagFilter = rawTags
	}

	filters := services.TaskFilters{
		EpicKey: epicKey, FeatureKey: featureKey, Status: status,
		AgentType: agentType, ShowAll: showAll, Blocked: blocked,
		MinPriority: minPriority, MaxPriority: maxPriority,
		Tags: tagFilter, HasRejections: hasRejections,
	}
	tasks, err := svc.ListTasks(cmd.Context(), filters)
	if err != nil {
		return handleEntityServiceError(cmd, cli.GetTagService(), err, models.EntityTypeTask, "")
	}
	if cli.GlobalConfig.JSON {
		return cli.OutputJSON(tasks)
	}
	hintShown, err := maybeShowCompletedTaskHint(cmd, svc, filters, tasks)
	if err != nil {
		return err
	}
	if !hintShown {
		// E07-F42: Size column added to task list table (REQ-F-006).
		// Agent column dropped and Status abbreviated to free width for Title.
		cli.OutputTable(taskListHeaders, buildTaskListRows(tasks))
	}
	return nil
}

func taskListPositionalFilters(args []string, epicKey, featureKey string) (string, string, error) {
	parsedEpic, parsedFeature, err := ParseTaskListArgs(args)
	if err != nil {
		return "", "", err
	}
	if parsedEpic != nil {
		epicKey = *parsedEpic
	}
	if parsedFeature != nil {
		featureKey = normalizeFeatureKey(epicKey, *parsedFeature)
	}
	return epicKey, featureKey, nil
}

var taskListHeaders = []string{"Key", "Title", "St", "Pri", "Size"}

const taskListTitleColIdx = 1

// buildTaskListRows converts a slice of tasks to table rows for list display.
// Extracted for testability (F4 coverage requirement).
// Tasks with RejectionCount > 0 get a ⚠️(N) suffix on their key column so
// reviewers can spot rework-prone tasks at a glance.
//
// Columns: Key | Title | St (abbreviated status) | Pri | Size.
// Agent is intentionally omitted from the list view to keep the row compact;
// `shark task get <key>` still shows it.
func buildTaskListRows(tasks []*models.Task) [][]string {
	// Title is truncated to a width derived from the actual rendered
	// widths of the other columns, so wider terminals show more title
	// without padding the table out artificially when it's short.
	rows := make([][]string, 0, len(tasks))
	for _, t := range tasks {
		key := t.Key
		if ind := formatRejectionIndicator(t.RejectionCount); ind != "" {
			key = t.Key + " " + ind
		}
		rows = append(rows, []string{
			key,
			"", // title placeholder; filled below after width is computed
			abbreviateStatus(string(t.Status)),
			fmt.Sprintf("%d", t.Priority),
			formatSize(t.Size),
		})
	}

	titleMax := availableTitleWidth(cli.GetConsoleWidth(), taskListHeaders, rows, taskListTitleColIdx)
	for i, t := range tasks {
		rows[i][taskListTitleColIdx] = truncateToWidth(t.Title, titleMax)
	}
	return rows
}

// runTaskCreate creates a new task.
func runTaskCreate(cmd *cobra.Command, args []string) error {
	// E07-F42 REQ-F-004: parse --size before calling service; reject invalid values early.
	input := parseCreateTaskInput(cmd, args)
	if sizeStr, _ := cmd.Flags().GetString("size"); sizeStr != "" {
		n, err := models.ParseSize(sizeStr)
		if err != nil {
			return fmt.Errorf("invalid --size value: %w", err)
		}
		input.Size = &n
	}
	body, err := cli.ResolveContentInput(cmd)
	if err != nil {
		return err
	}
	input.Body = body
	svc := getTaskCreateService()
	task, fileWasLinked, err := svc.CreateTask(cmd.Context(), input)
	if err != nil {
		return handleEntityServiceError(cmd, resolveTagService(nil), err, models.EntityTypeTask, "")
	}
	projectRoot, _ := cli.FindProjectRoot()
	filePath := derefString(task.FilePath)
	if cli.GlobalConfig.JSON {
		return cli.OutputJSON(cli.FormatEntityCreationJSON("task", task.Key, task.Title, filePath, projectRoot))
	}
	fmt.Print(cli.FormatEntityCreationMessage("task", task.Key, task.Title, filePath, projectRoot, fileWasLinked))
	return nil
}

// runTaskDelete deletes a task.
func runTaskDelete(cmd *cobra.Command, args []string) error {
	taskKey, err := NormalizeTaskKey(args[0])
	if err != nil {
		return fmt.Errorf("invalid task key: %w", err)
	}
	svc := cli.GetTaskService()
	if err := svc.DeleteTask(cmd.Context(), taskKey); err != nil {
		return err
	}
	if cli.GlobalConfig.JSON {
		return cli.OutputJSON(map[string]string{"deleted": taskKey})
	}
	cli.Success(fmt.Sprintf("Deleted task %s", taskKey))
	return nil
}

// runTaskUpdate updates a task's properties.
func runTaskUpdate(cmd *cobra.Command, args []string) error {
	taskKey, err := NormalizeTaskKey(args[0])
	if err != nil {
		return fmt.Errorf("invalid task key: %w", err)
	}

	updates, err := parseTaskUpdates(cmd)
	if err != nil {
		return err
	}

	// E07-F42 REQ-F-005: three-way dispatch for --size on update.
	//   empty → no-op; "clear" → ClearSize=true; valid → Size=ptr(n).
	if cmd.Flags().Changed("size") {
		sizePtr, clearSize, sizeErr := parseSizeUpdateFlag(cmd)
		if sizeErr != nil {
			return sizeErr
		}
		updates.Size = sizePtr
		updates.ClearSize = clearSize
	}

	svc := getTaskUpdateService()
	task, err := svc.UpdateTask(cmd.Context(), taskKey, updates)
	if err != nil {
		return handleEntityServiceError(cmd, resolveTagService(nil), err, models.EntityTypeTask, taskKey)
	}
	if cli.GlobalConfig.JSON {
		return cli.OutputJSON(task)
	}
	cli.Success(fmt.Sprintf("Updated task %s", task.Key))
	return nil
}

// runTaskSetStatus sets a task to a specific status.
func runTaskSetStatus(cmd *cobra.Command, args []string) error {
	taskKey, err := NormalizeTaskKey(args[0])
	if err != nil {
		return fmt.Errorf("invalid task key: %w", err)
	}
	notes, _ := cmd.Flags().GetString("notes")
	force, _ := cmd.Flags().GetBool("force")
	svc := cli.GetTaskService()
	result, err := svc.TransitionStatus(cmd.Context(), taskKey, args[1], services.TransitionOptions{Force: force, Reason: notes})
	if err != nil {
		return err
	}
	if cli.GlobalConfig.JSON {
		return cli.OutputJSON(result)
	}
	if result.Transitioned {
		cli.Success(fmt.Sprintf("Status: %s -> %s", result.FromStatus, result.ToStatus))
	} else {
		cli.Info(result.Message)
	}
	return nil
}

// resolveTaskID is the EntityKeyResolver used by the `shark task tag`
// subcommand factory. It looks up a task by key through the existing
// TaskService accessor (cli.GetTaskService) and returns the numeric ID.
//
// Split out as a package-level function so the E28-F04 entity_tag_cmd.go
// factory can reference it directly.
func resolveTaskID(ctx context.Context, key string) (int64, error) {
	svc := cli.GetTaskService()
	task, err := svc.GetTask(ctx, key)
	if err != nil {
		return 0, err
	}
	return task.ID, nil
}

func init() {
	taskCmd.Hidden = true // Hidden from top-level help; accessible via 'shark task'
	cli.RootCmd.AddCommand(taskCmd)
	taskCmd.AddCommand(taskListCmd)
	taskCmd.AddCommand(taskGetCmd)
	taskGetCmd.Flags().Bool("completion-details", false, "Display completion metadata details")
	taskCmd.AddCommand(taskCreateCmd)
	taskCmd.AddCommand(taskNextStatusCmd)
	taskCmd.AddCommand(taskDeleteCmd)
	taskCmd.AddCommand(taskUpdateCmd)
	taskCmd.AddCommand(taskSetStatusCmd)
	registerListFlags(taskListCmd)
	registerCreateFlags(taskCreateCmd)
	registerUpdateFlags(taskUpdateCmd)
	taskSetStatusCmd.Flags().Bool("force", false, "Force status change bypassing workflow validation")
	taskSetStatusCmd.Flags().String("notes", "", "Notes to record with status transition")

	// E28-F04 T-006: register the shared `tag add|rm` subcommand. Svc
	// override is nil in production so it falls through to
	// cli.GetTagService() at call time.
	taskCmd.AddCommand(makeEntityTagCmd(models.EntityTypeTask, resolveTaskID, nil))
}
