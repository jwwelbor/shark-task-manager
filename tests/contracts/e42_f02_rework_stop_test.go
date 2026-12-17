package contracts

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

// E42-F02 T002 live CLI contracts. Each case runs the real `shark run` against
// a real SQLite project whose task workflow is a bounded gate loop, so the
// pause decision is observed at the production entrypoint.

// reworkStopWorkflow is a task workflow with two gate steps. review fails back
// to development (a rework that keeps the goal); replan, investigate and fail
// exercise goal-phase routes. {{LIMIT}} and {{STEP_LIMIT}} inject rework_limit.
const reworkStopWorkflow = `version: "1.0"
start: draft
{{LIMIT}}steps:
  draft:
    phase: planning
    action: advance_status
    outcomes: {pass: development, fail: draft, blocked: on_hold}
  plan_gate:
    phase: planning
    action: spawn_agent
    agent: developer
    prompt: task/development.md
    result_contract: gate_result_v1
    outcomes: {pass: development, fail: draft, blocked: on_hold}
    outcome_roles: {pass: success, fail: route_rework, blocked: blocked}
  investigate:
    phase: research
    action: spawn_agent
    agent: developer
    prompt: task/development.md
    result_contract: gate_result_v1
    outcomes: {pass: development, fail: draft, blocked: on_hold}
    outcome_roles: {pass: success, fail: route_rework, blocked: blocked}
  development:
    phase: development
    action: spawn_agent
    agent: developer
    prompt: task/development.md
    result_contract: gate_result_v1
    outcomes: {pass: review, fail: development, replan: draft, research: investigate, blocked: on_hold}
    outcome_roles: {pass: success, fail: route_rework, replan: route_rework, research: success, blocked: blocked}
  review:
    phase: review
    action: spawn_agent
    agent: developer
    prompt: task/development.md
    result_contract: gate_result_v1
{{STEP_LIMIT}}    outcomes: {pass: completed, fail: development, blocked: on_hold}
    outcome_roles: {pass: success, fail: route_rework, blocked: blocked}
  on_hold:
    phase: paused
    action: pause
    parking: true
  completed:
    phase: done
    progress_weight: 1.0
    terminal: true
`

type reworkStopFixture struct{ project, db, binary, workerDir, calls, replies, key string }

// reworkStopEntity is one entity kind the fixture can drive through the loop.
// work names the step review fails back to; the bug fixture avoids the
// shipped bug gate names, whose own evidence rules are out of scope here.
type reworkStopEntity struct{ workflowFile, key, work string }

var (
	reworkStopTask     = reworkStopEntity{"task.yaml", "E01-F01-001", "development"}
	reworkStopBug      = reworkStopEntity{"bug.yaml", "B001", "fixing"}
	reworkStopTechDebt = reworkStopEntity{"tech-debt.yaml", "TD-001", "development"}
)

func buildReworkStopBinary(t *testing.T) string {
	t.Helper()
	if runtime.GOOS == "windows" {
		t.Skip("fixture worker uses POSIX shell")
	}
	repo, err := filepath.Abs(filepath.Join("..", ".."))
	require.NoError(t, err)
	binary := filepath.Join(t.TempDir(), "shark")
	build := exec.Command("go", "build", "-buildvcs=false", "-o", binary, "./cmd/shark")
	build.Dir = repo
	out, err := build.CombinedOutput()
	require.NoError(t, err, string(out))
	return binary
}

// newReworkStopFixture creates a project whose task E01-F01-001 sits at start,
// under a workflow with the given workflow and review-step rework_limit lines.
func newReworkStopFixture(t *testing.T, binary, start, workflowLimit, stepLimit string) reworkStopFixture {
	t.Helper()
	return newReworkStopEntityFixture(t, binary, reworkStopTask, start, workflowLimit, stepLimit)
}

