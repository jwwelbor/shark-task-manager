package contracts

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os/exec"
	"strings"
	"testing"

	"github.com/jwwelbor/shark-task-manager/internal/api"
	viewerapi "github.com/jwwelbor/shark-task-manager/internal/api/viewer"
	commands "github.com/jwwelbor/shark-task-manager/internal/cli/commands"
	"github.com/jwwelbor/shark-task-manager/internal/db"
	"github.com/jwwelbor/shark-task-manager/internal/keys"
	"github.com/jwwelbor/shark-task-manager/internal/models"
	"github.com/jwwelbor/shark-task-manager/internal/repository"
	"github.com/jwwelbor/shark-task-manager/internal/services"
	viewerserver "github.com/jwwelbor/shark-task-manager/internal/viewer/server"
)

// e39Must fails the test with "label: err" when err is non-nil.
func e39Must(t *testing.T, label string, err error) {
	t.Helper()
	if err != nil {
		t.Fatalf("%s: %v", label, err)
	}
}

// e39InitDB opens a fresh database and closes it with the test.
func e39InitDB(t *testing.T, dbPath, prefix string) *sql.DB {
	t.Helper()
	sqlDB, err := db.InitDB(dbPath)
	if err != nil {
		t.Fatalf("%sInitDB() error = %v", prefix, err)
	}
	t.Cleanup(func() { _ = sqlDB.Close() })
	return sqlDB
}

// e39HasCurrentStep reports whether typed ContextData carries current_step==want.
func e39HasCurrentStep(data *models.ContextData, want string) bool {
	return data != nil && data.Progress != nil && data.Progress.CurrentStep != nil && *data.Progress.CurrentStep == want
}

// e39DecodeNext decodes a keyed-next envelope or fails with "label: err\noutput".
func e39DecodeNext(t *testing.T, label, output string) commands.NextResponse {
	t.Helper()
	var response commands.NextResponse
	if err := json.Unmarshal([]byte(output), &response); err != nil {
		t.Fatalf("%s: %v\n%s", label, err, output)
	}
	return response
}

// e39ServeGet issues a GET against mux and returns the recorded response.
func e39ServeGet(mux *http.ServeMux, path string) *httptest.ResponseRecorder {
	recorder := httptest.NewRecorder()
	mux.ServeHTTP(recorder, httptest.NewRequest(http.MethodGet, path, nil))
	return recorder
}

// ---- TC-001 ----

func e39TC001CreateAndParse(t *testing.T, questionRepo *repository.QuestionRepository) {
	t.Helper()
	ctx := context.Background()
	questionSvc, err := services.NewQuestionService(questionRepo)
	if err != nil {
		t.Fatalf("NewQuestionService() error = %v", err)
	}
	created, err := questionSvc.CreateQuestion(ctx, services.CreateQuestionInput{
		Title: "Release decision needed", Summary: "Choose the gate", Requester: "release-manager", Blocking: true,
	})
	if err != nil {
		t.Fatalf("CreateQuestion() error = %v", err)
	}
	if created.Key != "Q001" {
		t.Fatalf("canonical key = %q, want Q001", created.Key)
	}

	parsed := keys.NewKeyService().Parse("Q001")
	if parsed.EntityType != keys.EntityTypeQuestion || parsed.Normalized != "Q001" {
		t.Fatalf("Parse(Q001) = %#v, want canonical Question key", parsed)
	}
}

func e39TC001PersistedRecord(t *testing.T, questionRepo *repository.QuestionRepository) *services.EntityRegistry {
	t.Helper()
	registry := services.NewEntityRegistry()
	registry.Register(models.EntityTypeQuestion, services.NewQuestionRepositoryAdapter(questionRepo))
	adapter, err := registry.GetRepository(models.EntityTypeQuestion)
	if err != nil {
		t.Fatalf("GetRepository(question) error = %v", err)
	}
	persisted, err := adapter.GetByKey(context.Background(), "Q001")
	if err != nil {
		t.Fatalf("adapter.GetByKey(Q001) error = %v", err)
	}
	if persisted.GetEntityType() != models.EntityTypeQuestion || persisted.GetKey() != "Q001" || persisted.GetTitle() != "Release decision needed" || persisted.GetStatus() != "draft" {
		t.Fatalf("persisted I-01 base record = %#v", persisted)
	}
	return registry
}

