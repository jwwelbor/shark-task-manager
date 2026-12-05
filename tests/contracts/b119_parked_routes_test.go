package contracts

import (
	"encoding/json"
	"fmt"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/jwwelbor/shark-task-manager/internal/runner"
	"github.com/jwwelbor/shark-task-manager/internal/test/researchrig"
)

const b119ParkedWorkflow = `version: "1.0"
start: discovery
steps:
  discovery:
    phase: research
    action: %s
    agent: researcher
    provider: codex
    prompt: feature/research.md
    %soutcomes: {pass: design, fail: assess, blocked: shelved}
  shelved:
    phase: paused
    parking: true
    action: %s
    agent: researcher
    provider: codex
    prompt: feature/research.md
    %soutcomes: {pass: design, fail: assess, resume: discovery, illegal: unrelated}
  design:
    phase: specification
    action: pause
    outcomes: {pass: done, fail: discovery, blocked: shelved}
  assess:
    phase: assessment
    action: pause
    outcomes: {pass: discovery, fail: assess, blocked: shelved}
  unrelated:
    phase: planning
    action: pause
    outcomes: {pass: done, fail: discovery, blocked: shelved}
  done:
    phase: done
    terminal: true
`

const b119ParkedRoles = "result_contract: gate_result_v1\n    outcome_roles: {pass: success, fail: route_rework, %s}\n    "

type b119ParkedCase struct {
	name, source, outcome, target string
	worker, parent, wantError     string
}

func b119ParkedCases() []b119ParkedCase {
	valid, invalid := researchrig.ValidReport, researchrig.InvalidReport
	reportFailure := "cannot advance feature E01-F01 from research"
	return []b119ParkedCase{
		{"direct_worker_valid", "discovery", "pass", "design", valid, invalid, ""},
		{"direct_worker_invalid", "discovery", "pass", "design", invalid, valid, reportFailure},
		{"direct_exempt_fail", "discovery", "fail", "assess", "", "", ""},
		{"direct_exempt_park", "discovery", "blocked", "shelved", "", "", ""},
		{"parked_worker_valid", "shelved", "pass", "design", valid, invalid, ""},
		{"parked_worker_invalid", "shelved", "pass", "design", invalid, valid, reportFailure},
		{"parked_exempt_fail", "shelved", "fail", "assess", "", "", ""},
		{"parked_resume_to_origin", "shelved", "resume", "discovery", "", "", ""},
		{"parked_illegal", "shelved", "illegal", "unrelated", valid, valid, "parking exit not allowed"},
	}
}

func TestB119O5ConfiguredDirectAndParkedResults(t *testing.T) {
	binary := b119RecordingCLI(t)
	for _, caller := range []string{"legacy", "structured", "apply"} {
		t.Run(caller, func(t *testing.T) {
			for _, tc := range b119ParkedCases() {
				t.Run(tc.name, func(t *testing.T) { checkB119ParkedResult(t, binary, caller, tc) })
			}
		})
	}
}

func checkB119ParkedResult(t *testing.T, binary, caller string, tc b119ParkedCase) {
	t.Helper()
	direct, parked := "", ""
	payload := "RECOMMENDED OUTCOME: " + tc.outcome
	if caller != "legacy" {
		direct = fmt.Sprintf(b119ParkedRoles, "blocked: route_rework")
		parked = fmt.Sprintf(b119ParkedRoles, "resume: success, illegal: success")
		payload = strings.Replace(b119Result, `"pass"`, fmt.Sprintf("%q", tc.outcome), 1)
	}
	discoveryAction, parkingAction := "spawn_agent", "pause"
	if tc.source == "shelved" {
		discoveryAction, parkingAction = "pause", "spawn_agent"
	}
	config := fmt.Sprintf(b119ParkedWorkflow, discoveryAction, direct, parkingAction, parked)
	c := newB119CLIWithStatus(t, binary, config, "discovery")
	worker := filepath.Join(t.TempDir(), "worker")
	researchrig.Git(t, c.dir, "worktree", "add", "--detach", worker, "HEAD")
	c.recordWorkers(t, payload, "", "0")
	if tc.source == "shelved" {
		c.success(t, "status", "set", researchrig.Key, "shelved")
	}
	c.requireFeatureStatus(t, tc.source)
	before := c.history(t)
	if tc.parent != "" {
		b119Write(t, c.dir, c.report, tc.parent)
	}
	if tc.worker != "" {
		b119Write(t, worker, c.report, tc.worker)
	}
	resultErr := b119ApplyParkedResult(t, c, worker, caller, payload)
	if tc.wantError != "" {
		want := tc.wantError
		if caller == "structured" && strings.Contains(want, "from research") {
			want = "research transition failed"
		}
		require.Contains(t, resultErr, want)
		c.requireFeatureStatus(t, tc.source)
		require.Equal(t, before, c.history(t))
		return
	}
	require.Empty(t, resultErr)
	c.requireFeatureStatus(t, tc.target)
	after := c.history(t)
	require.Len(t, after, len(before)+1)
	require.Equal(t, tc.source, after[0].OldStatus)
	require.Equal(t, tc.target, after[0].NewStatus)
}

func b119ApplyParkedResult(t *testing.T, c b119CLI, worker, caller, payload string) string {
	t.Helper()
	if caller == "apply" {
		b119Write(t, c.dir, "apply.json", payload)
		out, stderr, err := c.applyResearch(t, c.claim(t, researchrig.Key), worker)
		require.Empty(t, c.launches(t))
		if err != nil {
			return string(out) + stderr
		}
		return ""
	}
	out, stderr, err := c.command(t, "run", researchrig.Key, "--workdir="+worker)
	require.NoError(t, err, "%s\n%s", out, stderr)
	var result runner.RunResult
	require.NoError(t, json.Unmarshal(out, &result), "%s", out)
	require.Equal(t, []string{"codex"}, c.launches(t))
	return result.Error
}
