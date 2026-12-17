package contracts

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"strings"
	"testing"
	"time"

	commands "github.com/jwwelbor/shark-task-manager/internal/cli/commands"
	"github.com/jwwelbor/shark-task-manager/internal/keys"
	"github.com/jwwelbor/shark-task-manager/internal/models"
	"github.com/jwwelbor/shark-task-manager/internal/repository"
	claimrepo "github.com/jwwelbor/shark-task-manager/internal/repository/claim"
	"github.com/jwwelbor/shark-task-manager/internal/services"
)

// ---- TC-102 ----

// e39TC102GenericSetKeepsRouting proves the generic set path retains
// Question-owned routing state, so the production keyed-next caller still
// sees Alice after the update.
func e39TC102GenericSetKeepsRouting(t *testing.T, dbPath string) {
	t.Helper()
	runSharkTC013(t, dbPath, "question", "create", "Configured question", "--summary", "Question summary", "--requester", "release-owner")
	runSharkTC013(t, dbPath, "question", "configure-workflow", "Q001", "--resolution-owner", "release-owner", "--responder", "alice", "--responder", "bob")

	runSharkTC013(t, dbPath, "context", "set", "Q001", "--field", "current_step", "--value", "generic progress")
	output := runSharkTC013(t, dbPath, "--json", "next", "Q001")
	next := e39DecodeNext(t, "TC-102 decode keyed next after context set", output)
	if next.Action != "spawn_agent" || !strings.Contains(next.Prompt, "currently routed responder: alice") {
		t.Fatalf("TC-102 keyed next after context set = %#v, want Alice dispatch", next)
	}
}

// e39TC102ClearRejected requires `context clear` to reject the Question and
// leave its durable state untouched.
func e39TC102ClearRejected(t *testing.T, dbPath string, sqlDB *sql.DB, key, kind string) {
	t.Helper()
	before := questionStateTC007(t, sqlDB, key)
	clearOutput := runSharkTC011Failure(t, dbPath, "context", "clear", key)
	if !strings.Contains(clearOutput, "Question-owned state") {
		t.Fatalf("TC-102 context clear %s Question = %q, want Question-owned-state rejection", kind, clearOutput)
	}
	if after := questionStateTC007(t, sqlDB, key); after != before {
		t.Fatalf("TC-102 %s context clear changed Question: got %q, want %q", kind, after, before)
	}
}

// e39TC102CreateTerminalQuestion completes a second Question and withdraws it
// so the same generic set path proves it keeps both bounded response evidence
// and terminal provenance.
func e39TC102CreateTerminalQuestion(t *testing.T, dbPath string) {
	t.Helper()
	runSharkTC013(t, dbPath, "question", "create", "Terminal question", "--summary", "Terminal summary", "--requester", "release-owner")
	runSharkTC013(t, dbPath, "question", "configure-workflow", "Q002", "--resolution-owner", "release-owner", "--responder", "alice")
	runSharkTC013(t, dbPath, "claim", "Q002", "--by", "alice", "--session", "alice-session")
	runSharkTC013(t, dbPath, "question", "respond", "Q002", "--session", "alice-session", "--responder", "alice", "--summary", "approved", "--evidence-pointer", "docs/plan/E39-question-and-decision-workflow-management/E39-F02-serial-question-workflow-and-resolution-provenance/spec.md")
	runSharkTC013(t, dbPath, "release", "Q002", "--session", "alice-session", "--outcome", "pass")
	runSharkTC013(t, dbPath, "question", "withdraw", "Q002", "--owner", "release-owner", "--reason", "no longer needed")
	runSharkTC013(t, dbPath, "context", "set", "Q002", "--field", "current_step", "--value", "retained generic progress")
}