func e39TC001ContextRoundTrip(t *testing.T, contextSvc *services.ContextService) {
	t.Helper()
	ctx := context.Background()
	if err := contextSvc.SetContextField(ctx, models.EntityTypeQuestion, "Q001", "current_step", "awaiting decision"); err != nil {
		t.Fatalf("SetContextField() error = %v", err)
	}
	contextData, err := contextSvc.GetContext(ctx, models.EntityTypeQuestion, "Q001")
	if err != nil || !e39HasCurrentStep(contextData, "awaiting decision") {
		t.Fatalf("GetContext() = %#v, %v, want typed ContextData", contextData, err)
	}
}

func e39TC001ClearAndReject(t *testing.T, contextSvc *services.ContextService) {
	t.Helper()
	ctx := context.Background()
	if err := contextSvc.ClearContext(ctx, models.EntityTypeQuestion, "Q001"); err != nil {
		t.Fatalf("ClearContext() error = %v", err)
	}
	if cleared, err := contextSvc.GetContext(ctx, models.EntityTypeQuestion, "Q001"); err != nil || cleared != nil {
		t.Fatalf("GetContext() after ClearContext = %#v, %v, want nil", cleared, err)
	}

	for _, field := range []string{"question_state", "metadata"} {
		if err := contextSvc.SetContextField(ctx, models.EntityTypeQuestion, "Q001", field, "forbidden"); err == nil {
			t.Errorf("SetContextField(%q) error = nil, want rejection", field)
		}
	}
	if unchanged, err := contextSvc.GetContext(ctx, models.EntityTypeQuestion, "Q001"); err != nil || unchanged != nil {
		t.Fatalf("invalid context write mutated Question: %#v, %v", unchanged, err)
	}
}

// ---- TC-007 ----

func e39TC007DocLinks(t *testing.T, f *tc007Fixture) int {
	t.Helper()
	return countTC007Where(t, f.sqlDB, "entity_documents", "entity_type = 'question' AND entity_id = ?", f.q1.ID)
}

func e39TC007DocumentsLink(t *testing.T, f *tc007Fixture, docSvc *services.EntityDocumentService) {
	t.Helper()
	ctx := f.ctx
	if _, err := docSvc.LinkDocumentByKey(ctx, f.q1.Key, "Question spec", "docs/question-spec.md"); err != nil {
		t.Fatalf("LinkDocumentByKey(question) error = %v", err)
	}
	if docs, err := docSvc.ListDocumentsByKey(ctx, f.q1.Key); err != nil || len(docs) != 1 {
		t.Fatalf("ListDocumentsByKey(question) = %#v, %v, want one document", docs, err)
	}
	docLinksBefore := e39TC007DocLinks(t, f)
	if _, err := docSvc.LinkDocumentByKey(ctx, "Q404", "missing Question", "docs/missing.md"); err == nil {
		t.Fatal("LinkDocumentByKey(Q404) error = nil")
	}
	if got := e39TC007DocLinks(t, f); got != docLinksBefore {
		t.Fatalf("missing Question document link changed rows: got %d, want %d", got, docLinksBefore)
	}
}

func e39TC007DocumentsUnlink(t *testing.T, f *tc007Fixture, docSvc *services.EntityDocumentService) {
	t.Helper()
	ctx := f.ctx
	if err := docSvc.UnlinkDocumentByKey(ctx, f.q1.Key, "Question spec"); err != nil {
		t.Fatalf("UnlinkDocumentByKey(question) error = %v", err)
	}
	if docs, err := docSvc.ListDocumentsByKey(ctx, f.q1.Key); err != nil || len(docs) != 0 {
		t.Fatalf("ListDocumentsByKey(question) after unlink = %#v, %v, want no links", docs, err)
	}
	if got := e39TC007DocLinks(t, f); got != 0 {
		t.Fatalf("UnlinkDocumentByKey(question) left %d durable links, want 0", got)
	}
	if err := docSvc.UnlinkDocumentByKey(ctx, "Q404", "Question spec"); err == nil {
		t.Fatal("UnlinkDocumentByKey(Q404) error = nil")
	}
	if got := e39TC007DocLinks(t, f); got != 0 {
		t.Fatalf("missing Question document unlink changed rows: got %d, want 0", got)
	}
}

func e39TC007ContextRejectsReserved(t *testing.T, f *tc007Fixture, contextBeforeInvalid string) {
	t.Helper()
	for _, field := range []string{"question_state", "metadata"} {
		if err := f.contextSvc.SetContextField(f.ctx, models.EntityTypeQuestion, f.q1.Key, field, "forbidden"); err == nil {
			t.Errorf("SetContextField(%q) error = nil, want rejection", field)
		}
		if got := questionStateTC007(t, f.sqlDB, f.q1.Key); got != contextBeforeInvalid {
			t.Fatalf("invalid context field %q mutated Question state: got %q, want %q", field, got, contextBeforeInvalid)
		}
	}
}

