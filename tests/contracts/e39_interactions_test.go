// Package contracts exercises the public seams shared by E39 consumers.
package contracts

import (
	"bytes"
	"context"
	"crypto/sha256"
	"database/sql"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/jwwelbor/shark-task-manager/internal/api"
	"github.com/jwwelbor/shark-task-manager/internal/auth/maintainer"
	"github.com/jwwelbor/shark-task-manager/internal/db"
	"github.com/jwwelbor/shark-task-manager/internal/models"
	"github.com/jwwelbor/shark-task-manager/internal/repository"
	claimrepo "github.com/jwwelbor/shark-task-manager/internal/repository/claim"
	tagrepo "github.com/jwwelbor/shark-task-manager/internal/repository/tag"
	"github.com/jwwelbor/shark-task-manager/internal/services"
)

// TC-001 proves the complete, narrow I-01 v1 seam using the production
// service, typed repository, generic registry adapter, and SQLite. It contains
// only identity, type, persisted base record, and typed ContextData operations.
func TestTC001_I01QuestionEntityAndPlatformRegistration(t *testing.T) {
	sqlDB := e39InitDB(t, filepath.Join(t.TempDir(), "questions.db"), "")
	questionRepo := repository.NewQuestionRepository(repository.NewDB(sqlDB))
	e39TC001CreateAndParse(t, questionRepo)
	registry := e39TC001PersistedRecord(t, questionRepo)

	contextSvc, err := services.NewContextService(registry)
	if err != nil {
		t.Fatalf("NewContextService() error = %v", err)
	}
	e39TC001ContextRoundTrip(t, contextSvc)
	e39TC001ClearAndReject(t, contextSvc)
}

// TC-007 executes the complete finite REQ-F-003 association and lease matrix
// against a real Question row and SQLite.  Every rejected partition is paired
// with a storage count/snapshot so a future generic-surface registration cannot
// appear to work while partially mutating durable state.
// tc007Fixture is the shared SQLite-backed fixture for TC-007: one real
// Question row pair (q1, q2) plus the production services each subtest
// exercises. Subtests compute their own "before" snapshots at the point
// they run, so they don't depend on execution order among themselves.
type tc007Fixture struct {
	ctx          context.Context
	dbPath       string
	sqlDB        *sql.DB
	repoDB       *repository.DB
	questionRepo *repository.QuestionRepository
	historyRepo  *repository.EntityHistoryRepository
	registry     *services.EntityRegistry
	adapter      services.EntityRepository
	contextSvc   *services.ContextService
	q1, q2       *models.Question
}

func setupTC007Fixture(t *testing.T) *tc007Fixture {
	t.Helper()
	ctx := context.Background()
	dbPath := filepath.Join(t.TempDir(), "question-surfaces.db")
	sqlDB, err := db.InitDB(dbPath)
	if err != nil {
		t.Fatalf("InitDB() error = %v", err)
	}
	t.Cleanup(func() { _ = sqlDB.Close() })
	repoDB := repository.NewDB(sqlDB)
	questionRepo := repository.NewQuestionRepository(repoDB)
	historyRepo := repository.NewEntityHistoryRepository(repoDB)
	questionSvc, err := services.NewQuestionService(questionRepo)
	if err != nil {
		t.Fatalf("NewQuestionService() error = %v", err)
	}
	questionSvc.SetHistoryRepo(historyRepo)
	q1, err := questionSvc.CreateQuestion(ctx, services.CreateQuestionInput{Title: "Surface contract", Summary: "Verify generic services", Requester: "contract"})
	if err != nil {
		t.Fatalf("CreateQuestion(Q001) error = %v", err)
	}
	q2, err := questionSvc.CreateQuestion(ctx, services.CreateQuestionInput{Title: "Relationship target", Summary: "Existing endpoint", Requester: "contract"})
	if err != nil {
		t.Fatalf("CreateQuestion(Q002) error = %v", err)
	}

	registry := services.NewEntityRegistry()
	adapter := services.NewQuestionRepositoryAdapter(questionRepo)
	registry.Register(models.EntityTypeQuestion, adapter)
	if _, err := registry.GetRepository(models.EntityTypeQuestion); err != nil {
		t.Fatalf("registry.GetRepository(question) error = %v", err)
	}
	contextSvc, err := services.NewContextService(registry)
	if err != nil {
		t.Fatalf("NewContextService() error = %v", err)
	}
	return &tc007Fixture{
		ctx: ctx, dbPath: dbPath, sqlDB: sqlDB, repoDB: repoDB,
		questionRepo: questionRepo, historyRepo: historyRepo,
		registry: registry, adapter: adapter, contextSvc: contextSvc,
		q1: q1, q2: q2,
	}
}

// TC-007 executes the complete finite REQ-F-003 association and lease matrix
// against a real Question row and SQLite. Every rejected partition is paired
// with a storage count/snapshot so a future generic-surface registration cannot
// appear to work while partially mutating durable state. Each concern is its
// own subtest sharing the fixture above so a failure isolates to one surface.
func TestTC007_QuestionGenericAssociationsAndLeaseIsolation(t *testing.T) {
	f := setupTC007Fixture(t)

	t.Run("registry_lookup_of_unknown_type_is_read_only", func(t *testing.T) { tc007RegistryLookup(t, f) })
	t.Run("context_lifecycle_rejects_reserved_fields", func(t *testing.T) { tc007ContextLifecycle(t, f) })
	t.Run("notes_reject_empty_content_without_partial_write", func(t *testing.T) { tc007Notes(t, f) })
	t.Run("history_is_read_only_and_unknown_key_leaves_no_row", func(t *testing.T) { tc007History(t, f) })
	t.Run("documents_reject_missing_question_without_partial_link", func(t *testing.T) { tc007Documents(t, f) })
	t.Run("tags_reject_unregistered_names_without_partial_attach", func(t *testing.T) { tc007Tags(t, f) })
	t.Run("relationships_reject_missing_endpoints_before_insert", func(t *testing.T) { tc007Relationships(t, f) })
	t.Run("claim_lease_lifecycle_never_touches_question_state", func(t *testing.T) { tc007ClaimLeaseLifecycle(t, f) })
	t.Run("claim_expiry_reclaims_without_touching_question_state", func(t *testing.T) { tc007ClaimExpiry(t, f) })
}

