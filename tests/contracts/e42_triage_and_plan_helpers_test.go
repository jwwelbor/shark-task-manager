package contracts

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/jwwelbor/shark-task-manager/internal/db"
	"github.com/stretchr/testify/require"
)

func setupConfiguredBugTriageFixture(t *testing.T) (func(...string) ([]byte, error), string) {
	t.Helper()
	root, err := filepath.Abs(filepath.Join("..", ".."))
	require.NoError(t, err)
	binary := filepath.Join(t.TempDir(), "shark")
	build := exec.Command("go", "build", "-buildvcs=false", "-o", binary, "./cmd/shark")
	build.Dir = root
	out, err := build.CombinedOutput()
	require.NoError(t, err, string(out))
	project := t.TempDir()
	dbPath := filepath.Join(project, "fixture.db")
	run := func(args ...string) ([]byte, error) {
		t.Helper()
		cmd := exec.Command(binary, append(args, "--db", dbPath, "--json")...)
		cmd.Dir = project
		return cmd.CombinedOutput()
	}
	out, err = run("admin", "init", "--non-interactive")
	require.NoError(t, err, string(out))
	source := filepath.Join(root, "internal", "sharkdata", "default_data", "workflow")
	workflowDir := filepath.Join(project, "workflow")
	require.NoError(t, os.Mkdir(workflowDir, 0700))
	installBugWorkflowWithTriageStep(t, source, workflowDir)
	setWorkflowDirectory(t, project, workflowDir)
	out, err = run("bug", "create", "Configured triage gate")
	require.NoError(t, err, string(out))
	out, err = run("status", "set", "B001", "plan_review", "--force", "--reason", "fixture setup")
	require.NoError(t, err, string(out))
	return run, filepath.Join(workflowDir, "bug.yaml")
}

func installBugWorkflowWithTriageStep(t *testing.T, source, workflowDir string) {
	t.Helper()
	entries, err := os.ReadDir(source)
	require.NoError(t, err)
	for _, entry := range entries {
		if entry.IsDir() {
			continue
		}
		data, readErr := os.ReadFile(filepath.Join(source, entry.Name()))
		require.NoError(t, readErr)
		if entry.Name() == "bug.yaml" {
			text := string(data)
			start, end := strings.Index(text, "  development:\n"), strings.Index(text, "  draft:\n")
			require.True(t, start >= 0 && end > start)
			triaged := strings.Replace(text[start:end], "  development:\n", "  triaged:\n", 1)
			text = strings.Replace(text, "  plan_review:\n", triaged+"  plan_review:\n", 1)
			text = strings.Replace(text, "      pass: development\n", "      pass: triaged\n", 1)
			data = []byte(text)
		}
		require.NoError(t, os.WriteFile(filepath.Join(workflowDir, entry.Name()), data, 0600))
	}
}

func setWorkflowDirectory(t *testing.T, project, workflowDir string) {
	t.Helper()
	configPath := filepath.Join(project, ".sharkconfig.json")
	data, err := os.ReadFile(configPath)
	require.NoError(t, err)
	var config map[string]any
	require.NoError(t, json.Unmarshal(data, &config))
	config["workflow_config"] = workflowDir
	data, err = json.Marshal(config)
	require.NoError(t, err)
	require.NoError(t, os.WriteFile(configPath, data, 0600))
}

func assertTriageBlockedByPlanReview(t *testing.T, run func(...string) ([]byte, error)) {
	t.Helper()
	out, err := run("bug", "triage", "B001", "--severity=high")
	require.Error(t, err, string(out))
	require.Contains(t, string(out), "validated gate result is required")
	out, err = run("get", "B001")
	require.NoError(t, err, string(out))
	var bug struct {
		Status   string `json:"status"`
		Severity string `json:"severity"`
	}
	require.NoError(t, json.Unmarshal(out, &bug))
	require.Equal(t, "plan_review", bug.Status)
	require.Equal(t, "medium", bug.Severity)
}

