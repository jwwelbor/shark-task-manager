package contracts

import (
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/jwwelbor/shark-task-manager/internal/workercontrol"
	"github.com/stretchr/testify/require"
)

const (
	b108DispatchPlanPath = "docs/plan/bugs/B001.repair-plan.md"
	b108OlderPlan        = "# Older committed B108 fixture\n"
	b108ApprovedPlan     = "# Approved B108 fixture\n\nRetained bytes include a café and trailing spaces.  \n"
	b108OlderPlanBranch  = "bug/b108-before-plan-approval"
)

func TestB108R13_02BugDispatchBindsApprovedPlanAndWorkerRoot(t *testing.T) {
	root, err := filepath.EvalSymlinks(t.TempDir())
	require.NoError(t, err)
	c := newB119CLIAt(t, b119RecordingCLI(t), b108CascadeWorkflow, root, b108NestedProject, "active")
	c.success(t, "bug", "create", "Approved plan dispatch fixture")
	c.success(t, "status", "set", "B001", "plan_review", "--force", "--reason=isolated fixture")
	b119Write(t, c.dir, b108DispatchPlanPath, b108OlderPlan)
	commitCC044Files(t, c.dir, b108DispatchPlanPath)
	baseline := b108DispatchGit(t, root, "rev-parse", "HEAD")
	checkout := filepath.Join(t.TempDir(), "older")
	b108DispatchGit(t, root, "worktree", "add", "-b", b108OlderPlanBranch, checkout, baseline)
	worker := filepath.Join(checkout, b108NestedProject)
	require.Equal(t, b108OlderPlan, readB119Artifact(t, worker, b108DispatchPlanPath))
	require.Empty(t, b108DispatchGit(t, worker, "status", "--short"))
	approved := b108ApproveDispatchPlan(t, c, baseline)
	c.recordWorkers(t, "", "", "37")
	config := filepath.Join(c.dir, ".sharkconfig.json")
	run := func(extra ...string) ([]byte, string, error) {
		return c.command(t, append([]string{"--config", config, "run", "B001"}, extra...)...)
	}

	out, stderr, err := run("--workdir=" + worker)
	require.NoError(t, err, "%s\n%s", out, stderr)
	require.Equal(t, "failed", b108DecodeRunResult(t, out).Outcome)
	require.Equal(t, []string{"claude"}, c.launches(t))
	require.Equal(t, worker, c.launchCWD(t))
	prompt := b108RecordedClaudePrompt(t, c)
	assertB108ApprovedDispatchPrompt(t, prompt, approved)
	require.Contains(t, prompt, fmt.Sprintf("run shark --config '%s' --db '%s' from the parent project directory '%s'", config, c.dbPath, c.dir))
	require.Contains(t, prompt, fmt.Sprintf("assigned worker working directory '%s' (branch %q)", worker, b108OlderPlanBranch))

	assertB108InvalidBugWorkdirs(t, c, worker, run)

	out, stderr, err = run()
	require.NoError(t, err, "%s\n%s", out, stderr)
	require.Equal(t, []string{"claude", "claude"}, c.launches(t))
	require.Equal(t, c.dir, c.launchCWD(t))
	parentPrompt := b108RecordedClaudePrompt(t, c)
	assertB108ApprovedDispatchPrompt(t, parentPrompt, approved)
	require.Contains(t, parentPrompt, "source work belongs in '"+c.dir+"' (branch \"main\")")
}

func assertB108InvalidBugWorkdirs(t *testing.T, c b119CLI, worker string, run func(...string) ([]byte, string, error)) {
	t.Helper()
	b119Write(t, worker, b108DispatchPlanPath, "# Dirty, unapproved fixture\n")
	out, stderr, err := run("--workdir=" + worker)
	require.NoError(t, err, "%s\n%s", out, stderr)
	require.Contains(t, b108DecodeRunResult(t, out).Error, "active project plan changed without approval")
	foreign := t.TempDir()
	initCC044Baseline(t, foreign)
	out, stderr, err = run("--workdir=" + foreign)
	require.Error(t, err)
	for _, text := range []string{"cannot be bound", foreign, c.dir} {
		require.Contains(t, string(out)+stderr, text)
	}
	out, stderr, err = run("--worktree", "--workdir="+worker)
	require.Error(t, err)
	require.Contains(t, string(out)+stderr, "--worktree and --workdir cannot be combined")
	require.Equal(t, []string{"claude"}, c.launches(t), "dirty and invalid workdirs cannot dispatch")

}

