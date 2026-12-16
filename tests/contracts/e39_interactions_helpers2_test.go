package contracts

import (
	"context"
	"database/sql"
	"encoding/json"
	"io"
	"net"
	"net/http"
	"strings"
	"testing"

	"github.com/jwwelbor/shark-task-manager/internal/api"
	commands "github.com/jwwelbor/shark-task-manager/internal/cli/commands"
	"github.com/jwwelbor/shark-task-manager/internal/models"
	"github.com/jwwelbor/shark-task-manager/internal/repository"
	"github.com/jwwelbor/shark-task-manager/internal/services"
	viewerserver "github.com/jwwelbor/shark-task-manager/internal/viewer/server"
)

// e39AssertPausedRun requires a `shark run` JSON payload to report outcome=paused.
func e39AssertPausedRun(t *testing.T, label, output string) {
	t.Helper()
	var runResult struct {
		Outcome string `json:"outcome"`
	}
	if err := json.Unmarshal([]byte(output), &runResult); err != nil || runResult.Outcome != "paused" {
		t.Fatalf("TC-003 %s = %s, err=%v; want paused", label, output, err)
	}
}

// ---- TC-003 ----

type e39TC003Env struct {
	t      *testing.T
	dbPath string
	sqlDB  *sql.DB
}

var e39TC003Want = services.QuestionBlock{QuestionKey: "Q001", Summary: "Choose release", ResolutionOwner: "release-owner", CurrentResponder: "alice"}

func (e *e39TC003Env) run(args ...string) string {
	e.t.Helper()
	return runSharkTC013(e.t, e.dbPath, args...)
}

func (e *e39TC003Env) assertHandoff(label, output string) {
	t := e.t
	t.Helper()
	if index := strings.LastIndex(output, "\nexit status "); index >= 0 {
		output = output[:index]
	}
	output = strings.TrimSpace(output)
	var envelope struct {
		Action        string                  `json:"action"`
		QuestionBlock *services.QuestionBlock `json:"question_block"`
	}
	if err := json.Unmarshal([]byte(output), &envelope); err != nil {
		t.Fatalf("TC-003 decode %s: %v\n%s", label, err, output)
	}
	if envelope.QuestionBlock == nil || *envelope.QuestionBlock != e39TC003Want {
		t.Fatalf("TC-003 %s handoff = %#v, want %#v", label, envelope.QuestionBlock, e39TC003Want)
	}
	encoded, _ := json.Marshal(envelope.QuestionBlock)
	var fields map[string]json.RawMessage
	if err := json.Unmarshal(encoded, &fields); err != nil || len(fields) != 4 {
		t.Fatalf("TC-003 %s compact fields = %v, decode error = %v", label, fields, err)
	}
}

func e39TC003Seed(t *testing.T, dbPath string) *sql.DB {
	t.Helper()
	ctx := context.Background()
	sqlDB := e39InitDB(t, dbPath, "TC-003 ")
	repoDB := repository.NewDB(sqlDB)
	epic := &models.Epic{BaseEntity: models.BaseEntity{Key: "E01", Title: "I-03 contract epic"}, Status: models.EpicStatusActive, Priority: models.PriorityMedium}
	e39Must(t, "TC-003 seed epic", repository.NewEpicRepository(repoDB).Create(ctx, epic))
	feature := &models.Feature{BaseEntity: models.BaseEntity{Key: "E01-F01", Title: "I-03 blocked feature"}, EpicID: epic.ID, Status: models.FeatureStatusDraft}
	e39Must(t, "TC-003 seed feature", repository.NewFeatureRepository(repoDB).Create(ctx, feature))
	// The peer stays live so TC-003 can prove that keyed-next cascade drops a
	// blocked child and continues to an unrelated eligible sibling.
	unlinkedFeature := &models.Feature{BaseEntity: models.BaseEntity{Key: "E01-F02", Title: "I-03 unlinked feature"}, EpicID: epic.ID, Status: models.FeatureStatus("research")}
	e39Must(t, "TC-003 seed unlinked feature", repository.NewFeatureRepository(repoDB).Create(ctx, unlinkedFeature))

	// These two public calls create the I-01 record and its I-02 workflow
	// state. The link is then driven through the normal generic transport.
	runSharkTC013(t, dbPath, "--json", "question", "create", "I-03 gate", "--summary", "Choose release", "--requester", "release-owner", "--blocking")
	runSharkTC013(t, dbPath, "--json", "question", "configure-workflow", "Q001", "--resolution-owner", "release-owner", "--responder", "alice")
	runSharkTC013(t, dbPath, "--json", "link", "Q001", "E01-F01", "--type", "question_blocks")
	return sqlDB
}

