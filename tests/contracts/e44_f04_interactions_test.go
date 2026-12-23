package contracts

import (
	"context"
	"encoding/json"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/jwwelbor/shark-task-manager/internal/db"
	"github.com/jwwelbor/shark-task-manager/internal/envelopeguards"
	"github.com/jwwelbor/shark-task-manager/internal/gatepersist"
	"github.com/jwwelbor/shark-task-manager/internal/gateresult"
	"github.com/jwwelbor/shark-task-manager/internal/keys"
	"github.com/jwwelbor/shark-task-manager/internal/models"
	"github.com/jwwelbor/shark-task-manager/internal/repository"
	planhierarchyrepo "github.com/jwwelbor/shark-task-manager/internal/repository/planhierarchy"
	"github.com/jwwelbor/shark-task-manager/internal/runner"
	"github.com/jwwelbor/shark-task-manager/internal/services"
	"github.com/jwwelbor/shark-task-manager/internal/sharkdata"
	"github.com/jwwelbor/shark-task-manager/internal/workercontrol"
	"github.com/jwwelbor/shark-task-manager/internal/workflow"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// TestTC_I02_SharkValidateDataAndRunPreflight verifies E44-F04 consumer
// coverage for I-02 (E44-F01 -> E44-F04) against the real built binary:
// shark admin validate-data exits 1 in both text and --json modes when
// question.yaml is missing (emitting exactly one JSON object on stdout in
// --json mode, OB-08), and DispatchPreflighter enforces effort/NUL validation
// before claim acquisition while preserving X-08 stdout purity.
func TestTC_I02_SharkValidateDataAndRunPreflight(t *testing.T) {
	binary := b091Binary(t)

	t.Run("validate-data exits 1 in text and JSON modes on missing question.yaml", func(t *testing.T) {
		assertValidateDataMissingQuestionYAML(t, binary)
	})
	t.Run("run preflight rejects before claim with pure JSON stdout and effort guards", func(t *testing.T) {
		assertRunPreflightNoClaimAndEffortGuards(t, binary)
	})
}

func assertValidateDataMissingQuestionYAML(t *testing.T, binary string) {
	t.Helper()
	dir := t.TempDir()
	require.NoError(t, os.WriteFile(filepath.Join(dir, ".sharkconfig.json"), []byte(`{}`), 0o644))
	dataRoot := filepath.Join(dir, sharkdata.SharkDataDirName)
	_, err := sharkdata.InitAt(dataRoot)
	require.NoError(t, err)

	okOut, okErr, okCode := runIsolatedShark(t, binary, dir, "admin", "validate-data")
	require.Equal(t, 0, okCode, "stdout=%s stderr=%s", okOut, okErr)
	okJSON, okJSONErr, okJSONCode := runIsolatedShark(t, binary, dir, "admin", "validate-data", "--json")
	require.Equal(t, 0, okJSONCode, "stdout=%s stderr=%s", okJSON, okJSONErr)
	okPayload := decodeSingleJSONObject(t, okJSON)
	assert.Equal(t, true, okPayload["ok"])

	require.NoError(t, os.Remove(filepath.Join(dataRoot, "workflow", "question.yaml")))

	txtOut, txtErr, txtCode := runIsolatedShark(t, binary, dir, "admin", "validate-data")
	require.Equal(t, 1, txtCode, "stdout=%s stderr=%s", txtOut, txtErr)
	assert.Contains(t, txtOut+txtErr, "workflow/question.yaml")

	jsonOut, jsonErr, jsonCode := runIsolatedShark(t, binary, dir, "admin", "validate-data", "--json")
	require.Equal(t, 1, jsonCode, "stdout=%s stderr=%s", jsonOut, jsonErr)
	payload := decodeSingleJSONObject(t, jsonOut)
	assert.Equal(t, false, payload["ok"])
	assert.True(t, hasWorkflowQuestionError(payload), "expected workflow/question.yaml error in %v", payload["issues"])
}

func hasWorkflowQuestionError(payload map[string]any) bool {
	rawIssues, ok := payload["issues"].([]any)
	if !ok {
		return false
	}
	for _, entry := range rawIssues {
		issue, ok := entry.(map[string]any)
		if !ok {
			continue
		}
		if issue["level"] == string(sharkdata.IssueLevelError) && issue["path"] == "workflow/question.yaml" {
			return true
		}
	}
	return false
}

func assertRunPreflightNoClaimAndEffortGuards(t *testing.T, binary string) {
	t.Helper()
	proj := newB091Project(t, binary)
	proj.ok("task", "create", "E01", "F01", "Preflight blocked task")

	// Empty PATH guarantees the local provider CLI lookup fails before claim acquisition.
	cmd := exec.Command(binary, "run", "T-E01-F01-001", "--json", "--db", proj.db)
	cmd.Dir = proj.dir
	cmd.Env = []string{"HOME=" + t.TempDir(), "PATH=" + t.TempDir()}
	var stdout, stderr strings.Builder
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	err := cmd.Run()
	require.Error(t, err, "expected preflight failure when provider CLI missing; stdout=%s stderr=%s", stdout.String(), stderr.String())
	if strings.TrimSpace(stdout.String()) != "" {
		_ = decodeSingleJSONObject(t, stdout.String())
	}

	claimsOut, claimsErr, claimsCode := runIsolatedShark(t, binary, proj.dir, "claims", "--json", "--db", proj.db)
	require.Equal(t, 0, claimsCode, "stdout=%s stderr=%s", claimsOut, claimsErr)
	assert.Contains(t, []string{"null", "[]"}, strings.TrimSpace(claimsOut), "expected zero active claims after preflight failure")

	assertDispatcherPreflightContracts(t)
}

func assertDispatcherPreflightContracts(t *testing.T) {
	t.Helper()
	fakeBin := t.TempDir()
	for _, name := range []string{"claude", "codex"} {
		require.NoError(t, os.WriteFile(filepath.Join(fakeBin, name), []byte("#!/bin/sh\nexit 0\n"), 0o700))
	}
	t.Setenv("PATH", fakeBin+string(os.PathListSeparator)+os.Getenv("PATH"))

	secret := "tok_secret_987654"
	dispatchers := []runner.DispatchPreflighter{
		runner.NewClaudeDispatcher(),
		runner.NewCodexDispatcher(),
	}
	for _, d := range dispatchers {
		require.NoError(t, d.Preflight(runner.DispatchInput{Model: "test-model", Effort: "high"}))
		require.Error(t, d.Preflight(runner.DispatchInput{Model: "test-model", Effort: "bearer " + secret}))
		require.Error(t, d.Preflight(runner.DispatchInput{Model: "test-model\x00", Effort: "low"}))
		require.Error(t, d.Preflight(runner.DispatchInput{Model: "test-model", Effort: "low\x00"}))
	}
}

func decodeSingleJSONObject(t *testing.T, raw string) map[string]any {
	t.Helper()
	dec := json.NewDecoder(strings.NewReader(raw))
	var payload map[string]any
	require.NoError(t, dec.Decode(&payload), "stdout was not valid JSON: %q", raw)
	var extra any
	assert.Equal(t, io.EOF, dec.Decode(&extra), "expected exactly one JSON object on stdout, got: %q", raw)
	return payload
}

// TestTC_I04_ConsumerRoundTrip verifies E44-F04 consumer coverage for I-04
// (E44-F03 -> E44-F04): shared envelopeguards bounds/text/duplicate-key
// enforcement across models/gateresult/workercontrol, widened keys paired with
// gatepersist kickback rejection for Idea, and PlanHierarchyService leaf
// short-circuiting.
func TestTC_I04_ConsumerRoundTrip(t *testing.T) {
	assertSharedEnvelopeGuardsParity(t)
	assertWidenedKeysAndGatepersistBoundary(t)
	assertPlanHierarchyLeafShortCircuit(t)
}

func assertSharedEnvelopeGuardsParity(t *testing.T) {
	t.Helper()
	assert.Equal(t, envelopeguards.SummaryMaxBytes, gateresult.SummaryMaxBytes)
	assert.Equal(t, envelopeguards.PointerMaxBytes, gateresult.PointerMaxBytes)
	assert.Equal(t, envelopeguards.IdentityMaxBytes, gateresult.IdentityMaxBytes)
	assert.Equal(t, envelopeguards.MaxCollectionItems, gateresult.MaxCollectionItems)
	assert.Equal(t, envelopeguards.MaxPayloadBytes, gateresult.MaxTotalBytes)
	assert.Equal(t, envelopeguards.SummaryMaxBytes, workercontrol.SummaryMaxBytes)
	assert.Equal(t, envelopeguards.PointerMaxBytes, workercontrol.PointerMaxBytes)
	assert.Equal(t, envelopeguards.IdentityMaxBytes, workercontrol.IdentityMaxBytes)
	assert.Equal(t, envelopeguards.MaxCollectionItems, workercontrol.MaxEvidenceItems)
	assert.Equal(t, envelopeguards.MaxPayloadBytes, workercontrol.MaxEnvelopeBytes)

	assert.Equal(t, envelopeguards.BoundedTextNotTrimmed, envelopeguards.CheckBoundedText(" padded", 1, 20))
	assert.Equal(t, envelopeguards.BoundedTextInvalidUTF8, envelopeguards.CheckBoundedText(string([]byte{0xff}), 1, 20))
	assert.Equal(t, envelopeguards.BoundedTextOutOfBounds, envelopeguards.CheckBoundedText("a", 2, 20))
	assert.Equal(t, envelopeguards.BoundedTextForbidden, envelopeguards.CheckBoundedText("bearer "+string("xyz"), 1, 40))

	err := models.ValidateQuestionBoundedText("summary", " padded", 1, 20)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "must be trimmed")

	dupPath, hasDup := envelopeguards.FindDuplicateJSONKey([]byte(`{"a":1,"a":2}`))
	assert.True(t, hasDup)
	assert.Equal(t, "a", dupPath)
}