// ---- TC-008 ----

// e39TC008Row is one CLI invocation and the output fragment it must contain.
type e39TC008Row struct {
	label string
	args  []string
	want  string
}

func e39TC008Runner(t *testing.T, dbPath string) func(args ...string) string {
	shark := buildSharkTC008(t)
	return func(args ...string) string {
		t.Helper()
		command := exec.Command(shark, append([]string{"--db", dbPath, "--json"}, args...)...)
		command.Dir = projectRootTC011(t)
		output, err := command.CombinedOutput()
		if err != nil {
			t.Fatalf("shark %s failed: %v\n%s", strings.Join(args, " "), err, output)
		}
		return string(output)
	}
}

func e39TC008Expect(t *testing.T, run func(args ...string) string, rows []e39TC008Row) {
	t.Helper()
	for _, row := range rows {
		if output := run(row.args...); !strings.Contains(output, row.want) {
			t.Fatalf("%s output = %s", row.label, output)
		}
	}
}

var e39TC008CreateRows = []e39TC008Row{
	{"specific create", []string{"question", "create", "Specific transport", "--summary", "specific summary", "--requester", "specific-owner", "--blocking"}, `"key": "Q001"`},
	{"generic create", []string{"create", "question", "Generic transport", "--summary", "generic summary", "--requester", "generic-owner"}, `"key": "Q002"`},
}

var e39TC008MutationRows = []e39TC008Row{
	{"specific update", []string{"question", "update", "Q001", "--title", "Specific transport updated"}, "Specific transport updated"},
	{"generic update", []string{"update", "Q002", "--summary", "Generic transport updated", "--blocking"}, "Generic transport updated"},
	{"generic link", []string{"link", "Q001", "Q002", "--type=linked_to"}, `"from_entity_type": "question"`},
	{"generic note", []string{"create", "note", "Q001", "Question transport note", "--type=comment"}, `"entity_type": "question"`},
	{"generic related-docs add", []string{"related-docs", "add", "Question transport document", "docs/plan/E39-question-and-decision-workflow-management/E39-F01-question-entity-and-platform-registration/spec.md", "--question", "Q001"}, `"linked_to": "question"`},
	{"generic related-docs list", []string{"related-docs", "list", "--question", "Q001"}, "Question transport document"},
	{"generic related-docs delete", []string{"related-docs", "delete", "Question transport document", "--question", "Q001"}, `"parent": "question"`},
	{"generic context set", []string{"context", "set", "Q001", "--field", "current_step", "--value", "transport-check"}, `"entity_type": "question"`},
	{"generic context get", []string{"context", "get", "Q001"}, "transport-check"},
	{"generic history", []string{"history", "Q001"}, "draft"},
}

var e39TC008DeleteRows = []e39TC008Row{
	{"generic delete", []string{"delete", "Q002"}, `"deleted": "Q002"`},
	{"specific delete", []string{"question", "delete", "Q001"}, `"deleted": "Q001"`},
}

func e39TC008RegisteredReads(t *testing.T, run func(args ...string) string) {
	t.Helper()
	for _, invocation := range [][]string{
		{"question", "get", "Q001"}, {"get", "Q001"}, {"question", "status", "Q001"},
		{"question", "list", "--status", "draft", "--requester", "specific-owner", "--blocking=true", "--limit=1", "--offset=0"},
		{"list", "question", "--status", "draft", "--requester", "specific-owner", "--blocking=true", "--limit=1", "--offset=0"},
	} {
		if output := run(invocation...); !strings.Contains(output, `"key": "Q001"`) {
			t.Fatalf("registered transport %q output = %s", invocation, output)
		}
	}
}