func e39TC102TerminalContextPreserved(t *testing.T, sqlDB *sql.DB) {
	t.Helper()
	var contextData string
	if err := sqlDB.QueryRowContext(context.Background(), "SELECT COALESCE(context_data, '') FROM questions WHERE key = 'Q002'").Scan(&contextData); err != nil {
		t.Fatalf("TC-102 load terminal Question context: %v", err)
	}
	var fields map[string]json.RawMessage
	if err := json.Unmarshal([]byte(contextData), &fields); err != nil {
		t.Fatalf("TC-102 decode terminal Question context: %v", err)
	}
	if _, ok := fields["question_state"]; !ok {
		t.Fatal("TC-102 generic context set removed question_state")
	}
	if _, ok := fields["question_terminal_provenance"]; !ok {
		t.Fatal("TC-102 generic context set removed terminal provenance")
	}
	var state models.QuestionState
	if err := json.Unmarshal(fields["question_state"], &state); err != nil || len(state.Responses) != 1 || state.Responses[0].Responder != "alice" {
		t.Fatalf("TC-102 generic context set did not preserve bounded response: state=%#v err=%v", state, err)
	}
}

// ---- TC-012 ----

const e39TC012BaselineName = "registration-baseline-v1"

type e39TC012Row struct {
	name             string
	key              string
	type_            models.EntityType
	parsedType       keys.EntityType
	contextSupported bool
	nextAction       string
	nextError        string
}

var e39TC012Baseline = []e39TC012Row{
	{"epic", "E01", models.EntityTypeEpic, keys.EntityTypeEpic, true, "spawn_agent", ""},
	{"feature", "E01-F01", models.EntityTypeFeature, keys.EntityTypeFeature, true, "spawn_agent", ""},
	{"task", "T-E01-F01-001", models.EntityTypeTask, keys.EntityTypeTask, true, "spawn_agent", ""},
	{"bug", "B001", models.EntityTypeBug, keys.EntityTypeBug, true, "spawn_agent", ""},
	{"change", "CC-001", models.EntityTypeChange, keys.EntityTypeChange, true, "spawn_agent", ""},
	{"tech_debt", "TD-001", models.EntityTypeTechDebt, keys.EntityTypeUnknown, true, "spawn_agent", ""},
	// B059: sprint now resolves through the generic transitioner (buildTransitioner/
	// SprintService.GetNextStatus), so `shark next` no longer errors with
	// "unsupported entity type: sprint" — it dispatches the shipped default
	// workflow's planning step (spawn_agent) like the other route-based types.
	{"sprint", "S001", models.EntityTypeSprint, keys.EntityTypeSprint, false, "spawn_agent", ""},
	{"idea", "I-2026-01-01-01", models.EntityTypeIdea, keys.EntityTypeUnknown, false, "", `unsupported entity type: "idea"`},
}

// e39TC012Env bundles the production services each baseline row exercises.
type e39TC012Env struct {
	ctx        context.Context
	dbPath     string
	registry   *services.EntityRegistry
	noteSvc    *services.NoteService
	contextSvc *services.ContextService
	historySvc *services.EntityHistoryService
	claimSvc   *services.ClaimService
}

func e39TC012NewEnv(t *testing.T) *e39TC012Env {
	t.Helper()
	dbPath, sqlDB, registry := registrationBaselineFixtureTC012(t)
	noteSvc, err := services.NewNoteService(repository.NewEntityNoteRepository(repository.NewDB(sqlDB)), registry)
	if err != nil {
		t.Fatalf("%s create NoteService: %v", e39TC012BaselineName, err)
	}
	contextSvc, err := services.NewContextService(registry)
	if err != nil {
		t.Fatalf("%s create ContextService: %v", e39TC012BaselineName, err)
	}
	historySvc := services.NewEntityHistoryService(repository.NewEntityHistoryRepository(repository.NewDB(sqlDB)), registry)
	claimTTL := time.Hour
	claimSvc := services.NewClaimService(claimrepo.NewRepository(repository.NewDB(sqlDB)), &claimTTL)
	return &e39TC012Env{
		ctx: context.Background(), dbPath: dbPath, registry: registry,
		noteSvc: noteSvc, contextSvc: contextSvc, historySvc: historySvc, claimSvc: claimSvc,
	}
}