func e39TC003NextAndCascade(e *e39TC003Env) {
	t := e.t
	t.Helper()
	nextOutput := e.run("--json", "next", "E01-F01")
	e.assertHandoff("next", nextOutput)
	var next commands.NextResponse
	if err := json.Unmarshal([]byte(nextOutput), &next); err != nil || next.Action != "pause" || next.Prompt != "" {
		t.Fatalf("TC-003 next = %#v, err=%v; want pause without prompt", next, err)
	}

	// TC-003: execute the keyed public cascade over the real SQLite hierarchy.
	// The direct child remains paused with its compact handoff, but it is not a
	// live cascade candidate; the sibling must be selected without inheriting
	// the blocked child's handoff or a Question-owned dispatch prompt.
	cascadeNext := e39DecodeNext(t, "TC-003 decode keyed cascade next", e.run("--json", "next", "E01"))
	if cascadeNext.EntityKey != "E01-F02" || cascadeNext.Action != "spawn_agent" || cascadeNext.QuestionBlock != nil {
		t.Fatalf("TC-003 keyed cascade next = %#v, want unblocked sibling E01-F02 dispatch", cascadeNext)
	}
	if got := cascadeNext.ResolvedVia; len(got) != 1 || got[0] != "E01" {
		t.Fatalf("TC-003 keyed cascade resolved_via = %v, want [E01]", got)
	}
}

func e39TC003AllParked(e *e39TC003Env) {
	t := e.t
	t.Helper()
	// TC-003: when every selected cascade child is parked by the same direct
	// Question gate, the public keyed-next result remains a compact pause. The
	// parent must not erase the only actionable I-03 handoff while collapsing
	// the all-parked child set into its normal pause result.
	e.run("--json", "link", "Q001", "E01-F02", "--type", "question_blocks")
	allParkedBefore := databaseSnapshotTC011(t, e.sqlDB)
	allParkedOutput := e.run("--json", "next", "E01")
	e.assertHandoff("next cascade all parked", allParkedOutput)
	allParked := e39DecodeNext(t, "TC-003 decode all-parked keyed cascade next", allParkedOutput)
	if allParked.EntityKey != "E01" || allParked.Action != "pause" || allParked.Prompt != "" {
		t.Fatalf("TC-003 all-parked keyed cascade next = %#v, want compact parent pause", allParked)
	}
	if after := databaseSnapshotTC011(t, e.sqlDB); after != allParkedBefore {
		t.Fatal("TC-003 all-parked keyed cascade next mutated durable state")
	}
	e.run("--json", "unlink", "Q001", "E01-F02", "--type", "question_blocks")
}

func e39TC003DirectRuns(e *e39TC003Env) {
	t := e.t
	t.Helper()
	runOutput := e.run("--json", "run", "E01-F01", "--dry-run")
	e.assertHandoff("run dry-run", runOutput)
	e39AssertPausedRun(t, "run", runOutput)

	// TC-003: the normal public runner must return the identical compact
	// handoff without starting a worker when the directly requested candidate
	// is blocked.
	normalRunOutput := e.run("--json", "run", "E01-F01")
	e.assertHandoff("run normal", normalRunOutput)
	e39AssertPausedRun(t, "normal run", normalRunOutput)
}

func e39TC003CascadeRuns(e *e39TC003Env) {
	t := e.t
	t.Helper()
	// TC-003: restore the second direct gate edge so every selected child is
	// parked. The sibling-fall-through matrix is TC-308 below; this assertion
	// specifically proves that an all-parked public cascade retains the compact
	// handoff from its first blocked child.
	e.run("--json", "link", "Q001", "E01-F02", "--type", "question_blocks")
	// This exercises the public in-process child preflight rather than a
	// controller-only seam.
	cascadeRunOutput := e.run("--json", "run", "E01", "--dry-run")
	e.assertHandoff("run cascade dry-run", cascadeRunOutput)
	e39AssertPausedRun(t, "cascade run", cascadeRunOutput)
	normalCascadeOutput := e.run("--json", "run", "E01")
	e.assertHandoff("run cascade normal", normalCascadeOutput)
	e39AssertPausedRun(t, "normal cascade run", normalCascadeOutput)
	e.run("--json", "unlink", "Q001", "E01-F02", "--type", "question_blocks")
}

