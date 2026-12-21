package contracts

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/jwwelbor/shark-task-manager/internal/runner"
	"github.com/jwwelbor/shark-task-manager/internal/test/researchrig"
)

func TestB119O8ApplyAndReplayDoNotLaunchWorker(t *testing.T) {
	binary := b119RecordingCLI(t)
	t.Run("direct_apply_and_completed_replay", func(t *testing.T) { checkB119ApplyAndReplay(t, binary, false) })
	t.Run("pending_replay_preserves_user_checkout", func(t *testing.T) { checkB119ApplyAndReplay(t, binary, true) })
}

func checkB119ApplyAndReplay(t *testing.T, binary string, pending bool) {
	t.Helper()
	c := newB119CLI(t, binary, b119StructuredFeatureWorkflow())
	c.recordWorkers(t, b119Result, researchrig.InvalidReport, "93")
	worker := filepath.Join(t.TempDir(), "selected")
	researchrig.Git(t, c.dir, "worktree", "add", "--detach", worker, "HEAD")
	b119Write(t, c.dir, c.report, researchrig.InvalidReport)
	b119Write(t, c.dir, "apply.json", b119Result)
	before := c.history(t)

	const runID = "b119-apply-selected"
	session := c.claim(t, researchrig.Key)
	report := researchrig.ValidReport
	if pending {
		report = researchrig.InvalidReport
	}
	b119Write(t, worker, c.report, report)
	out, stderr, err := c.command(t, "run", researchrig.Key, "--apply-result=apply.json", "--run-id="+runID, "--session="+session, "--workdir="+worker)
	if pending {
		require.Error(t, err, "%s", out)
		require.Contains(t, string(out)+stderr, "cannot advance feature "+researchrig.Key+" from research")
		require.Equal(t, before, c.history(t))
		b119Write(t, worker, c.report, researchrig.ValidReport)
	} else {
		require.NoError(t, err, "%s\n%s", out, stderr)
		requireTransition(t, out, true)
		require.Len(t, c.history(t), len(before)+1)
	}
	require.Empty(t, c.launches(t), "apply must submit zero workers")
	c.requireUserCheckoutReplay(t, worker, session, runID, pending, before)
}

func (c b119CLI) requireUserCheckoutReplay(t *testing.T, worker, session, runID string, pending bool, before []b119HistoryRow) {
	t.Helper()
	out, stderr, err := c.command(t, "run", researchrig.Key, "--apply-result=apply.json", "--run-id="+runID, "--session="+session, "--workdir="+worker)
	require.NoError(t, err, "%s\n%s", out, stderr)
	requireTransition(t, out, pending)
	require.Empty(t, c.launches(t), "replay must submit zero workers")
	after := c.history(t)
	require.Len(t, after, len(before)+1)
	require.Equal(t, "specification", after[0].NewStatus)
	require.FileExists(t, filepath.Join(worker, c.report), "replay cannot remove a user-selected checkout")
	researchrig.Git(t, worker, "rev-parse", "--show-toplevel")
}

func b119RecordingCLI(t *testing.T) string {
	t.Helper()
	if runtime.GOOS == "windows" {
		t.Skip("recording dispatcher uses a POSIX shell")
	}
	return buildSharkTC008(t)
}

type b119Attempt struct {
	provider, executable, model, effort string
	exit, input, output                 int
	cost                                *float64
}

func TestB119O8LaunchAndTranscriptMatchOriginatingAttempt(t *testing.T) {
	costPass, costFail := 0.031, 0.074
	binary := b119RecordingCLI(t)
	for _, tc := range []struct {
		name string
		b119Attempt
	}{
		{"claude_failed_cost_known", b119Attempt{"anthropic", "claude", "claude-literal-7", "medium", 7, 19, 3, &costFail}},
		{"codex_success_cost_known", b119Attempt{"codex", "codex", "codex-literal-11", "high", 0, 37, 9, &costPass}},
		{"codex_omitted_model_cost_unknown", b119Attempt{"codex", "codex", "", "", 9, 53, 14, nil}},
	} {
		t.Run(tc.name, func(t *testing.T) { checkB119Attempt(t, binary, tc.b119Attempt) })
	}
}