func tc007RegistryLookup(t *testing.T, f *tc007Fixture) {
	questionsBefore := countTC007(t, f.sqlDB, "questions")
	if _, err := f.registry.GetRepository(models.EntityType("unknown")); err == nil {
		t.Fatal("registry.GetRepository(unknown) error = nil")
	}
	if got := countTC007(t, f.sqlDB, "questions"); got != questionsBefore {
		t.Fatalf("unknown registry lookup changed Question rows: got %d, want %d", got, questionsBefore)
	}
}

// tc007ContextLifecycle proves both the successful set/get/clear round trip
// and the rejected future fields leave the Question's durable context
// exactly where the caller expects, using only the existing typed lifecycle.
func tc007ContextLifecycle(t *testing.T, f *tc007Fixture) {
	ctx, contextSvc := f.ctx, f.contextSvc
	if err := contextSvc.SetContextField(ctx, models.EntityTypeQuestion, f.q1.Key, "current_step", "surface lifecycle"); err != nil {
		t.Fatalf("SetContextField(question) error = %v", err)
	}
	contextBeforeInvalid := questionStateTC007(t, f.sqlDB, f.q1.Key)
	if got, err := contextSvc.GetContext(ctx, models.EntityTypeQuestion, f.q1.Key); err != nil || !e39HasCurrentStep(got, "surface lifecycle") {
		t.Fatalf("GetContext(question) = %#v, %v, want typed current_step", got, err)
	}
	e39TC007ContextRejectsReserved(t, f, contextBeforeInvalid)
	if err := contextSvc.ClearContext(ctx, models.EntityTypeQuestion, f.q1.Key); err != nil {
		t.Fatalf("ClearContext(question) error = %v", err)
	}
	if got, err := contextSvc.GetContext(ctx, models.EntityTypeQuestion, f.q1.Key); err != nil || got != nil {
		t.Fatalf("GetContext(question) after ClearContext = %#v, %v, want nil", got, err)
	}
}

// tc007Notes proves a valid typed note persists exactly one association and
// empty content is rejected by the real note repository without another row.
func tc007Notes(t *testing.T, f *tc007Fixture) {
	ctx := f.ctx
	noteSvc, err := services.NewNoteService(repository.NewEntityNoteRepository(f.repoDB), f.registry)
	if err != nil {
		t.Fatalf("NewNoteService() error = %v", err)
	}
	if _, err := noteSvc.AddNote(ctx, models.EntityTypeQuestion, f.q1.Key, "question", "durable note", "contract"); err != nil {
		t.Fatalf("AddNote(question) error = %v", err)
	}
	if notes, err := noteSvc.ListNotes(ctx, models.EntityTypeQuestion, f.q1.Key, nil); err != nil || len(notes) != 1 {
		t.Fatalf("ListNotes(question) = %#v, %v, want one note", notes, err)
	}
	notesBefore := countTC007Where(t, f.sqlDB, "entity_notes", "entity_type = 'question' AND entity_id = ?", f.q1.ID)
	if _, err := noteSvc.AddNote(ctx, models.EntityTypeQuestion, f.q1.Key, "question", " ", "contract"); err == nil {
		t.Fatal("AddNote(empty content) error = nil")
	}
	if got := countTC007Where(t, f.sqlDB, "entity_notes", "entity_type = 'question' AND entity_id = ?", f.q1.ID); got != notesBefore {
		t.Fatalf("invalid note changed rows: got %d, want %d", got, notesBefore)
	}
}

// tc007History proves history is read-only: creation yields an auditable row
// and an unknown key cannot create one while resolving the generic adapter.
func tc007History(t *testing.T, f *tc007Fixture) {
	ctx := f.ctx
	historySvc := services.NewEntityHistoryService(f.historyRepo, f.registry)
	if history, err := historySvc.GetHistory(ctx, models.EntityTypeQuestion, f.q1.Key); err != nil || len(history) == 0 {
		t.Fatalf("GetHistory(question) = %#v, %v, want creation row", history, err)
	}
	historyBefore := countTC007Where(t, f.sqlDB, "entity_history", "entity_type = 'question' AND entity_id = ?", f.q1.ID)
	if _, err := historySvc.GetHistory(ctx, models.EntityTypeQuestion, "Q404"); err == nil {
		t.Fatal("GetHistory(Q404) error = nil")
	}
	if got := countTC007Where(t, f.sqlDB, "entity_history", "entity_type = 'question' AND entity_id = ?", f.q1.ID); got != historyBefore {
		t.Fatalf("unknown history lookup changed rows: got %d, want %d", got, historyBefore)
	}
}