func e39TC003BlockedAdvance(e *e39TC003Env) {
	t := e.t
	t.Helper()
	before := databaseSnapshotTC011(t, e.sqlDB)
	advanceOutput := runSharkTC011Failure(t, e.dbPath, "--json", "status", "advance", "E01-F01")
	e.assertHandoff("status advance", advanceOutput)
	if !strings.Contains(advanceOutput, `"code": "QUESTION_BLOCKED"`) {
		t.Fatalf("TC-003 blocked advance output = %s, want QUESTION_BLOCKED", advanceOutput)
	}
	if after := databaseSnapshotTC011(t, e.sqlDB); after != before {
		t.Fatal("TC-003 paused/rejected public boundaries mutated durable state")
	}
}

func e39TC003LifecycleAndClosure(e *e39TC003Env) {
	t := e.t
	t.Helper()
	// TC-311: a gate edge changes neither the Question's own lifecycle caller
	// nor legacy generic blocks on a peer candidate.
	questionNext := e.run("--json", "next", "Q001")
	var questionResponse commands.NextResponse
	if err := json.Unmarshal([]byte(questionNext), &questionResponse); err != nil || questionResponse.Action != "spawn_agent" || questionResponse.QuestionBlock != nil {
		t.Fatalf("TC-311 Question lifecycle next = %#v, err=%v; want ordinary dispatch", questionResponse, err)
	}
	e.run("link", "Q001", "E01-F02", "--type", "blocks")
	peerNext := e.run("--json", "next", "E01-F02")
	var peerResponse commands.NextResponse
	if err := json.Unmarshal([]byte(peerNext), &peerResponse); err != nil || peerResponse.Action == "pause" || peerResponse.QuestionBlock != nil {
		t.Fatalf("TC-311 generic blocks peer next = %#v, err=%v; want ordinary non-gate dispatch", peerResponse, err)
	}

	// TC-310: only the Question lifecycle closure clears the direct predicate;
	// the linked feature remains untouched until the caller retries its normal
	// supported transition.
	e.run("--json", "question", "withdraw", "Q001", "--owner", "release-owner", "--reason", "decision withdrawn")
	resumed := e.run("--json", "status", "advance", "E01-F01")
	if strings.Contains(resumed, "question_block") || strings.Contains(resumed, "QUESTION_BLOCKED") {
		t.Fatalf("TC-310 closed Question still blocks feature advance: %s", resumed)
	}
}

// ---- TC-004 ----

func e39TC004Seed(t *testing.T, dbPath string) *sql.DB {
	t.Helper()
	ctx := context.Background()
	sqlDB := e39InitDB(t, dbPath, "TC-004 ")
	repoDB := repository.NewDB(sqlDB)
	epic := &models.Epic{BaseEntity: models.BaseEntity{Key: "E01", Title: "X-06 producer epic"}, Status: models.EpicStatusDraft, Priority: models.PriorityMedium}
	e39Must(t, "TC-004 seed epic", repository.NewEpicRepository(repoDB).Create(ctx, epic))
	feature := &models.Feature{BaseEntity: models.BaseEntity{Key: "E01-F01", Title: "X-06 linked work"}, EpicID: epic.ID, Status: models.FeatureStatusDraft}
	e39Must(t, "TC-004 seed feature", repository.NewFeatureRepository(repoDB).Create(ctx, feature))

	// Use the public lifecycle commands to make the durable I-01/I-02 record;
	// source relationship creation deliberately also uses the public generic
	// command so this remains a provider-neutral handoff test.
	runSharkTC013(t, dbPath, "--json", "question", "create", "X-06 decision", "--summary", "Choose the release", "--requester", "release-owner", "--blocking")
	runSharkTC013(t, dbPath, "--json", "question", "configure-workflow", "Q001", "--resolution-owner", "release-owner", "--responder", "alice")
	runSharkTC013(t, dbPath, "--json", "link", "Q001", "E01-F01", "--type", "question_blocks")
	return sqlDB
}