func assertWidenedKeysAndGatepersistBoundary(t *testing.T) {
	t.Helper()
	ks := keys.NewKeyService()
	assert.Equal(t, keys.EntityTypeTechDebt, ks.Parse("TD-001").EntityType)
	assert.Equal(t, keys.EntityTypeIdea, ks.Parse("I-2026-01-02-01").EntityType)

	ctx := context.Background()
	ideaStub := &i04GateStub{}
	ideaCoord := gatepersist.NewCoordinator(ideaStub, ideaStub, ideaStub, ideaStub, ideaStub, ideaStub, ideaStub, ideaStub)
	ideaCoord.QuestionBlocker = ideaStub
	_, err := ideaCoord.Persist(ctx, newI04GateRequest(t, "I-2026-01-02-01", "new"))
	require.Error(t, err)
	assert.Contains(t, err.Error(), `unsupported entity type "idea"`)

	tdStub := &i04GateStub{}
	tdCoord := gatepersist.NewCoordinator(tdStub, tdStub, tdStub, tdStub, tdStub, tdStub, tdStub, tdStub)
	tdCoord.QuestionBlocker = tdStub
	_, err = tdCoord.Persist(ctx, newI04GateRequest(t, "TD-001", "todo"))
	require.NoError(t, err)
	assert.Equal(t, models.EntityTypeTechDebt, tdStub.seenTargetType)
}

func assertPlanHierarchyLeafShortCircuit(t *testing.T) {
	t.Helper()
	sqlDB, err := db.InitDB(":memory:")
	require.NoError(t, err)
	sqlDB.SetMaxOpenConns(1)
	repoDB := repository.NewDB(sqlDB)
	t.Cleanup(func() { _ = repoDB.Close() })

	planSvc := services.NewPlanHierarchyService(
		planhierarchyrepo.NewRepository(repoDB),
		workflow.NewService(t.TempDir()),
		nil,
		services.PlanHierarchyEdgeReaders{},
	)
	state, err := planSvc.DescribeDispatchableChildren(context.Background(), string(models.EntityTypeTask), "T-E07-F01-001")
	require.NoError(t, err)
	assert.Equal(t, services.CascadeChildrenState{}, state)
}