// newReworkStopEntityFixture is newReworkStopFixture for any entity kind; the
// project holds one task, one bug and one tech-debt item.
func newReworkStopEntityFixture(t *testing.T, binary string, entity reworkStopEntity, start, workflowLimit, stepLimit string) reworkStopFixture {
	t.Helper()
	f := reworkStopFixture{project: t.TempDir(), binary: binary, workerDir: t.TempDir(), key: entity.key}
	f.db = filepath.Join(f.project, "fixture.db")
	f.calls = filepath.Join(f.workerDir, "calls")
	f.replies = filepath.Join(f.workerDir, "replies")
	initCC044Baseline(t, f.project)
	for _, args := range [][]string{{"admin", "init", "--non-interactive"}, {"admin", "install-shark-data"}, {"epic", "create", "Fixture"}, {"feature", "create", "E01", "Fixture"}, {"task", "create", "E01-F01", "Fixture"}, {"create", "bug", "Fixture bug"}, {"create", "tech-debt", "Fixture debt"}} {
		f.shark(t, args...)
	}
	yaml := strings.Replace(reworkStopWorkflow, "{{LIMIT}}", workflowLimit, 1)
	yaml = strings.Replace(yaml, "{{STEP_LIMIT}}", stepLimit, 1)
	yaml = strings.ReplaceAll(strings.ReplaceAll(yaml, "development", entity.work), "phase: "+entity.work, "phase: development")
	yaml = strings.ReplaceAll(yaml, "task/"+entity.work+".md", "task/development.md")
	path := filepath.Join(f.project, "shark-data", "workflow", entity.workflowFile)
	require.NoError(t, os.WriteFile(path, []byte(yaml), 0o600))
	f.shark(t, "status", "set", f.key, start, "--force", "--reason", "fixture setup")
	script := "#!/bin/sh\nset -eu\nprintf 'call\\n' >> \"$E42F02_CALLS\"\nn=$(wc -l < \"$E42F02_CALLS\")\nsed -n \"${n}p\" \"$E42F02_REPLIES\"\n"
	b106WriteWorker(t, filepath.Join(f.workerDir, "claude"), script)
	t.Setenv("E42F02_CALLS", f.calls)
	t.Setenv("E42F02_REPLIES", f.replies)
	return f
}

func (f reworkStopFixture) shark(t *testing.T, args ...string) []byte {
	t.Helper()
	cmd := exec.Command(f.binary, append(args, "--db", f.db, "--json")...)
	cmd.Dir = f.project
	out, err := cmd.CombinedOutput()
	require.NoError(t, err, string(out))
	return out
}

type reworkStopRun struct {
	Outcome     string `json:"outcome"`
	FinalStatus string `json:"final_status"`
	PauseReason string `json:"pause_reason"`
	Error       string `json:"error"`
	Calls       int
}

// run scripts the worker with replies, runs the task once and reports the result.
func (f reworkStopFixture) run(t *testing.T, replies ...string) reworkStopRun {
	t.Helper()
	require.NoError(t, os.WriteFile(f.replies, []byte(strings.Join(replies, "\n")+"\n"), 0o600))
	require.NoError(t, os.WriteFile(f.calls, nil, 0o600))
	ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, f.binary, "run", f.key, "--db", f.db, "--json")
	cmd.Dir = f.project
	cmd.Env = append(os.Environ(), "PATH="+f.workerDir+string(os.PathListSeparator)+os.Getenv("PATH"))
	out, err := cmd.Output()
	require.NoError(t, err, "stderr: %s", stderrB116(err))
	var result reworkStopRun
	require.NoError(t, json.Unmarshal(out, &result), string(out))
	calls, err := os.ReadFile(f.calls)
	require.NoError(t, err)
	result.Calls = strings.Count(string(calls), "call\n")
	return result
}

// gateReply is one gate_result_v1 envelope with the given open blockers.
func gateReply(outcome string, blockers ...string) string {
	findings := make([]string, 0, len(blockers))
	for _, b := range blockers {
		findings = append(findings, fmt.Sprintf(`{"severity":"blocker","class_key":"%s","class_statement":"%s is open","fingerprint":"%s","disposition":"open"}`, b, b, b))
	}
	return fmt.Sprintf(`{"kind":"final","recommended_outcome":"%s","evidence":[{"kind":"test","pointer":"proof.txt","summary":"proof"}],"gate_result":{"schema_version":1,"summary":"%s","findings":[%s]}}`, outcome, outcome, strings.Join(findings, ","))
}

// gateReplyWithNonBlockers returns a gate_result_v1 envelope carrying open
// blockers alongside open non-blocker findings.
func gateReplyWithNonBlockers(outcome string, blockers, nonBlockers []string) string {
	findings := make([]string, 0, len(blockers)+len(nonBlockers))
	for _, b := range blockers {
		findings = append(findings, fmt.Sprintf(`{"severity":"blocker","class_key":"%s","class_statement":"%s is open","fingerprint":"%s","disposition":"open"}`, b, b, b))
	}
	for _, nb := range nonBlockers {
		findings = append(findings, fmt.Sprintf(`{"severity":"non-blocker","class_key":"%s","class_statement":"%s note","fingerprint":"%s","disposition":"open"}`, nb, nb, nb))
	}
	return fmt.Sprintf(`{"kind":"final","recommended_outcome":"%s","evidence":[{"kind":"test","pointer":"proof.txt","summary":"proof"}],"gate_result":{"schema_version":1,"summary":"%s","findings":[%s]}}`, outcome, outcome, strings.Join(findings, ","))
}

