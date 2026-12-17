package contracts

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/jwwelbor/shark-task-manager/internal/api"
	"github.com/jwwelbor/shark-task-manager/internal/db"
	"github.com/jwwelbor/shark-task-manager/internal/models"
	"github.com/jwwelbor/shark-task-manager/internal/repository"
	"github.com/jwwelbor/shark-task-manager/internal/services"
)

// ---- TC-308 ----

func e39TC308Case(t *testing.T, dryRun bool) {
	t.Helper()
	dbPath, sqlDB, projectRoot := publicRunCascadeFixtureTC308(t)
	defer sqlDB.Close()
	actionOutput := runSharkTC308(t, projectRoot, dbPath, "--json", "admin", "workflow", "show-action", "E02-F02", "research")
	if !strings.Contains(actionOutput, `"action": "advance_status"`) {
		t.Fatalf("TC-308 custom sibling action = %s, want advance_status", actionOutput)
	}

	args := []string{"--json", "run", "E02"}
	if dryRun {
		args = append(args, "--dry-run")
	}
	e39TC308AssertRun(t, runSharkTC308(t, projectRoot, dbPath, args...))
	e39TC308AssertStatuses(t, sqlDB, dryRun)
}

func e39TC308AssertRun(t *testing.T, output string) {
	t.Helper()
	var result struct {
		EntityKey     string                  `json:"entity_key"`
		Outcome       string                  `json:"outcome"`
		QuestionBlock *services.QuestionBlock `json:"question_block"`
		Stages        []struct {
			Status string `json:"status"`
			Action string `json:"action"`
		} `json:"stages"`
	}
	if err := json.Unmarshal([]byte(output), &result); err != nil {
		t.Fatalf("TC-308 decode public cascade run: %v\n%s", err, output)
	}
	if result.EntityKey != "E02" || result.Outcome != "paused" || result.QuestionBlock != nil {
		t.Fatalf("TC-308 public cascade run = %#v question_block=%+v, want sibling-driven parent pause without the parked-child handoff\n%s", result, result.QuestionBlock, output)
	}
	if len(result.Stages) == 0 || result.Stages[0].Status != "research" || result.Stages[0].Action != "advance_status" {
		t.Fatalf("TC-308 cascade stages = %#v, want the unblocked research sibling to run after the blocked child", result.Stages)
	}
}

func e39TC308AssertStatuses(t *testing.T, sqlDB *sql.DB, dryRun bool) {
	t.Helper()
	var blockedStatus, siblingStatus string
	if err := sqlDB.QueryRow("SELECT status FROM features WHERE key = 'E02-F01'").Scan(&blockedStatus); err != nil {
		t.Fatalf("TC-308 read blocked child status: %v", err)
	}
	if err := sqlDB.QueryRow("SELECT status FROM features WHERE key = 'E02-F02'").Scan(&siblingStatus); err != nil {
		t.Fatalf("TC-308 read sibling status: %v", err)
	}
	if blockedStatus != "draft" {
		t.Fatalf("TC-308 blocked child status = %q, want draft", blockedStatus)
	}
	if dryRun {
		if siblingStatus != "research" {
			t.Fatalf("TC-308 dry-run sibling status = %q, want research", siblingStatus)
		}
	} else if siblingStatus != "completed" {
		t.Fatalf("TC-308 normal sibling status = %q, want completed", siblingStatus)
	}
}

// e39TC308InitGit keeps the fixture representative of a shark project (the
// epic base_commit stamp resolves HEAD from a real git repository).
func e39TC308InitGit(t *testing.T, tmp string) {
	t.Helper()
	gitRun := func(args ...string) {
		t.Helper()
		cmd := exec.Command("git", args...)
		cmd.Dir = tmp
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("TC-308 git %v: %v\n%s", args, err, out)
		}
	}
	gitRun("init", "-q")
	gitRun("config", "user.email", "test@example.com")
	gitRun("config", "user.name", "Test")
	if err := os.WriteFile(filepath.Join(tmp, "seed.txt"), []byte("seed"), 0o644); err != nil {
		t.Fatalf("TC-308 write git seed file: %v", err)
	}
	gitRun("add", "seed.txt")
	gitRun("commit", "-q", "-m", "seed")
}