func configureBugTriagePassRoute(t *testing.T, workflowPath string) {
	t.Helper()
	data, err := os.ReadFile(workflowPath)
	require.NoError(t, err)
	before, tail, ok := strings.Cut(string(data), "  plan_review:\n")
	require.True(t, ok)
	block, after, ok := strings.Cut(tail, "  research:\n")
	require.True(t, ok)
	block = strings.Replace(block, "      pass: triaged", "      pass: development", 1)
	block = strings.Replace(block, "      fail: repair_plan", "      fail: triaged", 1)
	require.NoError(t, os.WriteFile(workflowPath, []byte(before+"  plan_review:\n"+block+"  research:\n"+after), 0600))
}

func assertTriageAdvancesAfterConfiguredPass(t *testing.T, run func(...string) ([]byte, error)) {
	t.Helper()
	out, err := run("bug", "triage", "B001", "--severity=high")
	require.NoError(t, err, string(out))
	out, err = run("history", "B001")
	require.NoError(t, err, string(out))
	var history struct {
		Entries []struct {
			Old string `json:"old_status"`
			New string `json:"new_status"`
		} `json:"history"`
	}
	require.NoError(t, json.Unmarshal(out, &history))
	require.NotEmpty(t, history.Entries)
	require.Equal(t, "plan_review", history.Entries[0].Old)
	require.Equal(t, "triaged", history.Entries[0].New)
}

type bugPlanApprovalFixture struct {
	binary, project, dbPath, baseline, planRel, resultPath string
	plan                                                   []byte
	shark                                                  func(...string) []byte
	write                                                  func(string)
}

func prepareBugPlanApprovalFixture(t *testing.T) *bugPlanApprovalFixture {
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
	fixture := &bugPlanApprovalFixture{binary: binary, project: project, dbPath: dbPath, baseline: baseline}
	fixture.shark = func(args ...string) []byte {
		t.Helper()
		cmd := exec.Command(binary, append(args, "--db", dbPath, "--json")...)
		cmd.Dir = project
		data, e := cmd.CombinedOutput()
		require.NoError(t, e, string(data))
		return data
	}
	fixture.shark("admin", "init", "--non-interactive")
	fixture.shark("admin", "install-shark-data")
	path := filepath.Join(project, "shark-data", "workflow", "bug.yaml")
	data, err := os.ReadFile(path)
	require.NoError(t, err)
	writeCustomPlanReviewRoute(t, path, data)
	fixture.shark("bug", "create", "Custom success outcome")
	fixture.shark("status", "set", "B001", "plan_review", "--force", "--reason", "fixture setup")
	fixtureDB, err := db.InitDB(dbPath)
	require.NoError(t, err)
	_, err = fixtureDB.ExecContext(context.Background(), "UPDATE bugs SET status = ? WHERE key = ?", "plan_review_old", "B001")
	require.NoError(t, err)
	require.NoError(t, fixtureDB.Close())
	fixture.shark("claim", "B001", "--session", "fixture-session", "--by", "test")
	return fixture
}

func writeCustomPlanReviewRoute(t *testing.T, path string, data []byte) {
	t.Helper()
	before, tail, ok := strings.Cut(string(data), "  plan_review:\n")
	require.True(t, ok)
	block, after, ok := strings.Cut(tail, "  research:\n")
	require.True(t, ok)
	require.Contains(t, block, "      pass: development")
	require.Contains(t, block, "      pass: success")
	block = strings.Replace(block, "      pass: development", "      approved: triaged", 1)
	block = strings.Replace(block, "      pass: success", "      approved: success", 1)
	block = "    aliases: [plan_review_old]\n" + block
	triaged := "  triaged:\n    phase: development\n    description: Custom intermediate step\n    responsibility: none\n    action: advance_status\n    outcomes:\n      pass: development\n"
	require.NoError(t, os.WriteFile(path, []byte(before+triaged+"  plan_review:\n"+block+"  research:\n"+after), 0600))
}

func assertConfiguredPlanReviewRoute(t *testing.T, fixture *bugPlanApprovalFixture) {
	t.Helper()
	dispatch := fixture.shark("next", "B001")
	require.Contains(t, string(dispatch), "approved")
	require.Contains(t, string(dispatch), "success")
}