// TestTD264_ReworkStopUsesEntityNotesAndExcludesNonBlockers verifies that:
//  1. Removing .shark/runs/ from disk does not prevent rework_stop evaluation.
//  2. Open non-blocker findings do not enter the blocker set or cause false
//     no_progress pauses when prior blockers are eliminated.
func TestTD264_ReworkStopUsesEntityNotesAndExcludesNonBlockers(t *testing.T) {
	binary := buildReworkStopBinary(t)
	f := newReworkStopEntityFixture(t, binary, reworkStopBug, "review", "", "")

	// Round 1: fail with 2 blockers + 1 non-blocker, then development passes.
	// Round 2: fail with 1 remaining blocker + 2 new non-blockers -> progress continues.
	// Round 3: fail with identical remaining blocker + a different non-blocker -> no_progress pause.
	got := f.run(t,
		gateReplyWithNonBlockers("fail", []string{"blocker-a", "blocker-b"}, []string{"nb-1"}),
		gateReply("pass"),
		gateReplyWithNonBlockers("fail", []string{"blocker-a"}, []string{"nb-2", "nb-3"}),
		gateReply("pass"),
		gateReplyWithNonBlockers("fail", []string{"blocker-a"}, []string{"nb-4"}),
	)
	require.Equal(t, reworkStopRun{Outcome: "paused", FinalStatus: reworkStopBug.work, PauseReason: "no_progress", Calls: 5}, got)

	// Verify rework_stop computes identically from entity_notes even after .shark/runs/ is removed.
	before := f.next(t)
	require.Equal(t, "pause", before.Action)
	require.NotNil(t, before.ReworkStop)
	require.Equal(t, []string{"blocker-a"}, before.ReworkStop.CurrentBlockers)
	require.Equal(t, []string{"blocker-a"}, before.ReworkStop.PriorBlockers)

	require.NoError(t, os.RemoveAll(filepath.Join(f.project, ".shark", "runs")))

	after := f.next(t)
	require.Equal(t, before, after, "rework_stop must compute identically from entity_notes without .shark/runs/")
}

// TestTC003GoalPhaseChangePausesRework pins AC-003: a rework route that leaves
// a non-planning phase for a planning or research phase pauses before the
// next launch; forward routes and planning/research sources do not.
func TestTC003GoalPhaseChangePausesRework(t *testing.T) {
	binary := buildReworkStopBinary(t)
	t.Run("TC-003 rework from development into planning pauses", func(t *testing.T) {
		f := newReworkStopFixture(t, binary, "development", "", "")
		got := f.run(t, gateReply("replan", "goal-a"), gateReply("pass"))
		require.Equal(t, reworkStopRun{Outcome: "paused", FinalStatus: "draft", PauseReason: "goal_phase_change", Calls: 1}, got)
	})
	t.Run("TC-003 success route into research continues", func(t *testing.T) {
		f := newReworkStopFixture(t, binary, "development", "", "")
		got := f.run(t, gateReply("research"), gateReply("blocked"))
		require.Equal(t, 2, got.Calls, "a forward route into research keeps dispatching")
		require.NotEqual(t, "goal_phase_change", got.PauseReason)
		require.Equal(t, "investigate", got.FinalStatus, "the blocked role holds the research step in place")
	})
	t.Run("TC-003 planning to planning rework continues", func(t *testing.T) {
		f := newReworkStopFixture(t, binary, "plan_gate", "", "")
		got := f.run(t, gateReply("fail", "plan-a"), gateReply("blocked"))
		require.Equal(t, 2, got.Calls, "planning-phase rework into planning keeps the goal")
		require.NotEqual(t, "goal_phase_change", got.PauseReason)
	})
	t.Run("TC-003 research source rework is exempt", func(t *testing.T) {
		f := newReworkStopFixture(t, binary, "investigate", "", "")
		got := f.run(t, gateReply("fail", "research-a"), gateReply("blocked"))
		require.Equal(t, 2, got.Calls, "research-phase rework into planning keeps the goal")
		require.NotEqual(t, "goal_phase_change", got.PauseReason)
	})
}

func TestTC003MissingGoalPhaseMetadataPausesAsUnknownEvidence(t *testing.T) {
	binary := buildReworkStopBinary(t)
	for _, tc := range []struct{ name, step string }{
		{name: "missing source phase", step: "  development:\n    phase: development\n"},
		{name: "missing target phase", step: "  draft:\n    phase: planning\n"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newReworkStopFixture(t, binary, "development", "", "")
			path := filepath.Join(f.project, "shark-data", "workflow", "task.yaml")
			content, err := os.ReadFile(path)
			require.NoError(t, err)
			require.Contains(t, string(content), tc.step)
			require.NoError(t, os.WriteFile(path, []byte(strings.Replace(string(content), tc.step, strings.Split(tc.step, "\n")[0]+"\n", 1)), 0o600))
			got := f.run(t, gateReply("replan", "goal-a"), gateReply("pass"))
			require.Equal(t, reworkStopRun{Outcome: "paused", FinalStatus: "draft", PauseReason: "unknown_evidence", Calls: 1}, got)
		})
	}
}