func b108DispatchGit(t *testing.T, root string, args ...string) string {
	t.Helper()
	cmd := exec.Command("git", append([]string{"-C", root}, args...)...)
	out, err := cmd.CombinedOutput()
	require.NoError(t, err, "%s", out)
	return strings.TrimSpace(string(out))
}

func b108ApproveDispatchPlan(t *testing.T, c b119CLI, baseline string) []workercontrol.EvidenceRef {
	t.Helper()
	b119Write(t, c.dir, b108DispatchPlanPath, b108ApprovedPlan)
	commitCC044Files(t, c.dir, b108DispatchPlanPath)
	digest := fmt.Sprintf("sha256:%x", sha256.Sum256([]byte(b108ApprovedPlan)))
	const reportPath = "docs/review/B001.plan-review.md"
	report := fmt.Sprintf("plan_path: %s\nplan_sha256: %s\nIndependent fixture approval.\n", b108DispatchPlanPath, digest)
	b119Write(t, c.dir, reportPath, report)
	c.success(t, "related-docs", "add", "Plan review", reportPath, "--bug=B001")
	refs := []workercontrol.EvidenceRef{
		{Kind: "bug_repair_plan", Pointer: b108DispatchPlanPath, Summary: digest},
		{Kind: "bug_review_baseline", Pointer: baseline},
		{Kind: "plan_review_report", Pointer: reportPath, Summary: fmt.Sprintf("sha256:%x", sha256.Sum256([]byte(report)))},
	}
	body, err := json.Marshal(map[string]any{
		"kind": "final", "recommended_outcome": "pass", "evidence": refs,
		"gate_result": map[string]any{"schema_version": 1, "summary": "Fixture approval"},
	})
	require.NoError(t, err)
	b119Write(t, c.dir, "approval.json", string(body))
	session := c.claim(t, "B001")
	c.success(t, "run", "B001", "--apply-result=approval.json", "--run-id=b108-fixture-plan-review", "--session="+session)
	c.success(t, "release", "B001", "--session="+session)
	return refs[:2]
}

func b108RecordedClaudePrompt(t *testing.T, c b119CLI) string {
	t.Helper()
	args := strings.Split(readB119Artifact(t, c.recorder, "argv"), "\x00")
	index := slices.Index(args, "-p")
	require.GreaterOrEqual(t, index, 0)
	require.Less(t, index+1, len(args))
	return args[index+1]
}

func assertB108ApprovedDispatchPrompt(t *testing.T, prompt string, approved []workercontrol.EvidenceRef) {
	t.Helper()
	_, remainder, ok := strings.Cut(prompt, "entries this step requires:\n\n```json\n")
	require.True(t, ok, "dispatched prompt did not attach approved evidence")
	identities, _, ok := strings.Cut(remainder, "\n```\n")
	require.True(t, ok)
	var refs []workercontrol.EvidenceRef
	require.NoError(t, json.Unmarshal([]byte("["+identities+"]"), &refs))
	require.Equal(t, approved, refs)
	anchor := fmt.Sprintf("The following is the authoritative approved repair plan at %s (%s).", approved[0].Pointer, approved[0].Summary)
	_, section, ok := strings.Cut(prompt, anchor)
	require.True(t, ok)
	_, plan, ok := strings.Cut(section, "\n\n")
	require.True(t, ok)
	require.Equal(t, b108ApprovedPlan+"\n", plan)
	require.NotContains(t, prompt, b108OlderPlan)
}
