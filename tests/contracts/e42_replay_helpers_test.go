package contracts

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/jwwelbor/shark-task-manager/internal/db"
	"github.com/jwwelbor/shark-task-manager/internal/gatepersist"
	"github.com/jwwelbor/shark-task-manager/internal/gateresult"
	"github.com/jwwelbor/shark-task-manager/internal/gaterun"
	"github.com/jwwelbor/shark-task-manager/internal/models"
	"github.com/jwwelbor/shark-task-manager/internal/repository"
	claimrepo "github.com/jwwelbor/shark-task-manager/internal/repository/claim"
	"github.com/jwwelbor/shark-task-manager/internal/runner"
	"github.com/jwwelbor/shark-task-manager/internal/services"
	"github.com/jwwelbor/shark-task-manager/internal/workflow"
	"github.com/stretchr/testify/require"
)

type bugAdmissionReplayFixture struct {
	ctx                       context.Context
	project, baseline, dbPath string
	db                        *sql.DB
	notes                     *services.NoteService
	history                   *services.EntityHistoryService
	flow                      *workflow.Service
	transition                *gatepersist.EntityServiceTransitioner
	claims                    *services.ClaimService
	coordinator               *gatepersist.Coordinator
	realAdmission             func(context.Context, gatepersist.Request) error
	shark                     func(...string)
	makeEnvelope              func(string, string) []byte
	entered, proceed          chan struct{}
	release                   func()
}

func prepareBugAdmissionReplayFixture(t *testing.T) *bugAdmissionReplayFixture {
	t.Helper()
	project, baseline, dbPath, shark := setupReplayCLI(t)
	installReplayAlias(t, project, shark)
	fixture := setupReplayServices(t, project, dbPath)
	fixture.project, fixture.baseline, fixture.dbPath, fixture.shark = project, baseline, dbPath, shark
	fixture.entered, fixture.proceed, fixture.release = installReplayAdmissionRace(t, fixture.coordinator, fixture.realAdmission)
	fixture.makeEnvelope = newReplayEnvelopeFactory(t, project, baseline)
	return fixture
}

func setupReplayCLI(t *testing.T) (string, string, string, func(...string)) {
	t.Helper()
	root, err := filepath.Abs(filepath.Join("..", ".."))
	require.NoError(t, err)
	binary := filepath.Join(t.TempDir(), "shark")
	build := exec.Command("go", "build", "-buildvcs=false", "-o", binary, "./cmd/shark")
	build.Dir = root
	out, err := build.CombinedOutput()
	require.NoError(t, err, string(out))
	project := t.TempDir()
	baseline := initCC044Baseline(t, project)
	dbPath := filepath.Join(project, "fixture.db")
	shark := func(args ...string) {
		t.Helper()
		cmd := exec.Command(binary, append(args, "--db", dbPath, "--json")...)
		cmd.Dir = project
		data, e := cmd.CombinedOutput()
		require.NoError(t, e, string(data))
	}
	shark("admin", "init", "--non-interactive")
	shark("admin", "install-shark-data")
	return project, baseline, dbPath, shark
}

func installReplayAlias(t *testing.T, project string, shark func(...string)) {
	t.Helper()
	workflowPath := filepath.Join(project, "shark-data", "workflow", "bug.yaml")
	workflowData, err := os.ReadFile(workflowPath)
	require.NoError(t, err)
	workflowData = []byte(strings.Replace(string(workflowData), "  plan_review:\n", "  plan_review:\n    aliases: [plan_review_old]\n", 1))
	require.NoError(t, os.WriteFile(workflowPath, workflowData, 0600))
	shark("bug", "create", "Replay provenance")
	shark("status", "set", "B001", "plan_review", "--force", "--reason", "fixture setup")
	shark("claim", "B001", "--session", "fixture-session", "--by", "test")
}