// shrinkingReviewLoop scripts fails review failures whose open blocker sets are
// nested, nonempty and strictly shrinking, each followed by a development pass,
// so only the ceiling (never no-progress) can stop the loop.
func shrinkingReviewLoop(fails int) []string {
	replies := make([]string, 0, 2*fails)
	for i := 0; i < fails; i++ {
		blockers := make([]string, 0, fails-i)
		for b := 0; b < fails-i; b++ {
			blockers = append(blockers, fmt.Sprintf("blocker-%d", b))
		}
		replies = append(replies, gateReply("fail", blockers...), gateReply("pass"))
	}
	return replies
}

// TestTC004ReworkLimitPausesBeforeLaunchNPlusOne pins AC-004: with a ceiling of
// N the run launches N reworks and pauses as rework_limit before launch N+1,
// even though every result made progress.
func TestTC004ReworkLimitPausesBeforeLaunchNPlusOne(t *testing.T) {
	binary := buildReworkStopBinary(t)
	cases := []struct {
		name, workflowLimit, stepLimit string
		limit                          int
	}{
		{"TC-004 default ceiling is three", "", "", 3},
		{"TC-004 workflow ceiling of two", "rework_limit: 2\n", "", 2},
		{"TC-004 step ceiling overrides workflow", "rework_limit: 5\n", "    rework_limit: 1\n", 1},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			f := newReworkStopFixture(t, binary, "review", tc.workflowLimit, tc.stepLimit)
			got := f.run(t, shrinkingReviewLoop(tc.limit+2)...)
			want := reworkStopRun{Outcome: "paused", FinalStatus: "development", PauseReason: "rework_limit", Calls: 2*tc.limit + 1}
			require.Equal(t, want, got, "N=%d allows N reworks then pauses before launch N+1", tc.limit)
		})
	}
	t.Run("TC-004 N-1 and N reworks do not pause", func(t *testing.T) {
		for _, fails := range []int{1, 2} {
			f := newReworkStopFixture(t, binary, "review", "rework_limit: 2\n", "")
			replies := append(shrinkingReviewLoop(fails), gateReply("pass"))
			got := f.run(t, replies...)
			require.Equal(t, reworkStopRun{Outcome: "completed", FinalStatus: "completed", Calls: 2*fails + 1}, got, "%d reworks are within a ceiling of 2", fails)
		}
	})
	t.Run("TC-004 new blocker identity pauses as no_progress below the ceiling", func(t *testing.T) {
		f := newReworkStopFixture(t, binary, "review", "rework_limit: 5\n", "")
		got := f.run(t, gateReply("fail", "a", "b"), gateReply("pass"), gateReply("fail", "c"), gateReply("pass"))
		require.Equal(t, reworkStopRun{Outcome: "paused", FinalStatus: "development", PauseReason: "no_progress", Calls: 3}, got)
	})
	t.Run("TC-004 invalid ceiling fails closed at runtime", func(t *testing.T) {
		f := newReworkStopFixture(t, binary, "review", "rework_limit: 0\n", "")
		got := f.run(t, shrinkingReviewLoop(3)...)
		require.Equal(t, reworkStopRun{Outcome: "paused", FinalStatus: "development", PauseReason: "unknown_evidence", Calls: 1}, got,
			"an invalid ceiling is unknown evidence: no further launch, and the same decision next reports")
	})
}

// TestTC004WorkflowValidateRejectsInvalidReworkLimit pins that the real
// `shark admin workflow validate` reports a non-positive rework_limit even
// though the loader keeps the file and the runtime fails closed on it.
func TestTC004WorkflowValidateRejectsInvalidReworkLimit(t *testing.T) {
	binary := buildReworkStopBinary(t)
	for _, tc := range []struct{ name, workflowLimit, stepLimit string }{
		{"TC-004 workflow scope zero", "rework_limit: 0\n", ""},
		{"TC-004 step scope negative", "", "    rework_limit: -2\n"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newReworkStopFixture(t, binary, "review", tc.workflowLimit, tc.stepLimit)
			cmd := exec.Command(f.binary, "admin", "workflow", "validate", "--db", f.db)
			cmd.Dir = f.project
			out, err := cmd.CombinedOutput()
			require.Error(t, err, string(out))
			require.Contains(t, string(out), "rework_limit")
		})
	}
	t.Run("TC-004 positive limits validate", func(t *testing.T) {
		f := newReworkStopFixture(t, binary, "review", "rework_limit: 4\n", "    rework_limit: 2\n")
		cmd := exec.Command(f.binary, "admin", "workflow", "validate", "--db", f.db)
		cmd.Dir = f.project
		out, err := cmd.CombinedOutput()
		require.NoError(t, err, string(out))
	})
}