func e39TC308SeedDB(t *testing.T, dbPath string) *sql.DB {
	t.Helper()
	ctx := context.Background()
	sqlDB, err := db.InitDB(dbPath)
	if err != nil {
		t.Fatalf("TC-308 InitDB: %v", err)
	}
	repoDB := repository.NewDB(sqlDB)
	epic := &models.Epic{BaseEntity: models.BaseEntity{Key: "E02", Title: "TC-308 cascade root"}, Status: models.EpicStatusActive, Priority: models.PriorityMedium}
	e39Must(t, "TC-308 seed epic", repository.NewEpicRepository(repoDB).Create(ctx, epic))
	blocked := &models.Feature{BaseEntity: models.BaseEntity{Key: "E02-F01", Title: "TC-308 blocked child"}, EpicID: epic.ID, Status: models.FeatureStatusDraft}
	sibling := &models.Feature{BaseEntity: models.BaseEntity{Key: "E02-F02", Title: "TC-308 runnable sibling"}, EpicID: epic.ID, Status: models.FeatureStatus("research")}
	featureRepo := repository.NewFeatureRepository(repoDB)
	e39Must(t, "TC-308 seed blocked child", featureRepo.Create(ctx, blocked))
	e39Must(t, "TC-308 seed sibling", featureRepo.Create(ctx, sibling))
	questionSvc, err := services.NewQuestionService(repository.NewQuestionRepository(repoDB))
	if err != nil {
		t.Fatalf("TC-308 NewQuestionService: %v", err)
	}
	question, err := questionSvc.CreateQuestion(ctx, services.CreateQuestionInput{Title: "TC-308 gate", Summary: "Keep the first child parked", Requester: "release-owner", Blocking: true})
	if err != nil {
		t.Fatalf("TC-308 create Question: %v", err)
	}
	if _, err := questionSvc.ConfigureWorkflow(ctx, services.ConfigureWorkflowInput{Key: question.Key, ResolutionOwner: "release-owner", Responders: []string{"alice"}}); err != nil {
		t.Fatalf("TC-308 configure Question: %v", err)
	}
	e39Must(t, "TC-308 link Question block", repository.NewEntityRelationshipRepository(repoDB).Create(ctx, &models.EntityRelationship{
		FromEntityType: models.EntityTypeQuestion, FromEntityID: question.ID,
		ToEntityType: models.EntityTypeFeature, ToEntityID: blocked.ID,
		RelationshipType: models.EntityRelQuestionBlocks,
	}))
	return sqlDB
}

const e39TC308FeatureWorkflow = `version: "1.0"
start: research
steps:
  research:
    phase: development
    action: advance_status
    outcomes:
      pass: completed
  completed:
    phase: done
    action: archive
    terminal: true
`

const e39TC308EpicWorkflow = `version: "1.0"
start: active
steps:
  active:
    phase: execution
    action: cascade
    outcomes:
      pass: completed
  completed:
    phase: done
    action: archive
    terminal: true
`

func e39TC308WriteWorkflow(t *testing.T, tmp string) {
	t.Helper()
	workflowDir := filepath.Join(tmp, "workflow")
	if err := os.MkdirAll(workflowDir, 0o755); err != nil {
		t.Fatalf("TC-308 create workflow directory: %v", err)
	}
	if err := os.WriteFile(filepath.Join(workflowDir, "feature.yaml"), []byte(e39TC308FeatureWorkflow), 0o644); err != nil {
		t.Fatalf("TC-308 write feature workflow: %v", err)
	}
	if err := os.WriteFile(filepath.Join(workflowDir, "epic.yaml"), []byte(e39TC308EpicWorkflow), 0o644); err != nil {
		t.Fatalf("TC-308 write epic workflow: %v", err)
	}
	configPath := filepath.Join(tmp, ".sharkconfig.json")
	if err := os.WriteFile(configPath, []byte(fmt.Sprintf(`{"workflow_config":%q}`, workflowDir)), 0o644); err != nil {
		t.Fatalf("TC-308 write config: %v", err)
	}
}

// ---- TC-312 ----

// e39TC312ScanSources reads the F03-owned sources, rejecting the forbidden
// fragments, and returns the QuestionBlocker source for the structural checks.
func e39TC312ScanSources(t *testing.T, projectRoot string) string {
	t.Helper()
	var blockerSource string
	for _, path := range []string{
		filepath.Join(projectRoot, "internal", "services", "question_blocker.go"),
		filepath.Join(projectRoot, "internal", "cli", "commands", "link.go"),
		filepath.Join(projectRoot, "internal", "cli", "commands", "next.go"),
		filepath.Join(projectRoot, "internal", "cli", "commands", "run.go"),
		filepath.Join(projectRoot, "internal", "cli", "commands", "status_group.go"),
		filepath.Join(projectRoot, "internal", "api", "viewer", "mutation_handler.go"),
		filepath.Join(projectRoot, "internal", "api", "viewer", "mutation_service.go"),
	} {
		contents, err := os.ReadFile(path)
		if err != nil {
			t.Fatalf("TC-312 read %s: %v", path, err)
		}
		if strings.HasSuffix(path, filepath.Join("services", "question_blocker.go")) {
			blockerSource = string(contents)
		}
		for _, forbidden := range []string{"/open-by-responder", "/blocking-for", "E38", "QuestionBlocker.Create", "QuestionBlocker.Update"} {
			if strings.Contains(string(contents), forbidden) {
				t.Errorf("f03-forbidden-v1: %s contains forbidden %q", path, forbidden)
			}
		}
	}
	return blockerSource
}