func (e *e39TC012Env) runRow(t *testing.T, row e39TC012Row) {
	t.Helper()
	t.Run("key_parse_normalize", func(t *testing.T) { e39TC012KeyParse(t, row) })
	t.Run("generic_command_detection", func(t *testing.T) { e39TC012Detection(t, row) })
	t.Run("registry_resolution", func(t *testing.T) { e.registryResolution(t, row) })
	t.Run("notes_add_list", func(t *testing.T) { e.notes(t, row) })
	t.Run("context_get_set_clear", func(t *testing.T) { e.contextRoundTrip(t, row) })
	t.Run("history_read", func(t *testing.T) { e.history(t, row) })
	t.Run("claim_heartbeat_release", func(t *testing.T) { e.claims(t, row) })
	t.Run("keyed_next", func(t *testing.T) { e.keyedNext(t, row) })
}

func e39TC012KeyParse(t *testing.T, row e39TC012Row) {
	t.Helper()
	parsed := keys.NewKeyService().Parse(row.key)
	if parsed.EntityType != row.parsedType {
		t.Fatalf("%s parse %q entity type = %q, want %q", e39TC012BaselineName, row.key, parsed.EntityType, row.parsedType)
	}
	if row.parsedType == keys.EntityTypeUnknown && parsed.Normalized != "" {
		t.Fatalf("%s parse %q normalized unknown type to %q", e39TC012BaselineName, row.key, parsed.Normalized)
	}
	if row.parsedType != keys.EntityTypeUnknown && parsed.Normalized != row.key {
		t.Fatalf("%s parse/normalize %q = %#v, want canonical %q", e39TC012BaselineName, row.key, parsed, row.key)
	}
	if normalized := keys.Normalize(strings.ToLower(row.key)); normalized != row.key {
		t.Fatalf("%s Normalize(%q) = %q, want %q", e39TC012BaselineName, strings.ToLower(row.key), normalized, row.key)
	}
}

func e39TC012Detection(t *testing.T, row e39TC012Row) {
	t.Helper()
	if got := commands.DetectEntityType(row.key); got != string(row.type_) {
		t.Fatalf("%s generic command detection %q = %q, want %q", e39TC012BaselineName, row.key, got, row.type_)
	}
}

func (e *e39TC012Env) registryResolution(t *testing.T, row e39TC012Row) {
	t.Helper()
	if _, err := e.registry.GetRepository(row.type_); err != nil {
		t.Fatalf("%s registry resolution for %s: %v", e39TC012BaselineName, row.type_, err)
	}
}

func (e *e39TC012Env) notes(t *testing.T, row e39TC012Row) {
	t.Helper()
	content := fmt.Sprintf("%s %s note", e39TC012BaselineName, row.name)
	if _, err := e.noteSvc.AddNote(e.ctx, row.type_, row.key, "testing", content, "contract"); err != nil {
		t.Fatalf("%s note add for %s: %v", e39TC012BaselineName, row.type_, err)
	}
	notes, err := e.noteSvc.ListNotes(e.ctx, row.type_, row.key, []string{"testing"})
	if err != nil || len(notes) != 1 || notes[0].Content != content {
		t.Fatalf("%s note list for %s = %#v, %v", e39TC012BaselineName, row.type_, notes, err)
	}
}

