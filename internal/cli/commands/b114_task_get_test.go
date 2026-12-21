package commands

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/jwwelbor/shark-task-manager/internal/cli"
	"github.com/jwwelbor/shark-task-manager/internal/config"
	"github.com/jwwelbor/shark-task-manager/internal/models"
	"github.com/jwwelbor/shark-task-manager/internal/services"
	"github.com/pterm/pterm"
	"github.com/stretchr/testify/require"
)

type b114GetFixture struct {
	task                              *models.Task
	data                              *services.TaskDisplayData
	tags                              []string
	calls                             []string
	contexts                          []context.Context
	lookupErr, displayErr, contextErr error
	displayTask, actionTask           *models.Task
	action                            *config.PopulatedAction
	contextData                       *models.ContextData
}

func newB114GetFixture() *b114GetFixture {
	return &b114GetFixture{
		task:        b114RichTask(),
		tags:        []string{"alpha", "zeta"},
		data:        b114DisplayData(),
		action:      &config.PopulatedAction{Action: "spawn_agent", AgentType: "developer", Provider: "openai", Model: "model", Effort: "high", Skills: []string{"coding"}, Instruction: "Do the task"},
		contextData: &models.ContextData{OpenQuestions: []string{"A question"}},
	}
}

func b114RichTask() *models.Task {
	size, order := 5, 17
	created := time.Date(2025, 1, 2, 3, 4, 5, 0, time.UTC)
	return &models.Task{
		BaseEntity: models.BaseEntity{
			ID: 1, Key: "T-E07-F01-001", Title: "Rich task", Size: &size, CreatedAt: created,
			FilePath: stringPtr("tasks/rich.md"), Description: stringPtr("Record the task details"),
		},
		Status: "working", Priority: 3, AgentType: stringPtr("qa"), ExecutionOrder: &order,
		BlockedReason: stringPtr("Awaiting an independent check"),
		StartedAt:     sql.NullTime{Time: created.Add(time.Hour), Valid: true},
		CompletedAt:   sql.NullTime{Time: created.Add(2 * time.Hour), Valid: true},
		BlockedAt:     sql.NullTime{Time: created.Add(3 * time.Hour), Valid: true},
	}
}

func b114DisplayData() *services.TaskDisplayData {
	secondPrerequisite := services.RelationshipWithTask{RelationshipType: "depends_on", Direction: "outgoing", TaskKey: "T-E07-F01-009", TaskTitle: "Second prerequisite", TaskStatus: "queued", EntityType: "task"}
	firstPrerequisite := services.RelationshipWithTask{RelationshipType: "depends_on", Direction: "outgoing", TaskKey: "T-E07-F01-002", TaskTitle: "First prerequisite", TaskStatus: "shipped", EntityType: "task"}
	policyBug := services.RelationshipWithTask{RelationshipType: "depends_on", Direction: "outgoing", TaskKey: "B009", TaskTitle: "Policy bug", TaskStatus: "open", EntityType: "bug"}
	blockedTask := services.RelationshipWithTask{RelationshipType: "depends_on", Direction: "incoming", TaskKey: "T-E07-F01-007", TaskTitle: "Blocked task", TaskStatus: "stalled", EntityType: "task"}
	blockedFeature := services.RelationshipWithTask{RelationshipType: "blocks", Direction: "outgoing", TaskKey: "E07-F02", TaskTitle: "Blocked feature", TaskStatus: "draft", EntityType: "feature"}
	relatedChange := services.RelationshipWithTask{RelationshipType: "related_to", Direction: "outgoing", TaskKey: "CC-001", TaskTitle: "Related change", TaskStatus: "open", EntityType: "change"}
	referencingBug := services.RelationshipWithTask{RelationshipType: "references", Direction: "incoming", TaskKey: "B003", TaskTitle: "Referencing bug", TaskStatus: "closed", EntityType: "bug"}
	return &services.TaskDisplayData{
		Dependencies: []*models.Task{
			{BaseEntity: models.BaseEntity{Key: "T-E07-F01-009", Title: "Second prerequisite"}, Status: "queued"},
			{BaseEntity: models.BaseEntity{Key: "T-E07-F01-002", Title: "First prerequisite"}, Status: "shipped"},
		},
		BlockedBy: []services.RelationshipWithTask{secondPrerequisite, firstPrerequisite, policyBug},
		Blocks:    []services.RelationshipWithTask{blockedTask, blockedFeature},
		Relationships: []services.RelationshipWithTask{
			secondPrerequisite, firstPrerequisite, blockedFeature, policyBug, relatedChange, blockedTask, referencingBug,
		},
		RelatedDocs: []*models.Document{
			{Title: "Design", FilePath: "design.md"}, {Title: "Acceptance", FilePath: "acceptance.md"},
		},
		Notes: []*models.EntityNote{
			{NoteType: "comment", Content: "A note", CreatedAt: time.Date(2025, 1, 3, 0, 0, 0, 0, time.UTC)},
			{NoteType: "decision", Content: "A decision", CreatedAt: time.Date(2025, 1, 5, 0, 0, 0, 0, time.UTC)},
		},
	}
}

