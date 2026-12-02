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
	action                            *config.PopulatedAction
	contextData                       *models.ContextData
}

func newB114GetFixture() *b114GetFixture {
	size := 5
	at := time.Date(2025, 1, 2, 3, 4, 5, 0, time.UTC)
	return &b114GetFixture{
		task: &models.Task{BaseEntity: models.BaseEntity{ID: 1, Key: "T-E07-F01-001", Title: "Rich task", Size: &size, CreatedAt: at}, Status: "working", Priority: 3, StartedAt: sql.NullTime{Time: at, Valid: true}},
		tags: []string{"alpha", "zeta"},
		data: &services.TaskDisplayData{
			Dependencies:  []*models.Task{{BaseEntity: models.BaseEntity{Key: "T-E07-F01-002", Title: "Dependency"}, Status: "queued"}},
			BlockedBy:     []services.RelationshipWithTask{{RelationshipType: "blocks", Direction: "incoming", TaskKey: "B001", TaskTitle: "Bug", TaskStatus: "open", EntityType: "bug"}},
			Blocks:        []services.RelationshipWithTask{{RelationshipType: "blocks", Direction: "outgoing", TaskKey: "T-E07-F01-003", TaskTitle: "Blocked", TaskStatus: "stalled", EntityType: "task"}},
			Relationships: []services.RelationshipWithTask{{RelationshipType: "relates_to", Direction: "outgoing", TaskKey: "CC-001", TaskTitle: "Change", TaskStatus: "open", EntityType: "change"}},
			RelatedDocs:   []*models.Document{{Title: "Design", FilePath: "design.md"}},
			Notes:         []*models.EntityNote{{NoteType: "comment", Content: "A note"}},
		},
		action:      &config.PopulatedAction{Action: "spawn_agent", AgentType: "developer", Provider: "openai", Model: "model", Effort: "high", Skills: []string{"coding"}, Instruction: "Do the task"},
		contextData: &models.ContextData{OpenQuestions: []string{"A question"}},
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
			out, err := b091Output(t, true, func() error {
				if unified {
					return runGet(newCmdWithCtx(), []string{"e07-f01-001"})
				}
				return runTaskGet(newCmdWithCtx(), []string{"e07-f01-001"})
			})
			require.NoError(t, err)
			after := time.Now()
			require.JSONEq(t, `{"action":"spawn_agent","agent_type":"developer","provider":"openai","model":"model","effort":"high","skills":["coding"],"instruction":"Do the task"}`, b114JSONMember(t, out, "orchestrator_action"))
			require.Equal(t, []string{"task:T-E07-F01-001", "display", "action", "transitions:working", "context:T-E07-F01-001"}, f.calls)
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
				} else {
					require.NoError(t, err)
					require.Len(t, f.calls, 5)
					if scenario == "display" {
						require.Equal(t, "null", b114JSONMember(t, out, "dependencies"))
					}
					if scenario == "context" {
						require.Equal(t, "null", b114JSONMember(t, out, "context_data"))
					}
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
	return b091Output(t, jsonMode, func() error {
		oldTable, oldSection := pterm.DefaultTable.Writer, pterm.DefaultSection.Writer
		pterm.DefaultTable.Writer, pterm.DefaultSection.Writer = os.Stdout, os.Stdout
		defer func() { pterm.DefaultTable.Writer, pterm.DefaultSection.Writer = oldTable, oldSection }()
		if unified {
			return runGet(newCmdWithCtx(), []string{"e07-f01-001"})
		}
		return runTaskGet(newCmdWithCtx(), []string{"e07-f01-001"})
	})
}

func TestB114A4_TextRows(t *testing.T) {
	for _, unified := range []bool{false, true} {
		t.Run(map[bool]string{false: "task", true: "unified"}[unified], func(t *testing.T) {
			f := newB114GetFixture()
			f.install(t)
			out, err := b114GetOutput(t, unified, false)
			require.NoError(t, err)
			var rows []string
			for _, line := range strings.Split(out, "\n") {
				if parts := strings.SplitN(line, "|", 2); len(parts) == 2 {
					rows = append(rows, strings.TrimSpace(parts[0])+"="+strings.TrimSpace(parts[1]))
				}
			}
			require.Equal(t, []string{"Title=Rich task", "Status=working", "Priority=3", "Size=L (5)", "Created=2025-01-02T03:04:05Z", "Started=2025-01-02T03:04:05Z", "Depends On=T-E07-F01-002 (queued)", "Blocked By=B001 (open)", "Blocks=T-E07-F01-003 (stalled)", "Tags=alpha, zeta"}, rows)
			for _, value := range []string{"review", "blocked", "Design (design.md)", "A note", "A question", "spawn_agent", "developer", "coding", "Do the task"} {
				require.Contains(t, out, value)
			}
			require.NotContains(t, out, "Completed |")
			require.NotContains(t, out, "Blocked At |")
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
				"size": "5", "size_label": `"L"`, "tags": `["alpha","zeta"]`, "created_at": `"2025-01-02T03:04:05Z"`, "started_at": `"2025-01-02T03:04:05Z"`,
				"valid_transitions": `["review","blocked"]`, "context_data": `{"open_questions":["A question"]}`,
				"blocked_by":    `[{"relationship_type":"blocks","direction":"incoming","task_key":"B001","task_title":"Bug","task_status":"open","entity_type":"bug"}]`,
				"blocks":        `[{"relationship_type":"blocks","direction":"outgoing","task_key":"T-E07-F01-003","task_title":"Blocked","task_status":"stalled","entity_type":"task"}]`,
				"relationships": `[{"relationship_type":"relates_to","direction":"outgoing","task_key":"CC-001","task_title":"Change","task_status":"open","entity_type":"change"}]`,
			}
			for key, want := range expected {
				require.JSONEq(t, want, b114JSONMember(t, out, key), key)
			}
			checkB114Enrichments(t, out)
			var result map[string]json.RawMessage
			require.NoError(t, json.Unmarshal([]byte(out), &result))
			require.NotContains(t, result, "completed_at")
			require.NotContains(t, result, "blocked_at")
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
				require.NotContains(t, textOut, "Size       |")
				require.Contains(t, textOut, "Next Action: None configured")
				if tc.row == "" {
					require.NotContains(t, textOut, "Tags       |")
				} else {
					require.Contains(t, textOut, tc.row)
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
	out, err := b091Output(t, true, func() error {
		cli.GlobalConfig.Field = field
		if unified {
			return runGet(newCmdWithCtx(), []string{"e07-f01-001"})
		}
		return runTaskGet(newCmdWithCtx(), []string{"e07-f01-001"})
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

func TestB114A4_CompletedAndBlockedTimestamps(t *testing.T) {
	for _, unified := range []bool{false, true} {
		t.Run(fmt.Sprint(unified), func(t *testing.T) {
			f := newB114GetFixture()
			f.task.CompletedAt = f.task.StartedAt
			f.task.BlockedAt = f.task.StartedAt
			f.install(t)
			out, err := b114GetOutput(t, unified, false)
			require.NoError(t, err)
			for _, label := range []string{"Started", "Completed", "Blocked At"} {
				require.Regexp(t, label+`\s+\| 2025-01-02T03:04:05Z`, out)
			}
			require.Less(t, strings.Index(out, "Created"), strings.Index(out, "Started"))
			require.Less(t, strings.Index(out, "Started"), strings.Index(out, "Completed"))
			require.Less(t, strings.Index(out, "Completed"), strings.Index(out, "Blocked At"))
			jsonOut, err := b114GetOutput(t, unified, true)
			require.NoError(t, err)
			for _, key := range []string{"started_at", "completed_at", "blocked_at"} {
				require.JSONEq(t, `"2025-01-02T03:04:05Z"`, b114JSONMember(t, jsonOut, key))
			}
		})
	}
}

func checkB114Enrichments(t *testing.T, out string) {
	t.Helper()
	var deps, docs, notes []map[string]any
	require.NoError(t, json.Unmarshal([]byte(b114JSONMember(t, out, "dependencies")), &deps))
	require.Len(t, deps, 1)
	require.Equal(t, "T-E07-F01-002", deps[0]["key"])
	require.Equal(t, "Dependency", deps[0]["title"])
	require.Equal(t, "queued", deps[0]["status"])
	require.NoError(t, json.Unmarshal([]byte(b114JSONMember(t, out, "related_documents")), &docs))
	require.Len(t, docs, 1)
	require.Equal(t, "Design", docs[0]["title"])
	require.Equal(t, "design.md", docs[0]["file_path"])
	require.NoError(t, json.Unmarshal([]byte(b114JSONMember(t, out, "notes")), &notes))
	require.Len(t, notes, 1)
	require.Equal(t, "comment", notes[0]["note_type"])
	require.Equal(t, "A note", notes[0]["content"])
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