func (e *e39TC012Env) contextRoundTrip(t *testing.T, row e39TC012Row) {
	t.Helper()
	if !row.contextSupported {
		e.contextUnsupported(t, row)
		return
	}
	if err := e.contextSvc.SetContextField(e.ctx, row.type_, row.key, "current_step", "baseline"); err != nil {
		t.Fatalf("%s context set for %s: %v", e39TC012BaselineName, row.type_, err)
	}
	got, err := e.contextSvc.GetContext(e.ctx, row.type_, row.key)
	if err != nil || !e39HasCurrentStep(got, "baseline") {
		t.Fatalf("%s context get for %s = %#v, %v", e39TC012BaselineName, row.type_, got, err)
	}
	if err := e.contextSvc.ClearContext(e.ctx, row.type_, row.key); err != nil {
		t.Fatalf("%s context clear for %s: %v", e39TC012BaselineName, row.type_, err)
	}
	if cleared, err := e.contextSvc.GetContext(e.ctx, row.type_, row.key); err != nil || cleared != nil {
		t.Fatalf("%s context after clear for %s = %#v, %v", e39TC012BaselineName, row.type_, cleared, err)
	}
}

func (e *e39TC012Env) contextUnsupported(t *testing.T, row e39TC012Row) {
	t.Helper()
	if _, err := e.contextSvc.GetContext(e.ctx, row.type_, row.key); err == nil {
		t.Fatalf("%s context get for %s succeeded, want unsupported error", e39TC012BaselineName, row.type_)
	}
	if err := e.contextSvc.SetContextField(e.ctx, row.type_, row.key, "current_step", "baseline"); err == nil {
		t.Fatalf("%s context set for %s succeeded, want unsupported error", e39TC012BaselineName, row.type_)
	}
	if err := e.contextSvc.ClearContext(e.ctx, row.type_, row.key); err == nil {
		t.Fatalf("%s context clear for %s succeeded, want unsupported error", e39TC012BaselineName, row.type_)
	}
}

func (e *e39TC012Env) history(t *testing.T, row e39TC012Row) {
	t.Helper()
	history, err := e.historySvc.GetHistory(e.ctx, row.type_, row.key)
	if err != nil || len(history) != 0 {
		t.Fatalf("%s history read for %s = %#v, %v; want empty baseline", e39TC012BaselineName, row.type_, history, err)
	}
}

func (e *e39TC012Env) claims(t *testing.T, row e39TC012Row) {
	t.Helper()
	session := "baseline-" + row.name
	claimed, err := e.claimSvc.Claim(e.ctx, services.ClaimInput{EntityType: string(row.type_), EntityKey: row.key, ClaimedBy: "contract", SessionID: session})
	if err != nil || claimed.SessionID != session {
		t.Fatalf("%s claim for %s = %#v, %v", e39TC012BaselineName, row.type_, claimed, err)
	}
	if err := e.claimSvc.Heartbeat(e.ctx, string(row.type_), row.key, session, nil, "baseline"); err != nil {
		t.Fatalf("%s heartbeat for %s: %v", e39TC012BaselineName, row.type_, err)
	}
	released, err := e.claimSvc.Release(e.ctx, string(row.type_), row.key, session, "released", false)
	if err != nil || !released {
		t.Fatalf("%s release for %s = %v, %v", e39TC012BaselineName, row.type_, released, err)
	}
}

func (e *e39TC012Env) keyedNext(t *testing.T, row e39TC012Row) {
	t.Helper()
	output, err := runSharkTC012(e.dbPath, "next", row.key)
	if row.nextError != "" {
		if err == nil || !strings.Contains(output, row.nextError) {
			t.Fatalf("%s keyed next %s = %q, %v; want %q", e39TC012BaselineName, row.type_, output, err, row.nextError)
		}
		return
	}
	if err != nil {
		t.Fatalf("%s keyed next %s failed: %v\n%s", e39TC012BaselineName, row.type_, err, output)
	}
	var response commands.NextResponse
	if err := json.Unmarshal([]byte(output), &response); err != nil {
		t.Fatalf("%s decode keyed next %s: %v\n%s", e39TC012BaselineName, row.type_, err, output)
	}
	if response.EntityKey != row.key || response.EntityType != string(row.type_) || response.Action != row.nextAction {
		t.Fatalf("%s keyed next %s = %#v, want key=%q type=%q action=%q", e39TC012BaselineName, row.type_, response, row.key, row.type_, row.nextAction)
	}
	e39TC012SprintPrompt(t, row, response)
}