func (f *b114GetFixture) GetTaskWithTags(ctx context.Context, key string) (*models.Task, []string, error) {
	f.calls = append(f.calls, "task:"+key)
	f.contexts = append(f.contexts, ctx)
	return f.task, f.tags, f.lookupErr
}

func (f *b114GetFixture) GetTaskDisplayData(ctx context.Context, task *models.Task) (*services.TaskDisplayData, error) {
	f.calls = append(f.calls, "display")
	f.contexts = append(f.contexts, ctx)
	f.displayTask = task
	return f.data, f.displayErr
}

func (f *b114GetFixture) install(t *testing.T) {
	t.Helper()
	withTaskGetSvcOverride(t, f)
	oldAction, oldTransitions, oldContext := taskGetResolveAction, taskGetTransitions, taskGetContext
	t.Cleanup(func() {
		taskGetResolveAction, taskGetTransitions, taskGetContext = oldAction, oldTransitions, oldContext
	})
	taskGetResolveAction = func(ctx context.Context, task *models.Task) *config.PopulatedAction {
		f.calls = append(f.calls, "action")
		f.contexts = append(f.contexts, ctx)
		f.actionTask = task
		return f.action
	}
	taskGetTransitions = func(status string) []string {
		f.calls = append(f.calls, "transitions:"+status)
		return []string{"review", "blocked"}
	}
	taskGetContext = func(ctx context.Context, key string) (*models.ContextData, error) {
		f.calls = append(f.calls, "context:"+key)
		f.contexts = append(f.contexts, ctx)
		return f.contextData, f.contextErr
	}
}

func TestB114A4_TaskGetReadsAndDispatch(t *testing.T) {
	for _, unified := range []bool{false, true} {
		t.Run(map[bool]string{false: "task_get", true: "unified_get"}[unified], func(t *testing.T) {
			f := newB114GetFixture()
			f.install(t)
			before := time.Now()
			out, err := b114GetOutput(t, unified, true)
			require.NoError(t, err)
			after := time.Now()
			require.JSONEq(t, `{"action":"spawn_agent","agent_type":"developer","provider":"openai","model":"model","effort":"high","skills":["coding"],"instruction":"Do the task"}`, b114JSONMember(t, out, "orchestrator_action"))
			require.Equal(t, []string{"task:T-E07-F01-001", "display", "action", "transitions:working", "context:T-E07-F01-001"}, f.calls)
			checkB114ForwardedTask(t, "display data", f.task, f.displayTask)
			checkB114ForwardedTask(t, "action resolution", f.task, f.actionTask)
			require.Len(t, f.contexts, 4)
			for _, ctx := range f.contexts {
				require.Equal(t, f.contexts[0], ctx)
				deadline, ok := ctx.Deadline()
				require.True(t, ok)
				require.False(t, deadline.Before(before.Add(30*time.Second)))
				require.False(t, deadline.After(after.Add(30*time.Second)))
			}
		})
	}
}

func checkB114ForwardedTask(t *testing.T, read string, want, got *models.Task) {
	t.Helper()
	require.NotNil(t, got, "%s task", read)
	require.Equal(t, want.ID, got.ID, "%s task ID", read)
	require.Equal(t, want.Key, got.Key, "%s task key", read)
	require.Equal(t, want.Status, got.Status, "%s task status", read)
}