func setupReplayServices(t *testing.T, project, dbPath string) *bugAdmissionReplayFixture {
	t.Helper()
	ctx := context.Background()
	sqlDB, err := db.InitDB(dbPath)
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, sqlDB.Close()) })
	storage := repository.NewDB(sqlDB)
	registry := services.NewEntityRegistry()
	registry.Register(models.EntityTypeBug, services.NewBugRepositoryAdapter(repository.NewBugRepository(storage)))
	notes, err := services.NewNoteService(repository.NewEntityNoteRepository(storage), registry)
	require.NoError(t, err)
	historyRepo := repository.NewEntityHistoryRepository(storage)
	history := services.NewEntityHistoryService(historyRepo, registry)
	flow := workflow.NewService(project)
	entity := services.NewEntityService(flow)
	entity.SetHistoryRepo(historyRepo)
	transition := gatepersist.NewEntityServiceTransitioner(entity, registry, flow)
	claims := services.NewClaimService(claimrepo.NewRepository(storage), nil)
	coordinator := gatepersist.NewCoordinator(notes, notes, history, gatepersist.NewWorkflowStatusValidator(flow), transition, transition, claims, transition)
	coordinator.ClaimVerifier = claims
	coordinator.BeforeTransition = runner.PrepareBugApprovalSnapshot
	realAdmission := runner.NewBugGateAdmission(notes, history, flow.ForLevel("bug").NormalizeStatus)
	return &bugAdmissionReplayFixture{ctx: ctx, db: sqlDB, notes: notes, history: history, flow: flow, transition: transition, claims: claims, coordinator: coordinator, realAdmission: realAdmission}
}

func installReplayAdmissionRace(t *testing.T, coordinator *gatepersist.Coordinator, realAdmission func(context.Context, gatepersist.Request) error) (chan struct{}, chan struct{}, func()) {
	t.Helper()
	calls := map[string]int{}
	var callsMu sync.Mutex
	entered, proceed := make(chan struct{}), make(chan struct{})
	var releaseOnce sync.Once
	release := func() { releaseOnce.Do(func() { close(proceed) }) }
	t.Cleanup(release)
	coordinator.Admission = func(ctx context.Context, req gatepersist.Request) error {
		callsMu.Lock()
		calls[req.RunID]++
		count := calls[req.RunID]
		callsMu.Unlock()
		if req.RunID == "run-c" && count == 1 {
			close(entered)
			<-proceed
		}
		if req.RunID == "run-b" && count == 2 {
			return errors.New("plan B changed")
		}
		return realAdmission(ctx, req)
	}
	t.Cleanup(release)
	return entered, proceed, release
}

func newReplayEnvelopeFactory(t *testing.T, project, baseline string) func(string, string) []byte {
	t.Helper()
	makeEnvelope := func(name, content string) []byte {
		t.Helper()
		path := filepath.Join(project, "docs", "plan", "bugs", name)
		require.NoError(t, os.WriteFile(path, []byte(content), 0600))
		commitCC044Files(t, project, filepath.ToSlash(filepath.Join("docs", "plan", "bugs", name)))
		hash := sha256.Sum256([]byte(content))
		data, e := json.Marshal(map[string]any{"kind": "final", "recommended_outcome": "pass", "evidence": []map[string]string{{"kind": "bug_repair_plan", "pointer": filepath.ToSlash(filepath.Join("docs", "plan", "bugs", name)), "summary": fmt.Sprintf("sha256:%x", hash)}, {"kind": "bug_review_baseline", "pointer": baseline}}, "gate_result": map[string]any{"schema_version": 1, "summary": content}})
		require.NoError(t, e)
		return data
	}
	return makeEnvelope
}

func replayIngest(fixture *bugAdmissionReplayFixture, run string, data []byte) error {
	_, err := runner.IngestGateResult(fixture.ctx, runner.GateIngestRequest{EnvelopeBytes: data, Coordinator: fixture.coordinator, ProjectRoot: fixture.project, RunID: run, EntityKey: "B001", EntityType: models.EntityTypeBug, SourceStatus: "plan_review", Gate: "plan_review", Session: gatepersist.Session{ID: "fixture-session"}, OutcomeRoles: map[string]gateresult.OutcomeRole{"pass": gateresult.RoleSuccess}, Outcomes: map[string]string{"pass": "development"}})
	return err
}