// tc007Documents proves the production entity lookup supplies Question's
// type/ID to the generic link service, and a missing Question must not
// create either link.
func tc007Documents(t *testing.T, f *tc007Fixture) {
	docSvc := services.NewEntityDocumentService(repository.NewDocumentRepository(f.repoDB), repository.NewEntityDocumentRepository(f.repoDB), services.EntityLookupFnFromRepo(f.adapter), ".")
	e39TC007DocumentsLink(t, f, docSvc)
	e39TC007DocumentsUnlink(t, f, docSvc)
}

// tc007Tags exercises the production tag vocabulary and polymorphic
// association store.
func tc007Tags(t *testing.T, f *tc007Fixture) {
	ctx := f.ctx
	tags := tagrepo.NewTagRepository(f.repoDB)
	if _, err := tags.Create(ctx, "platform"); err != nil {
		t.Fatalf("create tag vocabulary: %v", err)
	}
	tagSvc := services.NewTagService(tagrepo.NewTagRepository(f.repoDB), tagrepo.NewEntityTagRepository(f.repoDB), maintainer.NewFileGate(t.TempDir(), nil, time.Minute), services.EmptyTagEnforcementConfig{})
	if err := tagSvc.AttachMany(ctx, models.EntityTypeQuestion, f.q1.ID, []string{"platform"}); err != nil {
		t.Fatalf("AttachMany(question) error = %v", err)
	}
	if names, err := tagSvc.ListTagsForEntity(ctx, models.EntityTypeQuestion, f.q1.ID); err != nil || len(names) != 1 || names[0] != "platform" {
		t.Fatalf("ListTagsForEntity(question) = %#v, %v", names, err)
	}
	tagsBefore := countTC007Where(t, f.sqlDB, "entity_tags", "entity_type = 'question' AND entity_id = ?", f.q1.ID)
	if err := tagSvc.AttachMany(ctx, models.EntityTypeQuestion, f.q1.ID, []string{"unregistered"}); err == nil {
		t.Fatal("AttachMany(unregistered) error = nil")
	}
	if got := countTC007Where(t, f.sqlDB, "entity_tags", "entity_type = 'question' AND entity_id = ?", f.q1.ID); got != tagsBefore {
		t.Fatalf("unregistered tag changed rows: got %d, want %d", got, tagsBefore)
	}
}

// tc007Relationships proves the generic relationship command resolves both
// endpoint keys before it reaches typed storage (a missing Question is
// rejected with no association), and that the repository's own structural
// invalid-endpoint partition is rejected before INSERT.
func tc007Relationships(t *testing.T, f *tc007Fixture) {
	ctx := f.ctx
	relsBeforeMissing := countTC007Where(t, f.sqlDB, "entity_relationships", "from_entity_type = 'question' AND from_entity_id = ?", f.q1.ID)
	_ = runSharkTC011Failure(t, f.dbPath, "link", f.q1.Key, "Q404", "--type=linked_to")
	if got := countTC007Where(t, f.sqlDB, "entity_relationships", "from_entity_type = 'question' AND from_entity_id = ?", f.q1.ID); got != relsBeforeMissing {
		t.Fatalf("missing relationship endpoint changed rows: got %d, want %d", got, relsBeforeMissing)
	}

	relRepo := repository.NewEntityRelationshipRepository(f.repoDB)
	if err := relRepo.Create(ctx, &models.EntityRelationship{FromEntityType: models.EntityTypeQuestion, FromEntityID: f.q1.ID, ToEntityType: models.EntityTypeQuestion, ToEntityID: f.q2.ID, RelationshipType: models.EntityRelLinkedTo}); err != nil {
		t.Fatalf("Create(question relationship) error = %v", err)
	}
	if rels, err := relRepo.GetOutgoing(ctx, models.EntityTypeQuestion, f.q1.ID, []models.EntityRelationshipType{models.EntityRelLinkedTo}); err != nil || len(rels) != 1 || rels[0].ToEntityID != f.q2.ID {
		t.Fatalf("GetOutgoing(question relationship) = %#v, %v, want Q002 linked_to", rels, err)
	}
	relsBefore := countTC007Where(t, f.sqlDB, "entity_relationships", "from_entity_type = 'question' AND from_entity_id = ?", f.q1.ID)
	if err := relRepo.Create(ctx, &models.EntityRelationship{FromEntityType: models.EntityTypeQuestion, FromEntityID: f.q1.ID, ToEntityType: models.EntityTypeQuestion, ToEntityID: 0, RelationshipType: models.EntityRelLinkedTo}); err == nil {
		t.Fatal("Create(relationship missing endpoint) error = nil")
	}
	if got := countTC007Where(t, f.sqlDB, "entity_relationships", "from_entity_type = 'question' AND from_entity_id = ?", f.q1.ID); got != relsBefore {
		t.Fatalf("invalid relationship changed rows: got %d, want %d", got, relsBefore)
	}
}