func e39TC004AssertCompact(t *testing.T, label, payload string) {
	t.Helper()
	for _, forbidden := range []string{"context_data", "responses", "evidence_pointer", "resolution_pointer", "resolution_kind", "relationship_id", "prompt", "credential"} {
		if strings.Contains(payload, forbidden) {
			t.Fatalf("TC-004 %s leaks forbidden compact field %q: %s", label, forbidden, payload)
		}
	}
}

func e39TC004CLIReads(t *testing.T, dbPath string) {
	t.Helper()
	openOutput := runSharkTC013(t, dbPath, "--json", "question", "open-by-responder", "alice", "--limit", "50", "--offset", "0")
	if !strings.Contains(openOutput, `"key": "Q001"`) {
		t.Fatalf("TC-004 open-by-responder = %s, want Q001", openOutput)
	}
	e39TC004AssertCompact(t, "CLI open-by-responder", openOutput)

	blockingOutput := runSharkTC013(t, dbPath, "--json", "question", "blocking-for", "E01-F01", "--limit", "50", "--offset", "0")
	if !strings.Contains(blockingOutput, `"question_key": "Q001"`) || !strings.Contains(blockingOutput, `"current_responder": "alice"`) {
		t.Fatalf("TC-004 blocking-for = %s, want compact I-03 handoff", blockingOutput)
	}
	e39TC004AssertCompact(t, "CLI blocking-for", blockingOutput)

	fullOutput := runSharkTC013(t, dbPath, "--json", "question", "full", "Q001", "--actor", "alice")
	if !strings.Contains(fullOutput, `"key": "Q001"`) || !strings.Contains(fullOutput, `"responders"`) || strings.Contains(fullOutput, "context_data") {
		t.Fatalf("TC-004 full read = %s, want authorized bounded full projection", fullOutput)
	}
	// I-02's public resume seam remains a Question key and current responder;
	// it does not receive a linked-work action or a host-owned queue payload.
	nextOutput := runSharkTC013(t, dbPath, "--json", "next", "Q001")
	next := e39DecodeNext(t, "TC-004 decode keyed next", nextOutput)
	if next.EntityKey != "Q001" || next.Action != "spawn_agent" || strings.Contains(nextOutput, "E01-F01") {
		t.Fatalf("TC-004 keyed next = %#v, want Question-only serial handoff", next)
	}
}

func e39TC004HTTPReads(t *testing.T, sqlDB *sql.DB) *http.ServeMux {
	t.Helper()
	// The HTTP path is wired through the production viewer composition root,
	// not a test-created service with optional read dependencies omitted.
	svcs := viewerserver.WireServices(repository.NewDB(sqlDB), projectRootTC011(t))
	mux := http.NewServeMux()
	api.NewQuestionHandler(svcs.QuestionService).RegisterRoutes(mux)
	for _, tc := range []struct {
		path string
		want string
	}{
		{"/api/v1/questions/open-by-responder?responder=alice", `"key":"Q001"`},
		{"/api/v1/questions/blocking-for?entity_key=E01-F01", `"question_key":"Q001"`},
		{"/api/v1/questions/Q001/full?actor=release-owner", `"resolution_owner":"release-owner"`},
	} {
		recorder := e39ServeGet(mux, tc.path)
		if recorder.Code != http.StatusOK || !strings.Contains(recorder.Body.String(), tc.want) {
			t.Fatalf("TC-004 GET %s = %d %s, want %q", tc.path, recorder.Code, recorder.Body.String(), tc.want)
		}
		if !strings.Contains(tc.path, "/full?") {
			e39TC004AssertCompact(t, "HTTP "+tc.path, recorder.Body.String())
		}
	}
	return mux
}

