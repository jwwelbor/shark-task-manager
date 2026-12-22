package contracts

import (
	"bytes"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/jwwelbor/shark-task-manager/internal/runner"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const (
	b108TaskKey       = "T-E01-F01-001"
	b108FeatureKey    = "E01-F01"
	b108ActionModel   = "b108-literal-model"
	b108HarnessModel  = "b108-harness-model"
	b108PayloadMarker = "B108-R33-unique-task-payload-é"
	b108PreviewLimit  = 1024
)

const b108TaskWorkflow = `version: "1.0"
start: development
steps:
  development:
    phase: development
    action: spawn_agent
    agent: developer
    provider: openai
    model: b108-literal-model
    prompt: task/b108-native-dispatch.md
    outcomes:
      pass: completed
  completed:
    phase: done
    action: archive
    terminal: true
`

const b108CascadeWorkflow = `version: "1.0"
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

const b108SuccessfulWorkerStdout = "{\"modelUsage\":{\"b108-literal-model\":{\"input_tokens\":7}},\"total_cost_usd\":0.037}\nRECOMMENDED OUTCOME: pass\n"
const b108SuccessfulWorkerStderr = "B108 success on the worker error stream\n"

type b108DispatchScenario struct {
	stdout, stderr string
	exit           int
	capture        bool
}

var b108FailedDispatch = b108DispatchScenario{
	stdout: "12345678", stderr: "ABCDEFGH", exit: 37, capture: true,
}

func TestB108R15_02NativeDispatchHasIndependentPreviewAndErrorBudgets(t *testing.T) {
	binary := b119RecordingCLI(t)
	for _, caller := range []string{b108TaskKey, b108FeatureKey} {
		t.Run(caller, func(t *testing.T) {
			execution := recordB108NativeDispatch(t, binary, caller, b108FailedDispatch)
			assertB108NativeArguments(t, execution)
			assertB108DispatchErrorBudget(t, execution.errorEvent(t))
			assertB108Transcript(t, execution, execution.errorEvent(t), b108FailedDispatch)
		})
	}
}

func TestB108R15_01NativeDispatchCapturesOptInTranscripts(t *testing.T) {
	binary := b119RecordingCLI(t)
	for _, caller := range []string{b108TaskKey, b108FeatureKey} {
		t.Run(caller, func(t *testing.T) {
			for _, capture := range []bool{true, false} {
				t.Run(fmt.Sprintf("capture=%t", capture), func(t *testing.T) {
					verifyB108SuccessfulTranscript(t, binary, caller, capture)
				})
			}
		})
	}
}

func TestB108R15_01FailedNativeDispatchWithCaptureDisabled(t *testing.T) {
	binary := b119RecordingCLI(t)
	disabled := b108FailedDispatch
	disabled.capture = false
	for _, caller := range []string{b108TaskKey, b108FeatureKey} {
		t.Run(caller, func(t *testing.T) {
			execution := recordB108NativeDispatch(t, binary, caller, disabled)
			failure := execution.errorEvent(t)
			assertB108DispatchErrorBudget(t, failure)
			assertB108Transcript(t, execution, failure, disabled)
		})
	}
}

func verifyB108SuccessfulTranscript(t *testing.T, binary, caller string, capture bool) {
	t.Helper()
	scenario := b108DispatchScenario{
		stdout: b108SuccessfulWorkerStdout, stderr: b108SuccessfulWorkerStderr, capture: capture,
	}
	execution := recordB108NativeDispatch(t, binary, caller, scenario)
	assertB108NativeArguments(t, execution)
	complete := b108FindEvent(t, execution.stderr, "run.stage.complete", b108TaskKey)
	require.Equal(t, execution.runID, complete["run_id"])
	require.Equal(t, "development", complete["status"])
	require.Equal(t, "completed", complete["next_status"])
	require.Equal(t, float64(0), complete["exit_code"])
	require.NotContains(t, complete, "stdout")
	assertB108Transcript(t, execution, complete, scenario)
}

type b108NativeExecution struct {
	root, workerDir, runID, stderr, expectedInstruction string
	argv                                                []string
	dispatch                                            map[string]any
}

func recordB108NativeDispatch(t *testing.T, binary, caller string, scenario b108DispatchScenario) b108NativeExecution {
	t.Helper()
	c := newB119CLIWithStatus(t, binary, b108CascadeWorkflow, "active")
	b119Write(t, c.dir, ".sharkconfig.json", fmt.Sprintf(`{"workflow_config":"shark-data/workflow","observability":{"enabled":true,"capture_agent_transcripts":%t,"log_truncate_bytes":4}}`, scenario.capture))
	b108ConfigureNativeTask(t, c)
	before := b108AssembleExpectedInstruction(t, c)
	b108RecordNativeWorker(t, c, scenario)
	workerDir, err := filepath.EvalSymlinks(t.TempDir())
	require.NoError(t, err)

	out, stderr, err := c.command(t, "run", caller, "--workdir", workerDir, "--harness-model", b108HarnessModel)
	require.NoError(t, err, "%s\n%s", out, stderr)
	assertB108RunResult(t, c, b108DecodeRunResult(t, out), caller, scenario.exit)
	require.Equal(t, []string{"codex"}, c.launches(t))
	require.Equal(t, workerDir, c.launchCWD(t))
	require.NotEqual(t, c.dir, workerDir)
	argv := strings.Split(strings.TrimSuffix(readB119Artifact(t, c.recorder, "argv"), "\x00"), "\x00")
	require.Len(t, argv, 7)
	require.Equal(t, []string{"exec", "-m", b108ActionModel, "-s", "workspace-write", "--skip-git-repo-check"}, argv[:6])

	runID := assertB108LifecycleEvents(t, c.dir, stderr, caller, workerDir, scenario.exit != 0)
	dispatch := b108FindEvent(t, stderr, "run.stage.dispatch", b108TaskKey)
	require.Equal(t, runID, dispatch["run_id"])
	require.Equal(t, "development", dispatch["status"])
	require.Equal(t, "openai", dispatch["provider"])
	return b108NativeExecution{
		root: c.dir, workerDir: workerDir, runID: runID, stderr: stderr, argv: argv, expectedInstruction: before, dispatch: dispatch,
	}
}

func b108ConfigureNativeTask(t *testing.T, c b119CLI) {
	t.Helper()
	b119Write(t, c.dir, "shark-data/workflow/task.yaml", b108TaskWorkflow)
	b119Write(t, c.dir, "shark-data/prompts/task/b108-native-dispatch.md", "Perform the test task and report the outcome.\n"+b108PayloadMarker+"\n")
	c.success(t, "task", "create", "E01", "F01", "B108 recording task")
	c.success(t, "status", "set", b108TaskKey, "development", "--force", "--reason=isolated fixture")
}

func assertB108LifecycleEvents(t *testing.T, root, stderr, caller, workerDir string, failed bool) string {
	t.Helper()
	start := b108FindEvent(t, stderr, "run.start", caller)
	end := b108FindEvent(t, stderr, "run.end", caller)
	runID, ok := start["run_id"].(string)
	require.True(t, ok)
	require.NotEmpty(t, runID)
	require.Equal(t, runID, end["run_id"])
	require.Equal(t, workerDir, start["worktree_path"])
	require.Equal(t, "run", start["command"])
	require.Equal(t, []any{caller}, start["args"])
	require.Equal(t, false, start["dry_run"])
	require.Equal(t, false, start["worktree"])
	outcome := "completed"
	if failed {
		outcome = "failed"
		require.NotEmpty(t, end["error"])
		if caller == b108FeatureKey {
			aggregate := b108FindEvent(t, stderr, "run.stage.error", caller)
			require.Equal(t, runID, aggregate["run_id"])
			require.Equal(t, "cascade_child", aggregate["phase"])
		}
	}
	require.Equal(t, outcome, end["outcome"])
	assertB108LivenessResult(t, root, runID, caller, outcome, end["final_status"].(string), stderr)
	return runID
}

func assertB108LivenessResult(t *testing.T, root, runID, key, outcome, status, stderr string) {
	t.Helper()
	log, err := os.ReadFile(filepath.Join(root, ".shark", "runs", runID, "run.log"))
	require.NoError(t, err)
	require.NotContains(t, stderr, "  run_end  ")
	require.Equal(t, 1, strings.Count(string(log), "  run_end  "))
	require.Contains(t, string(log), "  run_end  "+key+"  outcome="+outcome+" final_status="+status)
}

func assertB108RunResult(t *testing.T, c b119CLI, result runner.RunResult, caller string, exit int) {
	t.Helper()
	require.Equal(t, caller, result.EntityKey)
	if exit != 0 {
		require.Equal(t, "failed", result.Outcome)
		require.Contains(t, result.Error, "37")
		return
	}
	require.Equal(t, "completed", result.Outcome)
	var task struct{ Status string }
	require.NoError(t, json.Unmarshal(c.success(t, "get", b108TaskKey), &task))
	require.Equal(t, "completed", task.Status)
}

// Keyed next uses the shared production task prompt assembly before the
// worker exists. The fixture uses literal task content and the same harness
// flags at both boundaries, so the expected bytes are independent of argv.
func b108AssembleExpectedInstruction(t *testing.T, c b119CLI) string {
	t.Helper()
	var next struct {
		Prompt       string
		PromptDigest string `json:"prompt_sha256"`
	}
	require.NoError(t, json.Unmarshal(c.success(t, "next", b108TaskKey, "--harness-model", b108HarnessModel), &next))
	require.Contains(t, next.Prompt, "PARENT LOOP OWNERSHIP CONTRACT:")
	require.Greater(t, strings.Index(next.Prompt, b108PayloadMarker), b108PreviewLimit)
	require.Equal(t, fmt.Sprintf("%x", sha256.Sum256([]byte(next.Prompt))), next.PromptDigest)
	return next.Prompt
}

func assertB108NativeArguments(t *testing.T, execution b108NativeExecution) {
	t.Helper()
	preview := b108NativeCommandPrefix(t, append([]string{"codex"}, execution.argv...))
	require.Equal(t, preview, execution.dispatch["command"], "exact UTF-8 native dispatch preview from recorded argv")
	require.Equal(t, true, execution.dispatch["truncated"])
	require.True(t, utf8.ValidString(preview))
	require.LessOrEqual(t, len(preview), b108PreviewLimit)
	t.Logf("run %s preview matches at %d bytes before the full-instruction check", execution.runID, len(preview))

	instruction := execution.argv[6]
	expectedDigest := sha256.Sum256([]byte(execution.expectedInstruction))
	actualDigest := sha256.Sum256([]byte(instruction))
	assert.Equal(t, len(execution.expectedInstruction), len(instruction), "complete native worker instruction length")
	assert.Equal(t, expectedDigest, actualDigest, "complete native worker instruction SHA-256")
	assert.True(t, bytes.Equal([]byte(execution.expectedInstruction), []byte(instruction)), "complete native worker instruction bytes")
	assert.Greater(t, strings.Index(instruction, b108PayloadMarker), b108PreviewLimit, "native task marker beyond preview")
}

var b108UnquotedShellWord = regexp.MustCompile(`^[A-Za-z0-9_/.=:@+,-]+$`)

// Build the POSIX representation from the independently recorded executable
// arguments. The preview builder under test does not supply the expectation.
func b108NativeCommandPrefix(t *testing.T, argv []string) string {
	t.Helper()
	words := make([]string, 0, len(argv))
	for _, arg := range argv {
		if b108UnquotedShellWord.MatchString(arg) {
			words = append(words, arg)
		} else {
			words = append(words, "'"+strings.Join(strings.Split(arg, "'"), `'\''`)+"'")
		}
	}
	command := strings.Join(words, " ")
	require.True(t, utf8.ValidString(command))
	require.Greater(t, len(command), b108PreviewLimit)
	preview := command[:b108PreviewLimit]
	for !utf8.ValidString(preview) {
		preview = preview[:len(preview)-1]
	}
	return preview
}

func (e b108NativeExecution) errorEvent(t *testing.T) map[string]any {
	t.Helper()
	failure := b108FindEvent(t, e.stderr, "run.stage.error", b108TaskKey)
	require.Equal(t, e.runID, failure["run_id"])
	require.Equal(t, "development", failure["status"])
	require.Equal(t, "ERROR", failure["level"])
	require.Equal(t, "dispatch", failure["phase"])
	require.Equal(t, float64(37), failure["exit_code"])
	return failure
}

func assertB108DispatchErrorBudget(t *testing.T, failure map[string]any) {
	t.Helper()
	assert.Equal(t, "ABCD", failure["stderr"], "configured stderr prefix")
	assert.Equal(t, "5678", failure["stdout_tail"], "configured stdout tail")
	assert.Equal(t, true, failure["truncated"], "error stream truncation flag")
}

func assertB108Transcript(t *testing.T, e b108NativeExecution, event map[string]any, scenario b108DispatchScenario) {
	t.Helper()
	path := filepath.Join(".shark", "runs", e.runID, b108TaskKey, "1-development-openai.log")
	if !scenario.capture {
		require.NotContains(t, event, "transcript_path")
		require.NoFileExists(t, filepath.Join(e.root, path))
		assertB108NoTranscriptArtifacts(t, e.root, e.runID)
		assertB108NoTranscriptArtifacts(t, e.workerDir, e.runID)
		return
	}
	require.Equal(t, path, event["transcript_path"])
	data, err := os.ReadFile(filepath.Join(e.root, path))
	require.NoError(t, err)
	_, streams, found := strings.Cut(string(data), "\n---STDOUT---\n")
	require.True(t, found, "transcript must contain the stdout section")
	stdout, stderr, found := strings.Cut(streams, "\n---STDERR---\n")
	require.True(t, found, "transcript must contain the stderr section")
	require.Equal(t, scenario.stdout, stdout)
	require.Equal(t, scenario.stderr, stderr)
	t.Logf("run %s retained the exact worker stdout and stderr in the project transcript", e.runID)
}

// The only file these isolated runs may retain with transcript capture off
// is the liveness run.log. Check both roots so a differently named artifact
// or a write relative to the worker directory cannot escape the assertion.
func assertB108NoTranscriptArtifacts(t *testing.T, root, runID string) {
	t.Helper()
	runDir := filepath.Join(root, ".shark", "runs", runID)
	livenessLog := filepath.Join(runDir, "run.log")
	err := filepath.WalkDir(runDir, func(path string, entry fs.DirEntry, err error) error {
		if path == runDir && os.IsNotExist(err) {
			return nil
		}
		if err != nil {
			return err
		}
		if !entry.IsDir() {
			require.Equal(t, livenessLog, path, "unexpected file when transcript capture is disabled")
		}
		return nil
	})
	require.NoError(t, err)
}

func b108RecordNativeWorker(t *testing.T, c b119CLI, scenario b108DispatchScenario) {
	t.Helper()
	t.Setenv("B108_WORKER_STDOUT", scenario.stdout)
	t.Setenv("B108_WORKER_STDERR", scenario.stderr)
	t.Setenv("B108_WORKER_EXIT", fmt.Sprint(scenario.exit))
	const script = `#!/bin/sh
set -eu
printf '%s\n' "${0##*/}" >> "$B119_LAUNCH_DIR/providers"
pwd -P > "$B119_LAUNCH_DIR/cwd"
printf '%s\000' "$@" > "$B119_LAUNCH_DIR/argv"
printf '%s' "$B108_WORKER_STDERR" >&2
printf '%s' "$B108_WORKER_STDOUT"
exit "$B108_WORKER_EXIT"
`
	for _, name := range []string{"claude", "codex"} {
		require.NoError(t, os.WriteFile(filepath.Join(c.recorder, name), []byte(script), 0o700))
	}
}

func b108FindEvent(t *testing.T, stderr, msg, key string) map[string]any {
	t.Helper()
	var match map[string]any
	for _, line := range strings.Split(stderr, "\n") {
		var event map[string]any
		if json.Unmarshal([]byte(line), &event) != nil || event["msg"] != msg || event["entity_key"] != key {
			continue
		}
		require.Nil(t, match, "duplicate %s %s", msg, key)
		match = event
	}
	require.NotNil(t, match, "%s for %s missing: %s", msg, key, stderr)
	return match
}