// e39TC008HTTPMatrix uses real service/repository dependencies and every
// public method-qualified route.
func e39TC008HTTPMatrix(t *testing.T, dbPath string) {
	t.Helper()
	sqlDB := e39InitDB(t, dbPath, "")
	questionSvc, err := services.NewQuestionService(repository.NewQuestionRepository(repository.NewDB(sqlDB)))
	if err != nil {
		t.Fatalf("NewQuestionService() error = %v", err)
	}
	mux := http.NewServeMux()
	api.NewQuestionHandler(questionSvc).RegisterRoutes(mux)
	for _, tc := range []struct {
		method, path, body string
		wantCode           int
	}{
		{http.MethodPost, "/api/v1/questions", `{"title":"HTTP transport","summary":"http summary","requester":"http-owner"}`, http.StatusCreated},
		{http.MethodGet, "/api/v1/questions/Q003", "", http.StatusOK},
		{http.MethodGet, "/api/v1/questions?requester=http-owner&limit=1", "", http.StatusOK},
		{http.MethodPatch, "/api/v1/questions/Q003", `{"summary":"http updated"}`, http.StatusOK},
		{http.MethodDelete, "/api/v1/questions/Q003", "", http.StatusNoContent},
	} {
		recorder := httptest.NewRecorder()
		mux.ServeHTTP(recorder, httptest.NewRequest(tc.method, tc.path, strings.NewReader(tc.body)))
		if recorder.Code != tc.wantCode {
			t.Fatalf("%s %s status=%d body=%s, want %d", tc.method, tc.path, recorder.Code, recorder.Body.String(), tc.wantCode)
		}
	}
}

// ---- TC-013 ----

const e39TC013Sentinel = "TC013-context-sentinel-must-not-project"

func e39TC013Setup(t *testing.T, dbPath string) (*sql.DB, *services.QuestionService) {
	t.Helper()
	createdOutput := runSharkTC013(t, dbPath, "--json", "question", "create", "Runtime question", "--summary", "Runtime summary", "--requester", "runtime-owner", "--blocking")
	if !strings.Contains(createdOutput, `"key": "Q001"`) {
		t.Fatalf("question create output = %s, want Q001", createdOutput)
	}
	runSharkTC013(t, dbPath, "--json", "question", "create", "Linked runtime question", "--summary", "Linked summary", "--requester", "runtime-owner")

	sqlDB := e39InitDB(t, dbPath, "")
	questionRepo := repository.NewQuestionRepository(repository.NewDB(sqlDB))
	questionSvc, err := services.NewQuestionService(questionRepo)
	if err != nil {
		t.Fatalf("NewQuestionService() error = %v", err)
	}
	registry := services.NewEntityRegistry()
	registry.Register(models.EntityTypeQuestion, services.NewQuestionRepositoryAdapter(questionRepo))
	contextSvc, err := services.NewContextService(registry)
	if err != nil {
		t.Fatalf("NewContextService() error = %v", err)
	}
	if err := contextSvc.SetContextField(context.Background(), models.EntityTypeQuestion, "Q001", "current_step", e39TC013Sentinel); err != nil {
		t.Fatalf("SetContextField() error = %v", err)
	}
	return sqlDB, questionSvc
}

// e39TC013MetadataOnly checks search and viewer output stay metadata-only.
func e39TC013MetadataOnly(t *testing.T, dbPath string, sqlDB *sql.DB) {
	t.Helper()
	// Search must find the persisted Question through the real CLI/index path,
	// but ContextData is never indexed or returned. This also proves the F01
	// Question service wired its incremental indexer rather than relying on a
	// test-only rebuild.
	searchOutput := runSharkTC013(t, dbPath, "--json", "search", "Runtime", "--type=question")
	if !strings.Contains(searchOutput, `"entity_type": "question"`) || !strings.Contains(searchOutput, `"key": "Q001"`) || strings.Contains(searchOutput, e39TC013Sentinel) {
		t.Fatalf("Question search output did not preserve metadata-only discovery: %s", searchOutput)
	}

	// Exercise the production viewer wiring and its existing generic history
	// endpoint. Q001 must resolve as a Question, and the response must not
	// project the ContextData sentinel.
	viewerServices := viewerserver.WireServices(repository.NewDB(sqlDB), projectRootTC011(t))
	viewerMux := http.NewServeMux()
	viewerapi.NewViewerHandler(viewerServices.ViewerService).RegisterRoutes(viewerMux, "/api/v1/viewer")
	viewerResponse := e39ServeGet(viewerMux, "/api/v1/viewer/history/Q001")
	if viewerResponse.Code != http.StatusOK || !strings.Contains(viewerResponse.Body.String(), `"entity_type":"question"`) || strings.Contains(viewerResponse.Body.String(), e39TC013Sentinel) {
		t.Fatalf("Question viewer output did not preserve metadata-only projection: status=%d body=%s", viewerResponse.Code, viewerResponse.Body.String())
	}
}