func e39TC004ForbiddenProbes(t *testing.T, dbPath string, mux *http.ServeMux) {
	t.Helper()
	// TC-407's forbidden manifest remains black-box observable: no base full
	// switch, generic responder filter, queue route, or E38 activation route.
	for _, args := range [][]string{
		{"question", "get", "Q001", "--full"},
		{"question", "list", "--responder", "alice"},
		{"question", "queue", "Q001"},
		{"e38", "resume", "Q001"},
	} {
		output := runSharkTC011Failure(t, dbPath, args...)
		if strings.TrimSpace(output) == "" {
			t.Fatalf("TC-407 %s returned an empty rejection", strings.Join(args, " "))
		}
	}
	for _, path := range []string{
		"/api/v1/questions?responder=alice",
		"/api/v1/questions/Q001/queue",
		"/api/v1/e38/questions/Q001",
	} {
		recorder := e39ServeGet(mux, path)
		if recorder.Code < http.StatusBadRequest {
			t.Fatalf("TC-407 forbidden GET %s status=%d body=%s", path, recorder.Code, recorder.Body.String())
		}
	}
}

// ---- TC-406/407/408 ----

const e39TC406Sentinel = "TC-406-private-context"

func e39TC406SeedContext(t *testing.T, sqlDB *sql.DB) {
	t.Helper()
	questionRepo := repository.NewQuestionRepository(repository.NewDB(sqlDB))
	registry := services.NewEntityRegistry()
	registry.Register(models.EntityTypeQuestion, services.NewQuestionRepositoryAdapter(questionRepo))
	contextSvc, err := services.NewContextService(registry)
	if err != nil {
		t.Fatalf("TC-406 construct Question context service: %v", err)
	}
	if err := contextSvc.SetContextField(context.Background(), models.EntityTypeQuestion, "Q001", "current_step", e39TC406Sentinel); err != nil {
		t.Fatalf("TC-406 seed context sentinel: %v", err)
	}
}

func e39TC406AssertCompact(t *testing.T, label, payload string) {
	t.Helper()
	for _, forbidden := range []string{"context_data", "responses", "evidence_pointer", "resolution_pointer", "resolution_kind", "relationship_id", "prompt", "credential"} {
		if strings.Contains(payload, forbidden) {
			t.Fatalf("%s leaked compact-only field %q: %s", label, forbidden, payload)
		}
	}
	if strings.Contains(payload, e39TC406Sentinel) {
		t.Fatalf("%s leaked persisted context sentinel: %s", label, payload)
	}
}

func e39TC406CLICompactReads(t *testing.T, dbPath string) {
	t.Helper()
	// TC-406: existing CLI reads retain their compact projections and the
	// generic discovery surface does not grow focused filters or a full switch.
	for _, tc := range []struct {
		name string
		args []string
		want string
	}{
		{"question get", []string{"--json", "question", "get", "Q001"}, `"key": "Q001"`},
		{"question list", []string{"--json", "question", "list"}, `"key": "Q001"`},
		{"search", []string{"--json", "search", "F04 boundary", "--type=question"}, `"key": "Q001"`},
	} {
		output := runSharkTC013(t, dbPath, tc.args...)
		if !strings.Contains(output, tc.want) {
			t.Fatalf("TC-406 CLI %s = %s, want %s", tc.name, output, tc.want)
		}
		e39TC406AssertCompact(t, "TC-406 CLI "+tc.name, output)
	}
}

func e39TC406CLIRejections(t *testing.T, dbPath string) {
	t.Helper()
	for _, args := range [][]string{
		{"question", "get", "Q001", "--full"},
		{"question", "list", "--responder", "alice"},
		{"question", "open-by-responder", " alice "},
	} {
		if output := runSharkTC011Failure(t, dbPath, args...); strings.TrimSpace(output) == "" {
			t.Fatalf("TC-407 CLI %s returned an empty rejection", strings.Join(args, " "))
		}
	}
	// Defect-class sweep: both public identity-bearing CLI reads must reject
	// malformed identity forms at their transport boundary, as their HTTP
	// counterparts do below. This prevents one public surface from treating an
	// invalid policy identity as a distinct, service-visible principal.
	for _, identity := range []string{string([]byte{0xff}), strings.Repeat("a", 257), "bearer token"} {
		for _, args := range [][]string{
			{"question", "open-by-responder", identity},
			{"question", "full", "Q001", "--actor", identity},
		} {
			if output := runSharkTC011Failure(t, dbPath, args...); strings.TrimSpace(output) == "" {
				t.Fatalf("TC-401/TC-405 malformed CLI identity %q returned an empty rejection", identity)
			}
		}
	}
}