func checkB119Attempt(t *testing.T, binary string, a b119Attempt) {
	t.Helper()
	selectors := fmt.Sprintf("provider: %s\n", a.provider)
	if a.model != "" {
		selectors += fmt.Sprintf("    model: %s\n", a.model)
	}
	if a.effort != "" {
		selectors += fmt.Sprintf("    effort: %s\n", a.effort)
	}
	c := newB119CLI(t, binary, fmt.Sprintf(b119FeatureWorkflow, selectors))
	var next struct{ Provider, Model, Effort string }
	require.NoError(t, json.Unmarshal(c.success(t, "next", researchrig.Key), &next))
	require.Equal(t, a.provider, next.Provider)
	require.Equal(t, a.model, next.Model)
	require.Equal(t, a.effort, next.Effort, "the host caller receives workflow effort")

	c.recordWorkers(t, b119UsageEnvelope(t, a), researchrig.ValidReport, fmt.Sprint(a.exit))
	before := c.history(t)
	out, stderr, err := c.command(t, "run", researchrig.Key, "--worktree")
	require.NoError(t, err, "%s\n%s", out, stderr)
	var result runner.RunResult
	require.NoError(t, json.Unmarshal(out, &result), "%s", out)
	if a.exit == 0 {
		require.Equal(t, "paused", result.Outcome, result.Error)
		require.Equal(t, "specification", result.FinalStatus)
		require.Len(t, c.history(t), len(before)+1)
	} else {
		require.Equal(t, "failed", result.Outcome, result.Error)
		require.Equal(t, before, c.history(t))
	}
	require.DirExists(t, c.launchCWD(t), "non-force cleanup preserves worktree with uncommitted worker report")
	require.Equal(t, []string{a.executable}, c.launches(t), "exactly one provider submission")
	c.requireLaunchArguments(t, a)
	c.requireAttemptTranscript(t, a, stderr)
}

func (c b119CLI) requireLaunchArguments(t *testing.T, a b119Attempt) {
	t.Helper()
	data, err := os.ReadFile(filepath.Join(c.recorder, "argv"))
	require.NoError(t, err)
	argv := strings.Split(strings.TrimSuffix(string(data), "\x00"), "\x00")
	var options []string
	if a.executable == "codex" {
		require.Equal(t, "exec", argv[0])
		options = argv[1 : len(argv)-1]
	} else {
		require.Equal(t, "-p", argv[0])
		options = argv[2:]
	}
	flags := 0
	for i, arg := range options {
		if arg == "-m" || arg == "--model" {
			flags++
			require.Less(t, i+1, len(options))
			require.Equal(t, a.model, options[i+1])
		}
	}
	if a.model == "" {
		require.Zero(t, flags, "omitted model leaves model selection to the provider")
	} else {
		require.Equal(t, 1, flags, "literal configured model must reach the executable once")
	}
	requireEffortLaunchArguments(t, a, options)
}

func requireEffortLaunchArguments(t *testing.T, a b119Attempt, options []string) {
	t.Helper()
	require.NotContains(t, options, "--config")
	if a.effort == "" {
		require.NotContains(t, options, "--effort")
		require.NotContains(t, options, "-c", "omitted effort leaves provider effort defaults intact")
		return
	}
	wantFlag, wantVal, forbidFlag := "--effort", a.effort, "-c"
	if a.executable == "codex" {
		wantFlag, wantVal, forbidFlag = "-c", fmt.Sprintf("model_reasoning_effort=%q", a.effort), "--effort"
	}
	require.NotContains(t, options, forbidFlag)
	matches := 0
	for i := 0; i < len(options); i++ {
		if options[i] == wantFlag {
			require.Less(t, i+1, len(options), "missing value for %s in %v", wantFlag, options)
			require.Equal(t, wantVal, options[i+1], "unexpected value for %s in %v", wantFlag, options)
			matches++
		}
	}
	require.Equal(t, 1, matches, "expected %s %s once in %v", wantFlag, wantVal, options)
}

func b119UsageEnvelope(t *testing.T, a b119Attempt) string {
	t.Helper()
	payload := map[string]any{
		"outcome":    "pass",
		"usage":      map[string]int{"input_tokens": a.input, "output_tokens": a.output},
		"modelUsage": map[string]any{b119ObservedModel(a): map[string]any{}},
	}
	if a.cost != nil {
		payload["total_cost_usd"] = *a.cost
	}
	data, err := json.Marshal(payload)
	require.NoError(t, err)
	return string(data)
}