func TestB114A4_TaskGetErrorBoundaries(t *testing.T) {
	for _, scenario := range []string{"lookup", "display", "context"} {
		for _, unified := range []bool{false, true} {
			t.Run(fmt.Sprintf("%s_%v", scenario, unified), func(t *testing.T) {
				f := newB114GetFixture()
				cause := errors.New(scenario + " failed")
				switch scenario {
				case "lookup":
					f.lookupErr = cause
				case "display":
					f.displayErr, f.data = cause, nil
				case "context":
					f.contextErr, f.contextData = cause, nil
				}
				f.install(t)
				out, err := b114GetOutput(t, unified, true)
				if scenario == "lookup" {
					require.ErrorIs(t, err, cause)
					require.Len(t, f.calls, 1)
					return
				}
				require.NoError(t, err)
				require.Len(t, f.calls, 5)
				if scenario == "display" {
					require.Equal(t, "null", b114JSONMember(t, out, "dependencies"))
				}
				if scenario == "context" {
					require.Equal(t, "null", b114JSONMember(t, out, "context_data"))
				}
			})
		}
	}
}

func b114JSONMember(t *testing.T, output, member string) string {
	t.Helper()
	var data map[string]json.RawMessage
	require.NoError(t, json.Unmarshal([]byte(output), &data))
	require.Contains(t, data, member)
	return string(data[member])
}

func b114GetOutput(t *testing.T, unified, jsonMode bool) (string, error) {
	t.Helper()
	run := b114RegisteredGet(t, unified)
	return b091Output(t, jsonMode, func() error {
		oldTable, oldSection := pterm.DefaultTable.Writer, pterm.DefaultSection.Writer
		pterm.DefaultTable.Writer, pterm.DefaultSection.Writer = os.Stdout, os.Stdout
		defer func() { pterm.DefaultTable.Writer, pterm.DefaultSection.Writer = oldTable, oldSection }()
		return run()
	})
}

func b114RegisteredGet(t *testing.T, unified bool) func() error {
	t.Helper()
	path := []string{"task", "get", "e07-f01-001"}
	wantPath := "shark task get"
	if unified {
		path, wantPath = path[1:], "shark get"
	}
	cmd, args, err := cli.RootCmd.Find(path)
	require.NoError(t, err)
	require.Equal(t, wantPath, cmd.CommandPath())
	require.Equal(t, []string{"e07-f01-001"}, args)
	require.NotNil(t, cmd.RunE)
	withBackgroundCommandContext(t, cmd)
	return func() error { return cmd.RunE(cmd, args) }
}

func b114TextRows(output string) []string {
	var rows []string
	tableSep := strings.TrimSpace(pterm.DefaultTable.Separator)
	for _, line := range strings.Split(output, "\n") {
		line = pterm.RemoveColorFromString(line)
		label, value, ok := strings.Cut(line, tableSep)
		if !ok {
			label, value, ok = strings.Cut(line, "|")
		}
		if !ok {
			label, value, ok = strings.Cut(line, "=")
		}
		if ok {
			rows = append(rows, strings.TrimSpace(label)+"="+strings.TrimSpace(value))
		}
	}
	return rows
}

func TestB114TextRowsNormalizeTerminalFormatting(t *testing.T) {
	for name, output := range map[string]string{
		"plain table":     "Title|Rich task\nStatus|working\n",
		"aligned table":   "Title          =Rich task\nStatus         =working\n",
		"colored aligned": "Title          \x1b[90m=\x1b[0mRich task\nStatus         \x1b[90m=\x1b[0mworking\n",
	} {
		t.Run(name, func(t *testing.T) {
			require.Equal(t, []string{"Title=Rich task", "Status=working"}, b114TextRows(output))
		})
	}
}

func TestB114A4_TextRows(t *testing.T) {
	for _, unified := range []bool{false, true} {
		t.Run(map[bool]string{false: "task", true: "unified"}[unified], func(t *testing.T) {
			f := newB114GetFixture()
			f.install(t)
			out, err := b114GetOutput(t, unified, false)
			require.NoError(t, err)
			require.Equal(t, []string{
				"Title=Rich task", "Status=working", "Agent=qa", "Priority=3", "Execution Order=17", "Size=L (5)",
				"File=tasks/rich.md", "Description=Record the task details", "Blocked Reason=Awaiting an independent check",
				"Created=2025-01-02T03:04:05Z", "Started=2025-01-02T04:04:05Z",
				"Completed=2025-01-02T05:04:05Z", "Blocked At=2025-01-02T06:04:05Z",
				"Depends On=T-E07-F01-009 (queued)", "Depends On=T-E07-F01-002 (shipped)",
				"Blocked By=T-E07-F01-009 (queued)", "Blocked By=T-E07-F01-002 (shipped)", "Blocked By=B009 (open)",
				"Blocks=T-E07-F01-007 (stalled)", "Blocks=E07-F02 (draft)", "Tags=alpha, zeta",
			}, b114TextRows(out))
			for _, value := range []string{
				"  - review\n  - blocked\n", "  - Design (design.md)\n  - Acceptance (acceptance.md)\n",
				"  [comment] 2025-01-03  A note\n  [decision] 2025-01-05  A decision\n",
				"A question", "spawn_agent", "developer", "coding", "Do the task",
			} {
				require.Contains(t, out, value)
			}
		})
	}
}