func e39TC312BlockerChecks(t *testing.T, blockerSource string) {
	t.Helper()
	// The gate may make exactly one direct incoming relationship lookup. It
	// must not become a graph walker or gain a write-capable relationship seam.
	if strings.Count(blockerSource, ".GetIncoming(") != 1 {
		t.Errorf("f03-forbidden-v1: QuestionBlocker GetIncoming calls = %d, want exactly one direct lookup", strings.Count(blockerSource, ".GetIncoming("))
	}
	for _, forbidden := range []string{"GetOutgoing", "Traverse", "Recursive", "Walk", "CreateRelationship", "UnlinkEntities", "TransitionStatus", "AddNote", "Claim("} {
		if strings.Contains(blockerSource, forbidden) {
			t.Errorf("f03-forbidden-v1: QuestionBlocker contains forbidden %q", forbidden)
		}
	}
}

func e39TC312Seed(t *testing.T, dbPath string) *sql.DB {
	t.Helper()
	ctx := context.Background()
	sqlDB := e39InitDB(t, dbPath, "TC-312 ")
	repoDB := repository.NewDB(sqlDB)
	epic := &models.Epic{BaseEntity: models.BaseEntity{Key: "E01", Title: "F03 forbidden epic"}, Status: models.EpicStatusDraft, Priority: models.PriorityMedium}
	e39Must(t, "TC-312 seed epic", repository.NewEpicRepository(repoDB).Create(ctx, epic))
	feature := &models.Feature{BaseEntity: models.BaseEntity{Key: "E01-F01", Title: "F03 forbidden target"}, EpicID: epic.ID, Status: models.FeatureStatusDraft}
	e39Must(t, "TC-312 seed feature", repository.NewFeatureRepository(repoDB).Create(ctx, feature))
	e39Must(t, "TC-312 seed task", repository.NewTaskRepository(repoDB).Create(ctx, &models.Task{BaseEntity: models.BaseEntity{Key: "T-E01-F01-001", Title: "F03 indirect target"}, FeatureID: feature.ID, Status: "development", Priority: 5}))
	runSharkTC013(t, dbPath, "question", "create", "F03 source", "--summary", "No disclosure", "--requester", "owner", "--blocking")
	runSharkTC013(t, dbPath, "question", "create", "F03 Question target", "--summary", "No target", "--requester", "owner")
	runSharkTC013(t, dbPath, "sprint", "create", "F03 sprint", "--start", "2026-07-01", "--end", "2026-07-15")
	runSharkTC013(t, dbPath, "idea", "create", "F03 idea", "--size", "S")
	return sqlDB
}

func e39TC312CLIRejections(t *testing.T, dbPath string, sqlDB *sql.DB) {
	t.Helper()
	for _, args := range [][]string{
		{"question", "open-by-responder"},
		{"question", "queue", "Q001"},
		{"e38", "question", "Q001"},
		{"link", "E01-F01", "Q001", "--type", "question_blocks"},
		{"link", "Q001", "Q002", "--type", "question_blocks"},
		{"link", "Q001", "S001", "--type", "question_blocks"},
		{"link", "Q001", "I-2026-07-31-01", "--type", "question_blocks"},
	} {
		before := databaseSnapshotTC011(t, sqlDB)
		output := runSharkTC011Failure(t, dbPath, args...)
		if after := databaseSnapshotTC011(t, sqlDB); after != before {
			t.Errorf("TC-312 %s mutated the database", strings.Join(args, " "))
		}
		if strings.TrimSpace(output) == "" {
			t.Errorf("TC-312 %s returned an empty rejection", strings.Join(args, " "))
		}
	}
}

func e39TC312IndirectProbe(t *testing.T, dbPath string, sqlDB *sql.DB) {
	t.Helper()
	// A direct edge must never recurse into a child. The public keyed-next
	// path is the relevant probe because it owns cascade traversal separately.
	runSharkTC013(t, dbPath, "link", "Q001", "E01-F01", "--type", "question_blocks")
	beforeIndirect := databaseSnapshotTC011(t, sqlDB)
	indirectOutput := runSharkTC013(t, dbPath, "--json", "next", "T-E01-F01-001")
	if strings.Contains(indirectOutput, "question_block") {
		t.Errorf("TC-312 indirect child was blocked by recursive traversal: %s", indirectOutput)
	}
	if afterIndirect := databaseSnapshotTC011(t, sqlDB); afterIndirect != beforeIndirect {
		t.Error("TC-312 indirect traversal probe mutated the database")
	}
}