// tc007ClaimLeaseLifecycle proves claims and their heartbeat/release
// lifecycle are intentionally separate from Question state: non-empty
// typed context is set as a snapshot sentinel first, so this proves lease
// operations neither transition status nor erase/replace context data.
func tc007ClaimLeaseLifecycle(t *testing.T, f *tc007Fixture) {
	ctx := f.ctx
	if err := f.contextSvc.SetContextField(ctx, models.EntityTypeQuestion, f.q1.Key, "current_step", "lease isolation sentinel"); err != nil {
		t.Fatalf("SetContextField(lease sentinel) error = %v", err)
	}
	beforeLease := questionStateTC007(t, f.sqlDB, f.q1.Key)
	claimSvc := services.NewClaimService(claimrepo.NewRepository(f.repoDB), ptrTC007(time.Hour))
	claimed, err := claimSvc.Claim(ctx, services.ClaimInput{EntityType: "question", EntityKey: f.q1.Key, ClaimedBy: "contract", SessionID: "session-1"})
	if err != nil {
		t.Fatalf("Claim(question) error = %v", err)
	}
	if err := claimSvc.Heartbeat(ctx, "question", f.q1.Key, "wrong-session", nil, ""); err == nil {
		t.Fatal("Heartbeat(wrong session) error = nil")
	}
	if released, err := claimSvc.Release(ctx, "question", f.q1.Key, "wrong-session", "", false); err != nil || released {
		t.Fatalf("Release(wrong session) = %v, %v, want false, nil", released, err)
	}
	if err := claimSvc.Heartbeat(ctx, "question", f.q1.Key, claimed.SessionID, nil, ""); err != nil {
		t.Fatalf("Heartbeat(question) error = %v", err)
	}
	if released, err := claimSvc.Release(ctx, "question", f.q1.Key, claimed.SessionID, "released", false); err != nil || !released {
		t.Fatalf("Release(question) = %v, %v, want true, nil", released, err)
	}
	if afterLease := questionStateTC007(t, f.sqlDB, f.q1.Key); afterLease != beforeLease {
		t.Fatalf("claim lifecycle changed Question status/context: before=%q after=%q", beforeLease, afterLease)
	}
}

// tc007ClaimExpiry proves expiry is a real delete from the generic lease
// store, not a read-only IsExpired calculation: it makes the persisted
// heartbeat stale, reclaims it, and proves the Question base state is still
// byte-identical to the snapshot taken before the claim.
func tc007ClaimExpiry(t *testing.T, f *tc007Fixture) {
	ctx := f.ctx
	beforeLease := questionStateTC007(t, f.sqlDB, f.q1.Key)
	claimSvc := services.NewClaimService(claimrepo.NewRepository(f.repoDB), ptrTC007(time.Hour))
	expired, err := claimSvc.Claim(ctx, services.ClaimInput{EntityType: "question", EntityKey: f.q1.Key, ClaimedBy: "contract", SessionID: "session-expired"})
	if err != nil {
		t.Fatalf("Claim(question for expiry) error = %v", err)
	}
	if _, err := f.sqlDB.ExecContext(ctx, "UPDATE entity_claims SET last_heartbeat = ? WHERE id = ?", time.Now().UTC().Add(-2*time.Hour), expired.ID); err != nil {
		t.Fatalf("make Question claim expired: %v", err)
	}
	if reclaimed, err := claimSvc.ReclaimExpired(ctx); err != nil || reclaimed != 1 {
		t.Fatalf("ReclaimExpired(question) = %d, %v, want 1, nil", reclaimed, err)
	}
	if claim, err := claimSvc.Get(ctx, "question", f.q1.Key); err != nil || claim != nil {
		t.Fatalf("Get(question) after expiry = %#v, %v, want nil", claim, err)
	}
	if afterExpiry := questionStateTC007(t, f.sqlDB, f.q1.Key); afterExpiry != beforeLease {
		t.Fatalf("claim expiry changed Question status/context: before=%q after=%q", beforeLease, afterExpiry)
	}
}

// TC-008 exercises the actual Cobra registrations and HTTP route patterns for
// Question. Unit tests intentionally mock the service seam; this contract does
// not. It would fail if a Question-specific command worked while a generic
// dispatcher failed to classify Q001, or if a handler method existed but was
// omitted from the registered mux.
func TestTC008_QuestionRegistrationTransportMatrix(t *testing.T) {
	dbPath := filepath.Join(t.TempDir(), "question-transport.db")
	run := e39TC008Runner(t, dbPath)

	// Direct Question commands and their generic counterparts intentionally
	// alternate. Each row proves registration plus the real caller path.
	e39TC008Expect(t, run, e39TC008CreateRows)
	e39TC008RegisteredReads(t, run)
	e39TC008Expect(t, run, e39TC008MutationRows)

	// The HTTP half uses real service/repository dependencies and every public
	// method-qualified route. This catches an omitted route registration rather
	// than merely testing handler methods directly.
	e39TC008HTTPMatrix(t, dbPath)

	e39TC008Expect(t, run, e39TC008DeleteRows)
}

func buildSharkTC008(t *testing.T) string {
	t.Helper()
	binary := filepath.Join(t.TempDir(), "shark")
	command := exec.Command("go", "build", "-buildvcs=false", "-o", binary, "./cmd/shark")
	command.Dir = projectRootTC011(t)
	if output, err := command.CombinedOutput(); err != nil {
		t.Fatalf("build shark test binary: %v\n%s", err, output)
	}
	return binary
}

func countTC007(t *testing.T, sqlDB *sql.DB, table string) int {
	t.Helper()
	return countTC007Where(t, sqlDB, table, "1 = 1")
}

func countTC007Where(t *testing.T, sqlDB *sql.DB, table, predicate string, args ...any) int {
	t.Helper()
	var count int
	if err := sqlDB.QueryRow(fmt.Sprintf("SELECT COUNT(*) FROM %s WHERE %s", table, predicate), args...).Scan(&count); err != nil {
		t.Fatalf("count %s: %v", table, err)
	}
	return count
}