// e39TC406StartServer starts the production HTTP composition root (real
// service graph, route registration, viewer route, and middleware) and
// returns its base URL.
func e39TC406StartServer(t *testing.T, sqlDB *sql.DB) string {
	t.Helper()
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("TC-406 listen: %v", err)
	}
	serverCtx, cancel := context.WithCancel(context.Background())
	ready := make(chan struct{})
	done := make(chan error, 1)
	projectRoot := projectRootTC011(t)
	go func() {
		done <- viewerserver.StartServer(serverCtx, viewerserver.Options{
			Listener: listener, DB: repository.NewDB(sqlDB), ProjectRoot: projectRoot, Ready: ready,
		})
	}()
	select {
	case <-ready:
	case err := <-done:
		t.Fatalf("TC-406 production server stopped before ready: %v", err)
	}
	t.Cleanup(func() {
		cancel()
		if err := <-done; err != nil {
			t.Errorf("TC-406 production server shutdown: %v", err)
		}
	})
	return "http://" + listener.Addr().String()
}

func e39TC406Get(t *testing.T, baseURL, path string, wantStatus int, want string) string {
	t.Helper()
	response, err := http.Get(baseURL + path) // #nosec G107 -- loopback test server
	if err != nil {
		t.Fatalf("GET %s: %v", path, err)
	}
	defer response.Body.Close()
	body, err := io.ReadAll(response.Body)
	if err != nil {
		t.Fatalf("read GET %s: %v", path, err)
	}
	payload := string(body)
	if (wantStatus == 0 && response.StatusCode < http.StatusBadRequest) || (wantStatus != 0 && response.StatusCode != wantStatus) || (want != "" && !strings.Contains(payload, want)) {
		t.Fatalf("GET %s = %d %s, want %d containing %q", path, response.StatusCode, payload, wantStatus, want)
	}
	return payload
}

func e39TC406HTTPCompactReads(t *testing.T, baseURL string) {
	t.Helper()
	// TC-406: static full route wins, generic get/list remain compact, and the
	// existing viewer surface stays a safe generic projection.
	for _, tc := range []struct{ path, want string }{
		{"/api/v1/questions/Q001", `"key":"Q001"`},
		{"/api/v1/questions", `"key":"Q001"`},
		{"/api/v1/viewer/history/Q001", `"entity_type":"question"`},
		{"/api/v1/questions/open-by-responder?responder=alice", `"key":"Q001"`},
	} {
		e39TC406AssertCompact(t, "TC-406 production HTTP "+tc.path, e39TC406Get(t, baseURL, tc.path, http.StatusOK, tc.want))
	}
	e39TC406Get(t, baseURL, "/api/v1/questions/open-by-responder?responder=%20alice%20", 0, "")
	for _, path := range []string{
		"/api/v1/questions/open-by-responder?responder=%FF",
		"/api/v1/questions/open-by-responder?responder=" + strings.Repeat("a", 257),
		"/api/v1/questions/open-by-responder?responder=bearer%20token",
		"/api/v1/questions/Q001/full?actor=%FF",
		"/api/v1/questions/Q001/full?actor=" + strings.Repeat("a", 257),
		"/api/v1/questions/Q001/full?actor=bearer%20token",
	} {
		e39TC406Get(t, baseURL, path, 0, "")
	}
}

func e39TC406HTTPFullAndForbidden(t *testing.T, baseURL string) {
	t.Helper()
	full := e39TC406Get(t, baseURL, "/api/v1/questions/Q001/full?actor=alice", http.StatusOK, `"responders"`)
	if strings.Contains(full, "context_data") || strings.Contains(full, e39TC406Sentinel) {
		t.Fatalf("TC-406 explicit full projection leaked raw context: %s", full)
	}

	// TC-407: forbidden base filters/switches and queue/activation routes stay
	// rejected by the actual public server, not merely absent from a local mux.
	for _, path := range []string{
		"/api/v1/questions?responder=alice",
		"/api/v1/questions/Q001/full?actor=alice&unexpected=value",
		"/api/v1/questions/Q001/queue",
		"/api/v1/e38/questions/Q001",
	} {
		e39TC406Get(t, baseURL, path, 0, "")
	}
}