func e39TC312HTTPRejections(t *testing.T, sqlDB *sql.DB) {
	t.Helper()
	// F03 owns no queue or E38 adapter route. F04 may add its separately
	// contracted focused reads; exercise the remaining F03 boundary through the
	// public Question API registration rather than inferring absence from text.
	questionRepo := repository.NewQuestionRepository(repository.NewDB(sqlDB))
	questionSvc, err := services.NewQuestionService(questionRepo)
	if err != nil {
		t.Fatalf("TC-312 NewQuestionService() error = %v", err)
	}
	mux := http.NewServeMux()
	api.NewQuestionHandler(questionSvc).RegisterRoutes(mux)
	for _, path := range []string{
		"/api/v1/questions/Q001/queue",
		"/api/v1/e38/questions/Q001",
	} {
		before := databaseSnapshotTC011(t, sqlDB)
		response := httptest.NewRecorder()
		mux.ServeHTTP(response, httptest.NewRequest(http.MethodGet, path, nil))
		if response.Code < http.StatusBadRequest {
			t.Errorf("TC-312 forbidden route %s status = %d, want rejection", path, response.Code)
		}
		if after := databaseSnapshotTC011(t, sqlDB); after != before {
			t.Errorf("TC-312 forbidden route %s mutated the database", path)
		}
	}
}

// ---- TC-309 ----

func e39TC309Seed(t *testing.T, dbPath string) *sql.DB {
	t.Helper()
	ctx := context.Background()
	sqlDB := e39InitDB(t, dbPath, "TC-309 ")
	repoDB := repository.NewDB(sqlDB)
	epic := &models.Epic{BaseEntity: models.BaseEntity{Key: "E01", Title: "blocked epic"}, Status: models.EpicStatusDraft, Priority: models.PriorityMedium}
	e39Must(t, "TC-309 seed epic", repository.NewEpicRepository(repoDB).Create(ctx, epic))
	feature := &models.Feature{BaseEntity: models.BaseEntity{Key: "E01-F01", Title: "blocked feature"}, EpicID: epic.ID, Status: models.FeatureStatusDraft}
	e39Must(t, "TC-309 seed feature", repository.NewFeatureRepository(repoDB).Create(ctx, feature))
	e39Must(t, "TC-309 seed task", repository.NewTaskRepository(repoDB).Create(ctx, &models.Task{BaseEntity: models.BaseEntity{Key: "T-E01-F01-001", Title: "blocked task"}, FeatureID: feature.ID, Status: "development", Priority: 5}))
	e39Must(t, "TC-309 seed bug", repository.NewBugRepository(repoDB).Create(ctx, &models.Bug{BaseEntity: models.BaseEntity{Key: "B001", Title: "blocked bug"}, Status: "reported", Severity: models.BugSeverityMedium}))
	e39Must(t, "TC-309 seed change", repository.NewChangeCardRepository(repoDB).Create(ctx, &models.ChangeCard{BaseEntity: models.BaseEntity{Key: "CC-001", Title: "blocked change"}, Status: "proposed", Priority: 5}))
	e39Must(t, "TC-309 seed tech debt", repository.NewTechDebtRepository(repoDB).Create(ctx, &models.TechDebt{BaseEntity: models.BaseEntity{Key: "TD-001", Title: "blocked debt"}, Status: "identified", Category: models.TechDebtCategoryCodeQuality, Severity: models.TechDebtSeverityMedium}))
	runSharkTC013(t, dbPath, "question", "create", "Advance gate", "--summary", "Release decision", "--requester", "owner", "--blocking")
	runSharkTC013(t, dbPath, "question", "configure-workflow", "Q001", "--resolution-owner", "owner", "--responder", "alice")
	return sqlDB
}

func e39TC309BlockedAdvance(t *testing.T, dbPath string, sqlDB *sql.DB, key string) {
	t.Helper()
	runSharkTC013(t, dbPath, "link", "Q001", key, "--type", "question_blocks")
	before := databaseSnapshotTC011(t, sqlDB)
	output := runSharkTC011Failure(t, dbPath, "--json", "status", "advance", key)
	if !strings.Contains(output, `"code": "QUESTION_BLOCKED"`) || !strings.Contains(output, `"question_key": "Q001"`) {
		t.Fatalf("TC-309 %s output = %s, want compact QUESTION_BLOCKED error", key, output)
	}
	if after := databaseSnapshotTC011(t, sqlDB); after != before {
		t.Fatalf("TC-309 blocked advance for %s mutated durable state", key)
	}
}