func TestB114A4_JSONRelationshipsAndFields(t *testing.T) {
	for _, unified := range []bool{false, true} {
		t.Run(map[bool]string{false: "task", true: "unified"}[unified], func(t *testing.T) {
			f := newB114GetFixture()
			f.install(t)
			out, err := b114GetOutput(t, unified, true)
			require.NoError(t, err)
			expected := map[string]string{
				"size": "5", "size_label": `"L"`, "tags": `["alpha","zeta"]`,
				"agent_type": `"qa"`, "execution_order": "17", "file_path": `"tasks/rich.md"`,
				"description": `"Record the task details"`, "blocked_reason": `"Awaiting an independent check"`,
				"created_at": `"2025-01-02T03:04:05Z"`, "started_at": `"2025-01-02T04:04:05Z"`,
				"completed_at": `"2025-01-02T05:04:05Z"`, "blocked_at": `"2025-01-02T06:04:05Z"`,
				"valid_transitions": `["review","blocked"]`, "context_data": `{"open_questions":["A question"]}`,
				"blocked_by": `[
					{"relationship_type":"depends_on","direction":"outgoing","task_key":"T-E07-F01-009","task_title":"Second prerequisite","task_status":"queued","entity_type":"task"},
					{"relationship_type":"depends_on","direction":"outgoing","task_key":"T-E07-F01-002","task_title":"First prerequisite","task_status":"shipped","entity_type":"task"},
					{"relationship_type":"depends_on","direction":"outgoing","task_key":"B009","task_title":"Policy bug","task_status":"open","entity_type":"bug"}]`,
				"blocks": `[
					{"relationship_type":"depends_on","direction":"incoming","task_key":"T-E07-F01-007","task_title":"Blocked task","task_status":"stalled","entity_type":"task"},
					{"relationship_type":"blocks","direction":"outgoing","task_key":"E07-F02","task_title":"Blocked feature","task_status":"draft","entity_type":"feature"}]`,
				"relationships": `[
					{"relationship_type":"depends_on","direction":"outgoing","task_key":"T-E07-F01-009","task_title":"Second prerequisite","task_status":"queued","entity_type":"task"},
					{"relationship_type":"depends_on","direction":"outgoing","task_key":"T-E07-F01-002","task_title":"First prerequisite","task_status":"shipped","entity_type":"task"},
					{"relationship_type":"blocks","direction":"outgoing","task_key":"E07-F02","task_title":"Blocked feature","task_status":"draft","entity_type":"feature"},
					{"relationship_type":"depends_on","direction":"outgoing","task_key":"B009","task_title":"Policy bug","task_status":"open","entity_type":"bug"},
					{"relationship_type":"related_to","direction":"outgoing","task_key":"CC-001","task_title":"Related change","task_status":"open","entity_type":"change"},
					{"relationship_type":"depends_on","direction":"incoming","task_key":"T-E07-F01-007","task_title":"Blocked task","task_status":"stalled","entity_type":"task"},
					{"relationship_type":"references","direction":"incoming","task_key":"B003","task_title":"Referencing bug","task_status":"closed","entity_type":"bug"}]`,
			}
			for key, want := range expected {
				require.JSONEq(t, want, b114JSONMember(t, out, key), key)
			}
			checkB114Enrichments(t, out)
		})
	}
}

func TestB114A4_TagsSizeAndNoAction(t *testing.T) {
	for _, tc := range []struct {
		name string
		tags []string
		row  string
	}{
		{"nil", nil, ""}, {"empty", []string{}, "(none)"}, {"populated", []string{"alpha", "zeta"}, "alpha, zeta"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newB114GetFixture()
			f.tags = tc.tags
			f.task.Size = nil
			f.action = nil
			f.contextData = nil
			f.install(t)
			for _, unified := range []bool{false, true} {
				textOut, err := b114GetOutput(t, unified, false)
				require.NoError(t, err)
				rows := b114TextRows(textOut)
				require.NotContains(t, rows, "Size=")
				require.Contains(t, textOut, "Next Action: None configured")
				if tc.row == "" {
					require.NotContains(t, rows, "Tags=")
				} else {
					require.Contains(t, b114TextRows(textOut), "Tags="+tc.row)
				}
				out, err := b114GetOutput(t, unified, true)
				require.NoError(t, err)
				for _, key := range []string{"size", "size_label", "orchestrator_action", "context_data"} {
					require.Equal(t, "null", b114JSONMember(t, out, key))
				}
				want := `[]`
				if tc.name == "populated" {
					want = `["alpha","zeta"]`
				}
				require.JSONEq(t, want, b114JSONMember(t, out, "tags"))
			}
		})
	}
}