func attachPlanApprovalEvidence(t *testing.T, fixture *bugPlanApprovalFixture) {
	t.Helper()
	fixture.planRel = "docs/plan/bugs/B001.repair-plan.md"
	fixture.plan = []byte("# Approved fixture plan\n")
	require.NoError(t, os.WriteFile(filepath.Join(fixture.project, fixture.planRel), fixture.plan, 0600))
	commitCC044Files(t, fixture.project, fixture.planRel)
	hash := sha256.Sum256(fixture.plan)
	refs := []map[string]string{{"kind": "bug_repair_plan", "pointer": fixture.planRel, "summary": fmt.Sprintf("sha256:%x", hash)}, {"kind": "bug_review_baseline", "pointer": fixture.baseline}}
	reportRel := "docs/review/B001.plan-review.md"
	report := []byte(fmt.Sprintf("plan_path: %s\nplan_sha256: sha256:%x\nIndependent review approved the plan.\n", fixture.planRel, hash))
	require.NoError(t, os.MkdirAll(filepath.Dir(filepath.Join(fixture.project, reportRel)), 0700))
	require.NoError(t, os.WriteFile(filepath.Join(fixture.project, reportRel), report, 0600))
	fixture.shark("related-docs", "add", "Plan review", reportRel, "--bug=B001")
	reportHash := sha256.Sum256(report)
	refs = append(refs, map[string]string{"kind": "plan_review_report", "pointer": reportRel, "summary": fmt.Sprintf("sha256:%x", reportHash)})
	fixture.resultPath = filepath.Join(fixture.project, "result.json")
	fixture.write = func(outcome string) {
		t.Helper()
		envelope, e := json.Marshal(map[string]any{"kind": "final", "recommended_outcome": outcome, "evidence": refs, "gate_result": map[string]any{"schema_version": 1, "summary": "fixture"}})
		require.NoError(t, e)
		require.NoError(t, os.WriteFile(fixture.resultPath, envelope, 0600))
	}
}

func assertApprovedPlanDrivesDownstreamDevelopment(t *testing.T, fixture *bugPlanApprovalFixture) {
	t.Helper()
	fixture.write("approved")
	fixture.shark("run", "B001", "--apply-result", fixture.resultPath, "--run-id", "custom-approval", "--session", "fixture-session")
	fixture.shark("status", "advance", "B001", "--outcome", "pass", "--session", "fixture-session")
	require.NoError(t, os.WriteFile(filepath.Join(fixture.project, fixture.planRel), []byte("unreviewed edit\n"), 0600))
	stale := exec.Command(fixture.binary, "next", "B001", "--db", fixture.dbPath, "--json")
	stale.Dir = fixture.project
	staleOutput, staleErr := stale.CombinedOutput()
	require.Error(t, staleErr)
	require.Contains(t, string(staleOutput), "approved project plan changed")
	require.NoError(t, os.WriteFile(filepath.Join(fixture.project, fixture.planRel), fixture.plan, 0600))
	var downstream struct {
		Prompt       string `json:"prompt"`
		PromptSHA256 string `json:"prompt_sha256"`
	}
	downstreamJSON := fixture.shark("next", "B001")
	require.NoError(t, json.Unmarshal(downstreamJSON, &downstream), string(downstreamJSON))
	require.Contains(t, downstream.Prompt, string(fixture.plan))
	require.NotContains(t, downstream.Prompt, "unreviewed edit")
	promptHash := sha256.Sum256([]byte(downstream.Prompt))
	require.Equal(t, fmt.Sprintf("%x", promptHash), downstream.PromptSHA256)
	fixture.write("pass")
	fixture.shark("run", "B001", "--apply-result", fixture.resultPath, "--run-id", "custom-development", "--session", "fixture-session")
	var result struct {
		Status string `json:"status"`
	}
	require.NoError(t, json.Unmarshal(fixture.shark("get", "B001"), &result))
	require.Equal(t, "code_review", result.Status)
	require.Contains(t, string(fixture.shark("history", "B001")), "outcome approved run custom-approval")
	require.Contains(t, string(fixture.shark("history", "B001")), "plan_review_old")
}