func e39TC013QuestionAPI(t *testing.T, questionSvc *services.QuestionService) {
	t.Helper()
	mux := http.NewServeMux()
	api.NewQuestionHandler(questionSvc).RegisterRoutes(mux)
	response := e39ServeGet(mux, "/api/v1/questions/Q001")
	if response.Code != http.StatusOK {
		t.Fatalf("GET /api/v1/questions/Q001 status = %d, body = %s", response.Code, response.Body.String())
	}
	var apiQuestion models.Question
	if err := json.Unmarshal(response.Body.Bytes(), &apiQuestion); err != nil {
		t.Fatalf("decode Question API response: %v", err)
	}
	if apiQuestion.Key != "Q001" || strings.Contains(response.Body.String(), e39TC013Sentinel) {
		t.Fatalf("Question API response did not preserve metadata-only projection: %s", response.Body.String())
	}
}

var e39TC013DeleteScope = map[string]string{
	"questions":            "key = 'Q001'",
	"entity_relationships": "from_entity_type = 'question' AND from_entity_id = 1",
	"entity_history":       "entity_type = 'question' AND entity_id = 1",
}

func e39TC013PreDeleteCounts(t *testing.T, sqlDB *sql.DB) {
	t.Helper()
	ctx := context.Background()
	var questions, relationships, history int
	if err := sqlDB.QueryRowContext(ctx, "SELECT COUNT(*) FROM questions WHERE key = 'Q001'").Scan(&questions); err != nil {
		t.Fatalf("count Question before delete: %v", err)
	}
	if err := sqlDB.QueryRowContext(ctx, "SELECT COUNT(*) FROM entity_relationships WHERE from_entity_type = 'question' AND from_entity_id = 1").Scan(&relationships); err != nil {
		t.Fatalf("count Question relationships before delete: %v", err)
	}
	if err := sqlDB.QueryRowContext(ctx, "SELECT COUNT(*) FROM entity_history WHERE entity_type = 'question' AND entity_id = 1").Scan(&history); err != nil {
		t.Fatalf("count Question history before delete: %v", err)
	}
	if questions != 1 || relationships != 1 || history == 0 {
		t.Fatalf("pre-delete evidence counts = questions:%d relationships:%d history:%d, want 1/1/non-zero", questions, relationships, history)
	}
}

func e39TC013DeleteCascade(t *testing.T, dbPath string, sqlDB *sql.DB) {
	t.Helper()
	deletedOutput := runSharkTC013(t, dbPath, "--json", "question", "delete", "Q001")
	if !strings.Contains(deletedOutput, `"deleted": "Q001"`) {
		t.Fatalf("question delete output = %s", deletedOutput)
	}
	for table, predicate := range e39TC013DeleteScope {
		var count int
		if err := sqlDB.QueryRowContext(context.Background(), fmt.Sprintf("SELECT COUNT(*) FROM %s WHERE %s", table, predicate)).Scan(&count); err != nil {
			t.Fatalf("count %s after delete: %v", table, err)
		}
		if count != 0 {
			t.Errorf("%s rows after Question delete = %d, want 0", table, count)
		}
	}
}

// ---- TC-002 ----

func e39TC002AssertFirstPending(t *testing.T, dbPath, wantResponder, wantStatus string) {
	t.Helper()
	output := runSharkTC013(t, dbPath, "--json", "next", "Q001")
	var response commands.NextResponse
	if err := json.Unmarshal([]byte(output), &response); err != nil {
		t.Fatalf("TC-002 decode keyed next = %v\n%s", err, output)
	}
	if response.EntityKey != "Q001" || response.EntityType != "question" || response.Status != wantStatus || response.Action != "spawn_agent" {
		t.Fatalf("TC-002 keyed next envelope = %#v, want Q001/question/%s/spawn_agent", response, wantStatus)
	}
	if !strings.Contains(response.Prompt, "currently routed responder: "+wantResponder) {
		t.Fatalf("TC-002 prompt = %q, want first pending responder %q", response.Prompt, wantResponder)
	}
	for _, other := range []string{"alice", "bob", "carol"} {
		if other != wantResponder && strings.Contains(response.Prompt, other) {
			t.Fatalf("TC-002 prompt exposes non-current responder %q: %q", other, response.Prompt)
		}
	}
}

// e39TC002AssertPause requires the keyed next envelope to be a pause that
// does not contain the forbidden fragment (when one is given).
func e39TC002AssertPause(t *testing.T, dbPath, when, want, forbidden string) {
	t.Helper()
	output := runSharkTC013(t, dbPath, "--json", "next", "Q001")
	var response commands.NextResponse
	err := json.Unmarshal([]byte(output), &response)
	if err != nil || response.Action != "pause" || (forbidden != "" && strings.Contains(output, forbidden)) {
		t.Fatalf("TC-002 keyed next %s = %s, decode error = %v, want %s", when, output, err, want)
	}
}