func assertCompetingReplayDoesNotBorrowApproval(t *testing.T, fixture *bugAdmissionReplayFixture) {
	t.Helper()
	a, b := fixture.makeEnvelope("plan-a.md", "plan A"), fixture.makeEnvelope("plan-b.md", "plan B")
	require.ErrorContains(t, replayIngest(fixture, "run-b", b), "plan B changed")
	competing := make(chan error, 1)
	go func() { competing <- replayIngest(fixture, "run-c", b) }()
	select {
	case <-fixture.entered:
	case <-time.After(10 * time.Second):
		require.FailNow(t, "competing run did not reach admission")
	}
	require.NoError(t, replayIngest(fixture, "run-a", a))
	fixture.release()
	require.ErrorContains(t, <-competing, "does not belong to this run")
	require.ErrorContains(t, replayIngest(fixture, "run-b", b), "does not belong to this run")
	entries, err := fixture.history.GetHistory(fixture.ctx, models.EntityTypeBug, "B001")
	require.NoError(t, err)
	require.NotEmpty(t, entries)
	require.Contains(t, *entries[0].Notes, "run run-a operation")
	fixture.coordinator.Admission = fixture.realAdmission
	_, err = runner.IngestGateResult(fixture.ctx, runner.GateIngestRequest{EnvelopeBytes: a, Coordinator: fixture.coordinator, ProjectRoot: fixture.project, RunID: "development-after-competition", EntityKey: "B001", EntityType: models.EntityTypeBug, SourceStatus: "development", Gate: "development", Session: gatepersist.Session{ID: "fixture-session"}, OutcomeRoles: map[string]gateresult.OutcomeRole{"pass": gateresult.RoleSuccess}, Outcomes: map[string]string{"pass": "code_review"}})
	require.NoError(t, err, "an uncommitted later note must not hide the valid approval")
}

func assertAppliedReplaySurvivesArtifactRemoval(t *testing.T, fixture *bugAdmissionReplayFixture) {
	t.Helper()
	worker, other, coordinator, request := prepareCrashReplay(t, fixture)
	_, err := runner.IngestGateResult(fixture.ctx, request)
	require.ErrorContains(t, err, "simulated crash after transition")
	conflict := request
	conflict.WorkingDir = other
	_, err = runner.IngestGateResult(fixture.ctx, conflict)
	require.ErrorContains(t, err, "evidence root conflicts")
	require.NoError(t, os.Rename(worker, worker+"-missing"))
	request.WorkingDir = "" // Replay uses its durable identity, even after removal.
	coordinator.Admission = func(context.Context, gatepersist.Request) error {
		return errors.New("evidence changed after transition")
	}
	resumed, err := runner.IngestGateResult(fixture.ctx, request)
	require.NoError(t, err)
	require.True(t, resumed.TransitionApplied)
	require.NoError(t, os.Rename(worker+"-missing", worker))
}

func prepareCrashReplay(t *testing.T, fixture *bugAdmissionReplayFixture) (string, string, *gatepersist.Coordinator, runner.GateIngestRequest) {
	t.Helper()
	git := func(args ...string) {
		t.Helper()
		cmd := exec.Command("git", append([]string{"-C", fixture.project, "-c", "commit.gpgsign=false", "-c", "core.hooksPath=/dev/null"}, args...)...)
		data, err := cmd.CombinedOutput()
		require.NoError(t, err, string(data))
	}
	git("init", "-b", "main")
	git("config", "user.name", "Test")
	git("config", "user.email", "test@example.invalid")
	require.NoError(t, os.WriteFile(filepath.Join(fixture.project, "tracked"), []byte("base"), 0600))
	git("add", "tracked")
	git("commit", "-m", "base")
	worker, other := filepath.Join(t.TempDir(), "worker"), filepath.Join(t.TempDir(), "other")
	git("worktree", "add", "--detach", worker, "HEAD")
	git("worktree", "add", "--detach", other, "HEAD")
	fixture.shark("bug", "create", "Crash recovery")
	fixture.shark("status", "set", "B002", "plan_review", "--force", "--reason", "fixture setup")
	_, err := fixture.db.ExecContext(fixture.ctx, "UPDATE bugs SET status = ? WHERE key = ?", "plan_review_old", "B002")
	require.NoError(t, err)
	fixture.shark("claim", "B002", "--session", "fixture-session", "--by", "test")
	coordinator := newCrashReplayCoordinator(fixture)
	request := newCrashReplayRequest(t, fixture, worker, coordinator)
	return worker, other, coordinator, request
}

func newCrashReplayCoordinator(fixture *bugAdmissionReplayFixture) *gatepersist.Coordinator {
	transition := &failAfterRealTransition{delegate: fixture.transition, fail: true}
	coordinator := gatepersist.NewCoordinator(fixture.notes, fixture.notes, fixture.history, gatepersist.NewWorkflowStatusValidator(fixture.flow), transition, fixture.transition, fixture.claims, fixture.transition)
	coordinator.ClaimVerifier = fixture.claims
	coordinator.BeforeTransition = runner.PrepareBugApprovalSnapshot
	coordinator.Admission = fixture.realAdmission
	return coordinator
}