func questionStateTC007(t *testing.T, sqlDB *sql.DB, key string) string {
	t.Helper()
	var status, contextData string
	if err := sqlDB.QueryRow("SELECT status, COALESCE(context_data, '') FROM questions WHERE key = ?", key).Scan(&status, &contextData); err != nil {
		t.Fatalf("snapshot Question %s: %v", key, err)
	}
	return status + "\x00" + contextData
}

func ptrTC007(value time.Duration) *time.Duration { return &value }

// TC-013 exercises the F01 runtime-evidence procedure through the production
// CLI, HTTP handler, service, registry, adapter, and SQLite database. It
// deliberately captures only metadata-bearing output: the sentinel stored in
// ContextData must never appear in any returned transport payload.
func TestTC013_QuestionRuntimeEvidenceAndI01Closure(t *testing.T) {
	dbPath := filepath.Join(t.TempDir(), "question-runtime.db")
	sqlDB, questionSvc := e39TC013Setup(t, dbPath)
	e39TC013MetadataOnly(t, dbPath, sqlDB)
	e39TC013QuestionAPI(t, questionSvc)

	// This is intentionally a real generic CLI call. A direct relationship
	// repository call would bypass the closed type mapper that F01 must register.
	runSharkTC013(t, dbPath, "--json", "link", "Q001", "Q002", "--type=linked_to")

	nextOutput := runSharkTC013(t, dbPath, "next", "Q001")
	if !strings.Contains(nextOutput, `"action": "pause"`) || strings.Contains(nextOutput, e39TC013Sentinel) {
		t.Fatalf("shark next Q001 output = %s, want redacted pause envelope", nextOutput)
	}

	e39TC013PreDeleteCounts(t, sqlDB)
	e39TC013DeleteCascade(t, dbPath, sqlDB)
}

// TC-002 drives the I-02 producer through the real keyed-next CLI boundary.
// It proves that the workflow bundle, Question service, existing lease, and
// complete NextResponse envelope select exactly the first pending responder.
func TestTC002_I02SerialQuestionKeyedDispatch(t *testing.T) {
	dbPath := filepath.Join(t.TempDir(), "i02-keyed-dispatch.db")
	runSharkTC013(t, dbPath, "--json", "question", "create", "I-02 dispatch question", "--summary", "Question summary", "--requester", "release-owner")
	runSharkTC013(t, dbPath, "--json", "question", "configure-workflow", "Q001", "--resolution-owner", "release-owner", "--responder", "alice", "--responder", "bob", "--responder", "carol")

	e39TC002AssertFirstPending(t, dbPath, "alice", "open")

	// A lease makes the keyed path pause rather than dispatch a competing
	// responder. Recording the bounded response alone still cannot expose bob;
	// only the parent-loop release makes the next serial dispatch available.
	runSharkTC013(t, dbPath, "--json", "claim", "Q001", "--by", "alice", "--session", "alice-session")
	e39TC002AssertPause(t, dbPath, "while claimed", "pause", "")
	runSharkTC013(t, dbPath, "--json", "question", "respond", "Q001", "--session", "alice-session", "--responder", "alice", "--summary", "approved", "--evidence-pointer", "docs/plan/E39-question-and-decision-workflow-management/E39-F02-serial-question-workflow-and-resolution-provenance/spec.md")
	e39TC002AssertPause(t, dbPath, "after response before release", "redacted pause", "approved")
	runSharkTC013(t, dbPath, "--json", "release", "Q001", "--session", "alice-session", "--outcome", "pass")
	e39TC002AssertFirstPending(t, dbPath, "bob", "answering")
}

// TC-003 proves that the three public I-03 producer boundaries expose the
// same compact handoff over the real SQLite-backed I-01/I-02 composition. It
// deliberately executes the Cobra binary instead of substituting the blocker
// or command dispatch seams: drift at one boundary is the contract risk.
func TestTC003_I03QuestionBlockingGatePublicContract(t *testing.T) {
	dbPath := filepath.Join(t.TempDir(), "i03-public-contract.db")
	env := &e39TC003Env{t: t, dbPath: dbPath, sqlDB: e39TC003Seed(t, dbPath)}
	e39TC003NextAndCascade(env)
	e39TC003AllParked(env)
	e39TC003DirectRuns(env)
	e39TC003CascadeRuns(env)
	e39TC003BlockedAdvance(env)
	e39TC003LifecycleAndClosure(env)
}

// TC-004 proves X-06 producer v1 through the public Question boundary. It
// composes the I-01 record, I-02 serial lifecycle, I-03 direct blocker, the
// F04 focused reads, and the explicit full read without creating an E38 queue,
// copied mutable state, or authority over the linked Feature.
func TestTC004_X06ProducerPublicQuestionHandoffIsReadOnly(t *testing.T) {
	dbPath := filepath.Join(t.TempDir(), "x06-producer.db")
	sqlDB := e39TC004Seed(t, dbPath)
	before := databaseSnapshotTC011(t, sqlDB)
	e39TC004CLIReads(t, dbPath)
	mux := e39TC004HTTPReads(t, sqlDB)
	e39TC004ForbiddenProbes(t, dbPath, mux)
	if after := databaseSnapshotTC011(t, sqlDB); after != before {
		t.Fatal("TC-004/TC-408 public producer reads or rejected probes mutated durable state")
	}
}