func TestB114A4_SizeFieldExtraction(t *testing.T) {
	for _, unified := range []bool{false, true} {
		for _, sized := range []bool{false, true} {
			for _, field := range []string{"size", "size_label"} {
				t.Run(fmt.Sprintf("%v_%v_%s", unified, sized, field), func(t *testing.T) { checkB114SizeField(t, unified, sized, field) })
			}
		}
	}
}

func checkB114SizeField(t *testing.T, unified, sized bool, field string) {
	t.Helper()
	f := newB114GetFixture()
	if !sized {
		f.task.Size = nil
	}
	f.install(t)
	run := b114RegisteredGet(t, unified)
	out, err := b091Output(t, true, func() error {
		cli.GlobalConfig.Field = field
		return run()
	})
	require.NoError(t, err)
	want := "null"
	if sized && field == "size" {
		want = "5"
	}
	if sized && field == "size_label" {
		want = "L"
	}
	require.Equal(t, want, strings.TrimSpace(out))
}

func TestB114A4_SparseTaskOmitsOptionalRows(t *testing.T) {
	for _, unified := range []bool{false, true} {
		t.Run(fmt.Sprint(unified), func(t *testing.T) {
			f := newB114GetFixture()
			f.task = &models.Task{BaseEntity: models.BaseEntity{Key: f.task.Key, Title: "Sparse task", CreatedAt: f.task.CreatedAt}, Status: "working"}
			f.tags, f.data = nil, nil
			f.install(t)
			out, err := b114GetOutput(t, unified, false)
			require.NoError(t, err)
			require.Equal(t, []string{"Title=Sparse task", "Status=working", "Created=2025-01-02T03:04:05Z"}, b114TextRows(out))
			jsonOut, err := b114GetOutput(t, unified, true)
			require.NoError(t, err)
			var result map[string]json.RawMessage
			require.NoError(t, json.Unmarshal([]byte(jsonOut), &result))
			for _, key := range []string{"agent_type", "execution_order", "file_path", "description", "blocked_reason", "started_at", "completed_at", "blocked_at"} {
				require.NotContains(t, result, key)
			}
		})
	}
}

func checkB114Enrichments(t *testing.T, out string) {
	t.Helper()
	for member, expected := range map[string][]map[string]any{
		"dependencies": {
			{"key": "T-E07-F01-009", "title": "Second prerequisite", "status": "queued"},
			{"key": "T-E07-F01-002", "title": "First prerequisite", "status": "shipped"},
		},
		"related_documents": {
			{"title": "Design", "file_path": "design.md"}, {"title": "Acceptance", "file_path": "acceptance.md"},
		},
		"notes": {
			{"note_type": "comment", "content": "A note"}, {"note_type": "decision", "content": "A decision"},
		},
	} {
		var actual []map[string]any
		require.NoError(t, json.Unmarshal([]byte(b114JSONMember(t, out, member)), &actual))
		require.Len(t, actual, len(expected), member)
		for index, fields := range expected {
			for field, value := range fields {
				require.Equal(t, value, actual[index][field], "%s[%d].%s", member, index, field)
			}
		}
	}
}

func TestB114A4_NonfatalErrorsRenderText(t *testing.T) {
	for _, scenario := range []string{"display", "context"} {
		for _, unified := range []bool{false, true} {
			t.Run(fmt.Sprintf("%s_%v", scenario, unified), func(t *testing.T) {
				f := newB114GetFixture()
				if scenario == "display" {
					f.data, f.displayErr = nil, errors.New("display failed")
				} else {
					f.contextData, f.contextErr = nil, errors.New("context failed")
				}
				f.install(t)
				out, err := b114GetOutput(t, unified, false)
				require.NoError(t, err)
				require.Contains(t, out, "Rich task")
				if scenario == "display" {
					require.NotContains(t, out, "Depends On")
				}
				if scenario == "context" {
					require.NotContains(t, out, "A question")
				}
			})
		}
	}
}
