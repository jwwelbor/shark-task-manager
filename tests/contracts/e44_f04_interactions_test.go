package contracts

import (
	"context"
	"encoding/json"
	"fmt"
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
// --json mode, OB-08), and shark run rejects missing CLIs and credential-
// bearing invalid Effort values (both pre-claim with tab separation and
// mid-run Dispatch) without leaking secrets, inserting claims, or launching
// workers while preserving X-08 stdout purity.
func TestTC_I02_SharkValidateDataAndRunPreflight(t *testing.T) {
	binary := b091Binary(t)

	t.Run("validate-data exits 1 in text and JSON modes on missing question.yaml", func(t *testing.T) {
		assertValidateDataMissingQuestionYAML(t, binary)
	})
	t.Run("run preflight rejects missing provider CLI before claim with pure JSON stdout", func(t *testing.T) {
		assertRunPreflightMissingCLIBeforeClaim(t, binary)
	})
	t.Run("run pre-claim rejects tab-separated credential effort with redacted JSON and zero claims", func(t *testing.T) {
		assertRunPreClaimRedactsCredentialEffort(t)
	})
	t.Run("run mid-run Dispatch rejects credential effort without leaking secret", func(t *testing.T) {
		assertRunMidRunRedactsCredentialEffort(t)
	})
	t.Run("dispatchers reject invalid and credential effort directly without leaking secret", func(t *testing.T) {
		assertDispatcherPreflightContracts(t)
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
	assert.Equal(t, true, decodeSingleJSONObject(t, okJSON)["ok"])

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

func assertRunPreflightMissingCLIBeforeClaim(t *testing.T, binary string) {
	t.Helper()
	proj := newB091Project(t, binary)
	proj.ok("task", "create", "E01", "F01", "Preflight blocked task")
	proj.ok("status", "set", "T-E01-F01-001", "development")

	// Empty PATH guarantees the local provider CLI lookup fails before claim acquisition.
	cmd := exec.Command(binary, "run", "T-E01-F01-001", "--json", "--db", proj.db)
	cmd.Dir = proj.dir
	cmd.Env = []string{"HOME=" + t.TempDir(), "PATH=" + t.TempDir()}
	var stdout, stderr strings.Builder
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	require.Error(t, cmd.Run(), "expected preflight failure when provider CLI missing; stdout=%s stderr=%s", stdout.String(), stderr.String())

	require.NotEmpty(t, strings.TrimSpace(stdout.String()), "expected non-empty JSON stdout; stderr=%s", stderr.String())
	payload := decodeSingleJSONObject(t, stdout.String())
	errText := strings.ToLower(fmt.Sprint(payload["error"]) + " " + fmt.Sprint(payload["message"]) + " " + stderr.String())
	assert.Contains(t, errText, "claude")

	claimsOut, claimsErr, claimsCode := runIsolatedShark(t, binary, proj.dir, "claims", "--json", "--db", proj.db)
	require.Equal(t, 0, claimsCode, "stdout=%s stderr=%s", claimsOut, claimsErr)
	assert.Contains(t, []string{"null", "[]"}, strings.TrimSpace(claimsOut), "expected zero active claims after preflight failure")
}

func replaceDevelopmentEffort(t *testing.T, dir, effortValue string) {
	t.Helper()
	taskYAML := filepath.Join(dir, "shark-data", "workflow", "task.yaml")
	data, err := os.ReadFile(taskYAML)
	require.NoError(t, err)
	const target = "    effort: high"
	require.Contains(t, string(data), target, "expected task.yaml development step to contain effort line")
	updated := strings.Replace(string(data), target, fmt.Sprintf("    effort: %q", effortValue), 1)
	require.NoError(t, os.WriteFile(taskYAML, []byte(updated), 0o600))
}

func assertRunPreClaimRedactsCredentialEffort(t *testing.T) {
	t.Helper()
	cases := []struct {
		name   string
		effort string
		secret string
	}{
		{name: "tab-separated bearer", effort: "bearer\ttok_cr01_tab_secret_789", secret: "tok_cr01_tab_secret_789"},
		{name: "colon-separated bearer", effort: "bearer:tok_cr01_colon_secret_321", secret: "tok_cr01_colon_secret_321"},
		{name: "password comma tail", effort: "password=abc,tok_cr01_comma_secret_654", secret: "tok_cr01_comma_secret_654"},
		{name: "bare unlabelled secret", effort: "tok_cr01_unlabelled_secret_987", secret: "tok_cr01_unlabelled_secret_987"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			c, auditDB := tc008Fixture(t, b119RecordingCLI(t), "anthropic", "sonnet")
			replaceDevelopmentEffort(t, c.dir, tc.effort)

			out, stderr, err := c.command(t, "run", "T-E01-F01-001", "--json")
			require.Error(t, err, "stdout=%s stderr=%s", string(out), stderr)
			_ = decodeSingleJSONObject(t, string(out))
			combined := string(out) + stderr
			assert.Contains(t, combined, "invalid effort")
			assert.Contains(t, combined, "requested_effort")
			assert.Contains(t, combined, "redacted")
			assert.NotContains(t, combined, tc.secret)
			assert.Zero(t, tc008Claims(t, auditDB))
			assert.Empty(t, c.launches(t))
		})
	}
}

func assertRunMidRunRedactsCredentialEffort(t *testing.T) {
	t.Helper()
	secret := "pw_cr01_midrun_secret_456"
	c, _ := tc008Fixture(t, b119RecordingCLI(t), "anthropic", "sonnet")
	c.success(t, "task", "create", "E01", "F01", "Draft mid-run effort task")
	replaceDevelopmentEffort(t, c.dir, "password="+secret)

	out, stderr, _ := c.command(t, "run", "T-E01-F01-002", "--json")
	payload := decodeSingleJSONObject(t, string(out))
	assert.Equal(t, "failed", payload["outcome"], "stdout=%s stderr=%s", string(out), stderr)
	combined := string(out) + stderr
	assert.Contains(t, combined, "invalid effort")
	assert.NotContains(t, combined, secret)
	assert.Empty(t, c.launches(t))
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
		err := d.Preflight(runner.DispatchInput{Model: "test-model", Effort: "bearer " + secret})
		require.Error(t, err)
		assert.NotContains(t, err.Error(), secret)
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
// short-circuiting plus non-empty dispatchable child return.
func TestTC_I04_ConsumerRoundTrip(t *testing.T) {
	assertSharedEnvelopeGuardsParity(t)
	assertWidenedKeysAndGatepersistBoundary(t)
	assertPlanHierarchyDispatchRoundTrip(t)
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
	assert.Equal(t, envelopeguards.BoundedTextForbidden, envelopeguards.CheckBoundedText("bearer "+"xyz", 1, 40))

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

func assertPlanHierarchyDispatchRoundTrip(t *testing.T) {
	t.Helper()
	sqlDB, err := db.InitDB(":memory:")
	require.NoError(t, err)
	sqlDB.SetMaxOpenConns(1)
	repoDB := repository.NewDB(sqlDB)
	t.Cleanup(func() { _ = repoDB.Close() })

	epicID := e43ExecID(t, sqlDB, `INSERT INTO epics (key, title, status, priority) VALUES ('E07', 'Epic 7', 'active', 'medium')`)
	featID := e43ExecID(t, sqlDB, `INSERT INTO features (epic_id, key, title, status) VALUES (?, 'E07-F01', 'Feature 1', 'active')`, epicID)
	e43ExecID(t, sqlDB, `INSERT INTO tasks (feature_id, key, title, status, priority) VALUES (?, 'T-E07-F01-001', 'Dispatchable task', 'todo', 5)`, featID)

	planSvc := services.NewPlanHierarchyService(
		planhierarchyrepo.NewRepository(repoDB),
		workflow.NewService(t.TempDir()),
		nil,
		services.PlanHierarchyEdgeReaders{},
	)
	leaf, err := planSvc.DescribeDispatchableChildren(context.Background(), string(models.EntityTypeTask), "T-E07-F01-001")
	require.NoError(t, err)
	assert.Equal(t, services.CascadeChildrenState{}, leaf)

	state, err := planSvc.DescribeDispatchableChildren(context.Background(), string(models.EntityTypeFeature), "E07-F01")
	require.NoError(t, err)
	assert.Equal(t, 1, state.TotalChildren)
	assert.Equal(t, 1, state.NonTerminalChildren)
	require.Len(t, state.Children, 1)
	assert.Equal(t, "T-E07-F01-001", state.Children[0].Key)
}