// TC-406/TC-407/TC-408 drive the public CLI and the complete production HTTP
// server over one temporary SQLite database.  The focused-route unit tests use
// mocked services and TC-004 mounts only the Question handler; this contract
// protects the wiring and baseline compact-read boundaries that are otherwise
// easy to bypass while adding a new explicit full-read route.
func TestTC406TC407TC408_PublicQuestionReadsStayCompactAndReadOnly(t *testing.T) {
	dbPath := filepath.Join(t.TempDir(), "f04-public-read-only.db")

	// Seed through the public lifecycle so the CLI, generic search, focused
	// reads, and the production HTTP server observe the same persisted state.
	runSharkTC013(t, dbPath, "--json", "question", "create", "F04 boundary", "--summary", "Safe summary", "--requester", "owner", "--blocking")
	runSharkTC013(t, dbPath, "--json", "question", "configure-workflow", "Q001", "--resolution-owner", "owner", "--responder", "alice")

	sqlDB := e39InitDB(t, dbPath, "TC-408 ")
	e39TC406SeedContext(t, sqlDB)

	before := databaseSnapshotTC011(t, sqlDB)
	e39TC406CLICompactReads(t, dbPath)
	e39TC406CLIRejections(t, dbPath)

	baseURL := e39TC406StartServer(t, sqlDB)
	e39TC406HTTPCompactReads(t, baseURL)
	e39TC406HTTPFullAndForbidden(t, baseURL)
	if after := databaseSnapshotTC011(t, sqlDB); after != before {
		t.Fatal("TC-408 CLI/production HTTP reads or rejected probes mutated durable state")
	}
}

// TC-308 drives the public Cobra runner over a real hierarchy instead of
// substituting the runner's child callback.  It pins the dispatch outcome
// matrix that the helper-level tests cannot observe: a blocked first child is
// parked while its independent sibling runs, in both normal and dry-run mode.
// The temporary feature workflow makes the sibling an agent-free
// advance-to-terminal action, so the normal command remains hermetic while
// still traversing the actual cascade and lease boundaries.
func TestTC308_PublicRunCascadeFallsThroughBlockedChildInNormalAndDryRun(t *testing.T) {
	for _, dryRun := range []bool{false, true} {
		t.Run(map[bool]string{false: "normal", true: "dry_run"}[dryRun], func(t *testing.T) { e39TC308Case(t, dryRun) })
	}
}

func publicRunCascadeFixtureTC308(t *testing.T) (string, *sql.DB, string) {
	t.Helper()
	tmp := t.TempDir()
	e39TC308InitGit(t, tmp)
	dbPath := filepath.Join(tmp, "tc308-cascade.db")
	sqlDB := e39TC308SeedDB(t, dbPath)
	e39TC308WriteWorkflow(t, tmp)
	return dbPath, sqlDB, tmp
}

// runSharkTC308 builds the Cobra binary once per isolated fixture, then runs
// it with the fixture as its working directory.  That matters for this public
// test: WorkflowService intentionally discovers its project root from cwd,
// so a --config flag alone would not exercise the same workflow route used by
// the runner.
func runSharkTC308(t *testing.T, projectRoot, dbPath string, args ...string) string {
	t.Helper()
	binaryPath := filepath.Join(projectRoot, "shark")
	build := exec.Command("go", "build", "-buildvcs=false", "-o", binaryPath, "./cmd/shark")
	build.Dir = projectRootTC011(t)
	if output, err := build.CombinedOutput(); err != nil {
		t.Fatalf("TC-308 build shark: %v\n%s", err, output)
	}
	command := exec.Command(binaryPath, append([]string{"--db", dbPath}, args...)...)
	command.Dir = projectRoot
	return runSharkCaptureSeparate(t, command, "TC-308 shark", args)
}

// runSharkCaptureSeparate runs cmd with stdout/stderr captured separately
// (not combined): `shark run` now writes its liveness stream to stderr
// unconditionally in both --json and plain mode (E40-F04 D2/D6), so a
// combined stream would corrupt the pure JSON this helper's callers decode
// from stdout. Both streams are still surfaced on failure for debugging.
func runSharkCaptureSeparate(t *testing.T, cmd *exec.Cmd, failLabel string, args []string) string {
	t.Helper()
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		t.Fatalf("%s %s failed: %v\nstdout:\n%s\nstderr:\n%s", failLabel, strings.Join(args, " "), err, stdout.String(), stderr.String())
	}
	return stdout.String()
}

// TC-312 protects F03's deliberately narrow producer boundary. The source
// scan is limited to code owned by this feature so it neither precludes F04's
// future read surfaces nor turns later E38 work into an F03 failure.
func TestTC312_F03ForbiddenV1StructuralAndBlackBoxGuard(t *testing.T) {
	blockerSource := e39TC312ScanSources(t, projectRootTC011(t))
	e39TC312BlockerChecks(t, blockerSource)

	dbPath := filepath.Join(t.TempDir(), "f03-forbidden.db")
	sqlDB := e39TC312Seed(t, dbPath)
	e39TC312CLIRejections(t, dbPath, sqlDB)
	e39TC312IndirectProbe(t, dbPath, sqlDB)
	e39TC312HTTPRejections(t, sqlDB)
}

// TC-309 is intentionally a black-box matrix. The command must not merely
// construct the typed error at a helper seam: every supported key route must
// stop before its distinct transition service can write durable state.
func TestTC309_F03BlockedAdvanceMatrixIsAtomic(t *testing.T) {
	dbPath := filepath.Join(t.TempDir(), "f03-blocked-advance-matrix.db")
	sqlDB := e39TC309Seed(t, dbPath)
	for _, key := range []string{"E01", "E01-F01", "T-E01-F01-001", "B001", "CC-001", "TD-001"} {
		t.Run(key, func(t *testing.T) { e39TC309BlockedAdvance(t, dbPath, sqlDB, key) })
	}
}