func newCrashReplayRequest(t *testing.T, fixture *bugAdmissionReplayFixture, worker string, coordinator *gatepersist.Coordinator) runner.GateIngestRequest {
	t.Helper()
	result := fixture.makeEnvelope("plan-crash.md", "crash plan")
	workerPlan := filepath.Join(worker, "docs", "plan", "bugs", "plan-crash.md")
	require.NoError(t, os.MkdirAll(filepath.Dir(workerPlan), 0700))
	require.NoError(t, os.WriteFile(workerPlan, []byte("crash plan"), 0600))
	commitCC044Files(t, worker, "docs/plan/bugs/plan-crash.md")
	return runner.GateIngestRequest{EnvelopeBytes: result, Coordinator: coordinator, ProjectRoot: fixture.project, WorkingDir: worker, RunID: "crash-run", EntityKey: "B002", EntityType: models.EntityTypeBug, SourceStatus: "plan_review", Gate: "plan_review", Session: gatepersist.Session{ID: "fixture-session"}, OutcomeRoles: map[string]gateresult.OutcomeRole{"pass": gateresult.RoleSuccess}, Outcomes: map[string]string{"pass": "development"}}
}

func assertUninitializedReplayRecovers(t *testing.T, fixture *bugAdmissionReplayFixture) {
	t.Helper()
	worker := filepath.Join(t.TempDir(), "worker")
	require.NoError(t, os.MkdirAll(worker, 0700))
	// A fresh committed checkout gives the run a stable retained candidate.
	copyReplayWorker(t, fixture.project, worker)
	fixture.shark("bug", "create", "Uninitialized replay")
	fixture.shark("status", "set", "B003", "plan_review", "--force", "--reason", "fixture setup")
	fixture.shark("claim", "B003", "--session", "fixture-session", "--by", "test")
	uninitialized := fixture.makeEnvelope("plan-uninitialized.md", "uninitialized plan")
	recoverUninitializedReplay(t, fixture, worker, uninitialized)
}

func copyReplayWorker(t *testing.T, project, worker string) {
	t.Helper()
	cmd := exec.Command("git", "-C", project, "worktree", "add", "--detach", worker, "HEAD")
	data, err := cmd.CombinedOutput()
	require.NoError(t, err, string(data))
}

func recoverUninitializedReplay(t *testing.T, fixture *bugAdmissionReplayFixture, worker string, envelope []byte) {
	t.Helper()
	planPath := filepath.Join(worker, "docs", "plan", "bugs", "plan-uninitialized.md")
	require.NoError(t, os.MkdirAll(filepath.Dir(planPath), 0700))
	require.NoError(t, os.WriteFile(planPath, []byte("uninitialized plan"), 0600))
	commitCC044Files(t, worker, "docs/plan/bugs/plan-uninitialized.md")
	runDir, err := gaterun.RunDir(fixture.project, "uninitialized-run")
	require.NoError(t, err)
	planCommit, planBlob := replayGitValue(t, worker, "HEAD"), replayGitValue(t, worker, "HEAD:docs/plan/bugs/plan-uninitialized.md")
	digest, err := gaterun.ComputeBoundOperationDigest("B003", "bug", "plan_review", "plan_review", envelope, worker, planCommit, planBlob)
	require.NoError(t, err)
	_, err = gaterun.CreateIdentity(runDir, gaterun.RunIdentity{RunID: "uninitialized-run", EntityKey: "B003", EntityType: "bug", SourceStatus: "plan_review", Gate: "plan_review", OperationDigest: digest, EvidenceRoot: worker, PlanRoot: worker, PlanCommit: planCommit, PlanBlob: planBlob})
	require.NoError(t, err)
	_, err = gaterun.CreateResult(runDir, envelope)
	require.NoError(t, err)
	fixture.coordinator.Admission = fixture.realAdmission
	request := runner.GateIngestRequest{EnvelopeBytes: envelope, Coordinator: fixture.coordinator, ProjectRoot: fixture.project, RunID: "uninitialized-run", EntityKey: "B003", EntityType: models.EntityTypeBug, SourceStatus: "plan_review", Gate: "plan_review", Session: gatepersist.Session{ID: "fixture-session"}, OutcomeRoles: map[string]gateresult.OutcomeRole{"pass": gateresult.RoleSuccess}, Outcomes: map[string]string{"pass": "development"}}
	recovered, err := runner.IngestGateResult(fixture.ctx, request)
	require.NoError(t, err)
	require.True(t, recovered.TransitionApplied)
}

func replayGitValue(t *testing.T, root, args string) string {
	t.Helper()
	cmd := exec.Command("git", "-C", root, "rev-parse", args)
	data, err := cmd.CombinedOutput()
	require.NoError(t, err, string(data))
	return strings.TrimSpace(string(data))
}