// e39TC012SprintPrompt is the B059 F-1 regression: sprint's spawn_agent
// dispatch must have a real placeholder generator wired up. A missing "sprint"
// case in buildPlaceholderGenerator (run.go) silently degrades to an empty
// vars map, and text/template renders missing keys as the literal string
// "<no value>" instead of erroring — so the dispatch would "succeed" while
// producing a prompt no agent could act on (e.g. `Plan sprint <no value>:
// "<no value>"`). Scoped to sprint only: other baseline rows can legitimately
// render a missing optional field (e.g. file_path) as "<no value>" for fixture
// entities with no on-disk doc, which is unrelated to this bug.
func e39TC012SprintPrompt(t *testing.T, row e39TC012Row, response commands.NextResponse) {
	t.Helper()
	if row.name != "sprint" || response.Action != "spawn_agent" {
		return
	}
	if strings.Contains(response.Prompt, "<no value>") {
		t.Fatalf("%s keyed next %s rendered prompt contains unresolved template placeholders (<no value>): %q", e39TC012BaselineName, row.type_, response.Prompt)
	}
	if !strings.Contains(response.Prompt, "S001") {
		t.Fatalf("%s keyed next %s rendered prompt does not contain the sprint key S001: %q", e39TC012BaselineName, row.type_, response.Prompt)
	}
	if !strings.Contains(response.Prompt, "make\nthe sprint active") {
		t.Fatalf("%s keyed next %s rendered prompt does not describe the configured planning-to-active route: %q", e39TC012BaselineName, row.type_, response.Prompt)
	}
}

// ---- database snapshot ----

func e39SnapshotTables(t *testing.T, sqlDB *sql.DB) []string {
	t.Helper()
	rows, err := sqlDB.Query("SELECT name FROM sqlite_master WHERE type = 'table' AND name NOT LIKE 'sqlite_%' ORDER BY name")
	if err != nil {
		t.Fatalf("list database tables: %v", err)
	}
	defer rows.Close()
	var tables []string
	for rows.Next() {
		var table string
		if err := rows.Scan(&table); err != nil {
			t.Fatalf("scan table: %v", err)
		}
		tables = append(tables, table)
	}
	if err := rows.Err(); err != nil {
		t.Fatalf("iterate tables: %v", err)
	}
	return tables
}

func e39SnapshotQuery(t *testing.T, sqlDB *sql.DB, table string) *sql.Rows {
	t.Helper()
	dataRows, queryErr := sqlDB.Query(fmt.Sprintf("SELECT * FROM %q ORDER BY rowid", table))
	if queryErr != nil && strings.Contains(queryErr.Error(), "no such column: rowid") {
		dataRows, queryErr = sqlDB.Query(fmt.Sprintf("SELECT * FROM %q", table))
	}
	if queryErr != nil {
		t.Fatalf("snapshot %s: %v", table, queryErr)
	}
	return dataRows
}

func e39SnapshotTable(t *testing.T, sqlDB *sql.DB, table string, snapshot *strings.Builder) {
	t.Helper()
	dataRows := e39SnapshotQuery(t, sqlDB, table)
	columns, columnErr := dataRows.Columns()
	if columnErr != nil {
		t.Fatalf("columns for %s: %v", table, columnErr)
	}
	snapshot.WriteString(table + ":" + strings.Join(columns, ",") + "\n")
	for dataRows.Next() {
		values := make([]any, len(columns))
		pointers := make([]any, len(values))
		for i := range values {
			pointers[i] = &values[i]
		}
		if err := dataRows.Scan(pointers...); err != nil {
			t.Fatalf("scan %s: %v", table, err)
		}
		snapshot.WriteString(fmt.Sprintf("%#v\n", values))
	}
	if err := dataRows.Err(); err != nil {
		t.Fatalf("iterate %s: %v", table, err)
	}
	dataRows.Close()
}