// TC-102 / TC-110: generic context commands remain available to Questions,
// but cannot erase the I-02 value which those commands neither own nor expose.
// This calls the production Cobra entrypoint over SQLite rather than a service
// helper so it catches a lossy generic DTO in the supported user surface.
func TestTC102_I02GenericContextWritesPreserveQuestionOwnedState(t *testing.T) {
	dbPath := filepath.Join(t.TempDir(), "i02-context-preservation.db")
	e39TC102GenericSetKeepsRouting(t, dbPath)

	sqlDB := e39InitDB(t, dbPath, "TC-102 ")
	e39TC102ClearRejected(t, dbPath, sqlDB, "Q001", "configured")

	e39TC102CreateTerminalQuestion(t, dbPath)
	e39TC102TerminalContextPreserved(t, sqlDB)
	e39TC102ClearRejected(t, dbPath, sqlDB, "Q002", "terminal")
}

// TC-110 keeps F02's compact base commands closed. F04 owns explicitly named
// focused reads, but it must not retrofit a full switch or responder filter
// onto F02's existing get/list transports.
func TestTC110_F02ForbiddenV1StructuralAndBlackBoxGuard(t *testing.T) {
	dbPath := filepath.Join(t.TempDir(), "forbidden.db")
	runSharkTC013(t, dbPath, "question", "create", "F01 boundary question", "--summary", "guard", "--requester", "contract")
	sqlDB, err := db.InitDB(dbPath)
	if err != nil {
		t.Fatalf("InitDB() error = %v", err)
	}
	t.Cleanup(func() { _ = sqlDB.Close() })

	for _, args := range [][]string{{"question", "get", "Q001", "--full"}, {"question", "list", "--responder", "alice"}} {
		before := databaseSnapshotTC011(t, sqlDB)
		output := runSharkTC011Failure(t, dbPath, args...)
		if !strings.Contains(strings.ToLower(output), "unknown flag") {
			t.Errorf("f02-forbidden-v1 shark %s output = %q, want unknown-flag error", strings.Join(args, " "), output)
		}
		if after := databaseSnapshotTC011(t, sqlDB); after != before {
			t.Errorf("f02-forbidden-v1 shark %s mutated the database", strings.Join(args, " "))
		}
	}

	mux := http.NewServeMux()
	questionRepo := repository.NewQuestionRepository(repository.NewDB(sqlDB))
	questionSvc, err := services.NewQuestionService(questionRepo)
	if err != nil {
		t.Fatalf("NewQuestionService() error = %v", err)
	}
	api.NewQuestionHandler(questionSvc).RegisterRoutes(mux)
	for _, operation := range []struct{ method, path string }{{http.MethodGet, "/api/v1/questions?responder=alice"}} {
		before := databaseSnapshotTC011(t, sqlDB)
		response := httptest.NewRecorder()
		mux.ServeHTTP(response, httptest.NewRequest(operation.method, operation.path, nil))
		if response.Code < http.StatusBadRequest {
			t.Errorf("f02-forbidden-v1 %s %s status = %d, want current route rejection", operation.method, operation.path, response.Code)
		}
		if after := databaseSnapshotTC011(t, sqlDB); after != before {
			t.Errorf("f02-forbidden-v1 %s %s mutated the database", operation.method, operation.path)
		}
	}
}

// TC-012 records the versioned pre-F01 registration inventory. Each row uses
// the production generic callers over a SQLite-backed, fully registered
// fixture. This prevents a new type registration from silently displacing an
// established type on any polymorphic surface.
func TestTC012_RegistrationBaselineV1(t *testing.T) {
	env := e39TC012NewEnv(t)
	for _, row := range e39TC012Baseline {
		t.Run(row.name, func(t *testing.T) { env.runRow(t, row) })
	}
}

func projectRootTC011(t *testing.T) string {
	t.Helper()
	_, sourceFile, _, ok := runtime.Caller(0)
	if !ok {
		t.Fatal("runtime.Caller() failed")
	}
	return filepath.Clean(filepath.Join(filepath.Dir(sourceFile), "..", ".."))
}

func runSharkTC011Failure(t *testing.T, dbPath string, args ...string) string {
	t.Helper()
	command := exec.Command("go", append([]string{"run", "-buildvcs=false", "./cmd/shark", "--db", dbPath}, args...)...)
	command.Dir = projectRootTC011(t)
	output, err := command.CombinedOutput()
	if err == nil {
		t.Fatalf("shark %s succeeded, want rejection\n%s", strings.Join(args, " "), output)
	}
	return string(output)
}

func databaseSnapshotTC011(t *testing.T, sqlDB *sql.DB) string {
	t.Helper()
	var snapshot strings.Builder
	for _, table := range e39SnapshotTables(t, sqlDB) {
		e39SnapshotTable(t, sqlDB, table, &snapshot)
	}
	sum := sha256.Sum256([]byte(snapshot.String()))
	return fmt.Sprintf("%x", sum)
}