func b119ObservedModel(a b119Attempt) string {
	if a.model == "" {
		return "fixture-provider-default"
	}
	return a.model
}

func (c b119CLI) requireAttemptTranscript(t *testing.T, a b119Attempt, events string) {
	t.Helper()
	files, err := filepath.Glob(filepath.Join(c.dir, ".shark", "runs", "*", researchrig.Key, "*.log"))
	require.NoError(t, err)
	require.Len(t, files, 1)
	require.Equal(t, "1-research-"+a.provider+".log", filepath.Base(files[0]))
	data, err := os.ReadFile(files[0])
	require.NoError(t, err)
	head, tail, ok := strings.Cut(string(data), "\n---STDOUT---\n")
	require.True(t, ok, "%s", data)
	body, _, ok := strings.Cut(tail, "\n---STDERR---\n")
	require.True(t, ok, "%s", data)
	require.True(t, strings.HasPrefix(head, "COMMAND: "+a.executable+" "), "%s", head)
	require.Contains(t, head, fmt.Sprintf("\nEXIT: %d\n", a.exit))
	end := strings.LastIndex(head, "\nEXIT:")
	require.Positive(t, end)
	command := strings.TrimPrefix(head[:end], "COMMAND: ")
	rel, err := filepath.Rel(c.dir, files[0])
	require.NoError(t, err)
	requireAttemptEvents(t, events, a, command, rel)
	var receipt struct {
		Models map[string]json.RawMessage `json:"modelUsage"`
		Usage  map[string]int             `json:"usage"`
		Cost   *float64                   `json:"total_cost_usd"`
	}
	require.NoError(t, json.Unmarshal([]byte(body), &receipt))
	require.Len(t, receipt.Models, 1)
	require.Contains(t, receipt.Models, b119ObservedModel(a))
	require.Equal(t, map[string]int{"input_tokens": a.input, "output_tokens": a.output}, receipt.Usage)
	require.Equal(t, a.cost, receipt.Cost, "an absent cost stays unknown")
}

type b119StageEvent struct {
	Message    string `json:"msg"`
	RunID      string `json:"run_id"`
	Entity     string `json:"entity_key"`
	Provider   string `json:"provider"`
	Command    string `json:"command"`
	Transcript string `json:"transcript_path"`
	Phase      string `json:"phase"`
	ExitCode   int    `json:"exit_code"`
}

func parseB119StageEvents(stderr, entityKey string) (starts, finishes []b119StageEvent) {
	for _, line := range strings.Split(stderr, "\n") {
		var e b119StageEvent
		if json.Unmarshal([]byte(line), &e) != nil || e.Entity != entityKey {
			continue
		}
		switch e.Message {
		case "run.stage.dispatch":
			starts = append(starts, e)
		case "run.stage.complete", "run.stage.error":
			finishes = append(finishes, e)
		}
	}
	return starts, finishes
}

func requireAttemptEvents(t *testing.T, stderr string, a b119Attempt, command, transcript string) {
	t.Helper()
	starts, finishes := parseB119StageEvents(stderr, researchrig.Key)
	require.Len(t, starts, 1, stderr)
	require.Len(t, finishes, 1, stderr)
	require.NotEmpty(t, starts[0].RunID)
	require.Equal(t, starts[0].RunID, finishes[0].RunID)
	require.Equal(t, a.provider, starts[0].Provider)
	require.NotEmpty(t, starts[0].Command)
	require.True(t, strings.HasPrefix(command, starts[0].Command), "dispatch event records the command up to its log limit")
	require.Equal(t, transcript, finishes[0].Transcript)
	require.Equal(t, a.exit, finishes[0].ExitCode)
	if a.exit == 0 {
		require.Equal(t, "run.stage.complete", finishes[0].Message)
		require.Equal(t, a.provider, finishes[0].Provider)
		return
	}
	require.Equal(t, "run.stage.error", finishes[0].Message)
	require.Equal(t, "dispatch", finishes[0].Phase)
	require.Equal(t, command, finishes[0].Command)
}