func registrationBaselineFixtureTC012(t *testing.T) (string, *sql.DB, *services.EntityRegistry) {
	t.Helper()
	dbPath := filepath.Join(t.TempDir(), "baseline.db")
	sqlDB, err := db.InitDB(dbPath)
	if err != nil {
		t.Fatalf("InitDB() error = %v", err)
	}
	t.Cleanup(func() { _ = sqlDB.Close() })
	repoDB := repository.NewDB(sqlDB)
	seedRegistrationBaselineTC012(t, repoDB)

	// These are the actual production adapters, not a copied supported-type
	// switch. TC-012 fails if any pre-F01 type stops resolving through generic
	// registry wiring while Question is added beside it.
	registry := services.NewEntityRegistry()
	registry.Register(models.EntityTypeEpic, services.NewEpicRepositoryAdapter(repository.NewEpicRepository(repoDB)))
	registry.Register(models.EntityTypeFeature, services.NewFeatureRepositoryAdapter(repository.NewFeatureRepository(repoDB)))
	registry.Register(models.EntityTypeTask, services.NewTaskRepositoryAdapter(repository.NewTaskRepository(repoDB)))
	registry.Register(models.EntityTypeBug, services.NewBugRepositoryAdapter(repository.NewBugRepository(repoDB)))
	registry.Register(models.EntityTypeChange, services.NewChangeCardRepositoryAdapter(repository.NewChangeCardRepository(repoDB)))
	registry.Register(models.EntityTypeTechDebt, services.NewTechDebtRepositoryAdapter(repository.NewTechDebtRepository(repoDB)))
	registry.Register(models.EntityTypeSprint, services.NewSprintRepositoryAdapter(repository.NewSprintRepository(repoDB)))
	registry.Register(models.EntityTypeIdea, services.NewIdeaRepositoryAdapter(repository.NewIdeaRepository(repoDB)))
	return dbPath, sqlDB, registry
}

func seedRegistrationBaselineTC012(t *testing.T, repoDB *repository.DB) {
	t.Helper()
	ctx := context.Background()
	epic := &models.Epic{BaseEntity: models.BaseEntity{Key: "E01", Title: "Registration baseline epic"}, Status: models.EpicStatusDraft, Priority: models.PriorityMedium}
	if err := repository.NewEpicRepository(repoDB).Create(ctx, epic); err != nil {
		t.Fatalf("seed baseline epic: %v", err)
	}
	feature := &models.Feature{BaseEntity: models.BaseEntity{Key: "E01-F01", Title: "Registration baseline feature"}, EpicID: epic.ID, Status: models.FeatureStatusDraft}
	if err := repository.NewFeatureRepository(repoDB).Create(ctx, feature); err != nil {
		t.Fatalf("seed baseline feature: %v", err)
	}
	task := &models.Task{BaseEntity: models.BaseEntity{Key: "T-E01-F01-001", Title: "Registration baseline task"}, FeatureID: feature.ID, Status: "development", Priority: 5}
	if err := repository.NewTaskRepository(repoDB).Create(ctx, task); err != nil {
		t.Fatalf("seed baseline task: %v", err)
	}
	bug := &models.Bug{BaseEntity: models.BaseEntity{Key: "B001", Title: "Registration baseline bug"}, Status: "reported", Severity: models.BugSeverityMedium}
	if err := repository.NewBugRepository(repoDB).Create(ctx, bug); err != nil {
		t.Fatalf("seed baseline bug: %v", err)
	}
	change := &models.ChangeCard{BaseEntity: models.BaseEntity{Key: "CC-001", Title: "Registration baseline change"}, Status: "proposed", Priority: 5}
	if err := repository.NewChangeCardRepository(repoDB).Create(ctx, change); err != nil {
		t.Fatalf("seed baseline change: %v", err)
	}
	techDebt := &models.TechDebt{BaseEntity: models.BaseEntity{Key: "TD-001", Title: "Registration baseline debt"}, Status: "identified", Category: models.TechDebtCategoryCodeQuality, Severity: models.TechDebtSeverityMedium}
	if err := repository.NewTechDebtRepository(repoDB).Create(ctx, techDebt); err != nil {
		t.Fatalf("seed baseline tech debt: %v", err)
	}
	start := time.Date(2026, time.January, 1, 0, 0, 0, 0, time.UTC)
	sprint := &models.Sprint{Key: "S001", Name: "Registration baseline sprint", StartDate: start, EndDate: start.AddDate(0, 0, 14), Status: "planning"}
	if err := repository.NewSprintRepository(repoDB).Create(ctx, sprint); err != nil {
		t.Fatalf("seed baseline sprint: %v", err)
	}
	idea := &models.Idea{Key: "I-2026-01-01-01", Title: "Registration baseline idea", CreatedDate: start, Status: models.IdeaStatusNew}
	if err := repository.NewIdeaRepository(repoDB).Create(ctx, idea); err != nil {
		t.Fatalf("seed baseline idea: %v", err)
	}
}

func runSharkTC012(dbPath string, args ...string) (string, error) {
	_, sourceFile, _, ok := runtime.Caller(0)
	if !ok {
		return "", fmt.Errorf("runtime.Caller failed")
	}
	command := exec.Command("go", append([]string{"run", "-buildvcs=false", "./cmd/shark", "--db", dbPath}, args...)...)
	command.Dir = filepath.Clean(filepath.Join(filepath.Dir(sourceFile), "..", ".."))
	output, err := command.CombinedOutput()
	return string(output), err
}

func runSharkTC013(t *testing.T, dbPath string, args ...string) string {
	t.Helper()
	_, sourceFile, _, ok := runtime.Caller(0)
	if !ok {
		t.Fatal("runtime.Caller() failed")
	}
	projectRoot := filepath.Clean(filepath.Join(filepath.Dir(sourceFile), "..", ".."))
	commandArgs := append([]string{"run", "-buildvcs=false", "./cmd/shark", "--db", dbPath}, args...)
	command := exec.Command("go", commandArgs...)
	command.Dir = projectRoot
	return runSharkCaptureSeparate(t, command, "shark", args)
}
