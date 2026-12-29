package runner

import (
	"context"
	"errors"
	"fmt"
	"math"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/jwwelbor/shark-task-manager/internal/models"
	"github.com/jwwelbor/shark-task-manager/internal/routing"
)

type failureCase struct {
	name        string
	res         *DispatchResult
	err         error
	wantClass   routing.FailureClass
	wantTokens  *int
	wantPreWork bool
}

func testIntPtr(v int) *int { return &v }

func failedExecCase(name string, exitCode int, stdout, stderr string, want routing.FailureClass, tokens *int, preWork bool) failureCase {
	return failureCase{
		name:        name,
		res:         &DispatchResult{ExitCode: exitCode, Stdout: stdout, Stderr: stderr},
		err:         &AgentFailedError{ExitCode: exitCode, Stdout: stdout, Stderr: stderr},
		wantClass:   want,
		wantTokens:  tokens,
		wantPreWork: preWork,
	}
}

func runClassifierCases(t *testing.T, fn func(*DispatchResult, error) (routing.FailureClass, *int), cases []failureCase) {
	t.Helper()
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			class, tokens := fn(tc.res, tc.err)
			assert.Equal(t, tc.wantClass, class)
			if tc.wantTokens == nil {
				assert.Nil(t, tokens)
			} else {
				require.NotNil(t, tokens)
				assert.Equal(t, *tc.wantTokens, *tokens)
			}
			assert.Equal(t, tc.wantPreWork, IsPreWorkFailure(class, tokens))
		})
	}
}

func TestTC06a_ClassifyClaude_PreWorkAndPartway(t *testing.T) {
	quotaZero := readLauncherFixture(t, "claude", "quota_limit_zero_tokens.json")
	quotaNonZero := readLauncherFixture(t, "claude", "quota_limit_nonzero_tokens.json")
	rejectedModel := readLauncherFixture(t, "claude", "rejected_model_exit1.json")
	authReq := readLauncherFixture(t, "claude", "auth_required_exit1.json")

	runClassifierCases(t, ClassifyClaude, []failureCase{
		{name: "missing cli", err: &ToolNotFoundError{Tool: "claude"}, wantClass: routing.FailureMissingCLI, wantTokens: testIntPtr(0), wantPreWork: true},
		{name: "wrapped missing cli", err: fmt.Errorf("preflight: %w", &ToolNotFoundError{Tool: "claude"}), wantClass: routing.FailureMissingCLI, wantTokens: testIntPtr(0), wantPreWork: true},
		failedExecCase("quota exhausted zero tokens", 1, quotaZero, "", routing.FailureQuotaExhausted, testIntPtr(0), true),
		failedExecCase("quota exhausted nonzero tokens is partway", 1, quotaNonZero, "", routing.FailureQuotaExhausted, testIntPtr(12), false),
		failedExecCase("rejected model exit 1", 1, rejectedModel, "", routing.FailureRejectedModel, testIntPtr(0), true),
		failedExecCase("auth required exit 1", 1, authReq, "", routing.FailureAuthRequired, testIntPtr(0), true),
		failedExecCase("clean pre-turn stderr auth", 1, "", "Not logged in · Please run /login\n", routing.FailureAuthRequired, testIntPtr(0), true),
		failedExecCase("clean pre-turn stderr unrecognized model", 1, "", "[claude-code:unrecognized_model] unknown model foo\n", routing.FailureRejectedModel, testIntPtr(0), true),
		{name: "nil result with AgentFailedError", err: &AgentFailedError{ExitCode: 1, Stdout: quotaZero}, wantClass: routing.FailureQuotaExhausted, wantTokens: testIntPtr(0), wantPreWork: true},
		{name: "success returns none", res: &DispatchResult{ExitCode: 0, OutputTokens: testIntPtr(50)}, wantClass: routing.FailureNone, wantTokens: testIntPtr(50)},
		{name: "nil result and nil error", wantClass: routing.FailureNone},
	})
}

func TestTC06a_ClassifyCodex_PreWorkAndPartway(t *testing.T) {
	quota := readLauncherFixture(t, "codex", "quota_startup_exit1.txt")
	quotaMidturn := readLauncherFixture(t, "codex", "quota_midturn_exit1.txt")
	midturnUnrec := readLauncherFixture(t, "codex", "unrecognized_midturn_exit1.txt")
	rejected := readLauncherFixture(t, "codex", "rejected_model_exit1.txt")
	auth := readLauncherFixture(t, "codex", "auth_required_exit1.txt")

	runClassifierCases(t, ClassifyCodex, []failureCase{
		{name: "missing cli", err: &ToolNotFoundError{Tool: "codex"}, wantClass: routing.FailureMissingCLI, wantTokens: testIntPtr(0), wantPreWork: true},
		failedExecCase("startup quota error", 1, "", quota, routing.FailureQuotaExhausted, testIntPtr(0), true),
		failedExecCase("rejected model", 1, "", rejected, routing.FailureRejectedModel, testIntPtr(0), true),
		failedExecCase("auth required", 1, "", auth, routing.FailureAuthRequired, testIntPtr(0), true),
		failedExecCase("quota after stdout emitted is partway", 1, "partial work output", quota, routing.FailureQuotaExhausted, nil, false),
		failedExecCase("midturn tool activity then quota with empty stdout is partway", 1, "", quotaMidturn, routing.FailureQuotaExhausted, nil, false),
		failedExecCase("diff transcript then quota exceeded with empty stdout is partway", 1, "", midturnUnrec+"\nERROR: quota exceeded\n", routing.FailureQuotaExhausted, nil, false),
		failedExecCase("diff transcript then quota with empty stdout is partway", 1, "", midturnUnrec+"\nERROR: You've hit your usage limit.\n", routing.FailureQuotaExhausted, nil, false),
		failedExecCase("startup exact quota exceeded is prework", 1, "", "OpenAI Codex v0.178.0\n--------\nworkdir: /workspace\n--------\nuser\nhi\nERROR: quota exceeded\n", routing.FailureQuotaExhausted, testIntPtr(0), true),
		failedExecCase("non-startup preamble then auth error with empty stdout is partway", 1, "", "ran tool step\nError: Not logged in. Run `codex login`.\n", routing.FailureAuthRequired, nil, false),
		{name: "success returns none", res: &DispatchResult{ExitCode: 0}, wantClass: routing.FailureNone},
	})
}

func TestTC13_Classifiers_AmbiguousOutputAndPositiveTokensNeverPreWork(t *testing.T) {
	claudeQuotaZero := readLauncherFixture(t, "claude", "quota_limit_zero_tokens.json")
	codexQuota := readLauncherFixture(t, "codex", "quota_startup_exit1.txt")
	codexMidturn := readLauncherFixture(t, "codex", "unrecognized_midturn_exit1.txt")
	agyQuotaJSON := readLauncherFixture(t, "agy", "quota_exit3.json")
	agyUnknownTxt := readLauncherFixture(t, "agy", "unknown_model_exit1.txt")

	claudeModelUsageWork := `{"type":"result","subtype":"error_during_execution","is_error":true,"result":"You've hit your weekly limit","usage":{"output_tokens":0},"modelUsage":{"claude-sonnet-4-6":{"outputTokens":15}}}`
	agyTurnWithZeroOut := `{"status":"ERROR","response":"","error":"RESOURCE_EXHAUSTED: quota","num_turns":1,"usage":{"output_tokens":0}}`
	agyRespWithZeroOut := `{"status":"ERROR","response":"partial answer","error":"RESOURCE_EXHAUSTED: quota","num_turns":0,"usage":{"output_tokens":0}}`

	runClassifierCases(t, ClassifyClaude, []failureCase{
		failedExecCase("stderr activity then auth text with empty stdout", 1, "", "tool output\nNot logged in · Please run /login\n", routing.FailureAuthRequired, nil, false),
		failedExecCase("modelUsage positive tokens overrides zero usage", 1, claudeModelUsageWork, "", routing.FailureQuotaExhausted, testIntPtr(15), false),
		{name: "positive result tokens preserved over zero error json", res: &DispatchResult{ExitCode: 1, Stdout: claudeQuotaZero, OutputTokens: testIntPtr(11)}, err: &AgentFailedError{ExitCode: 1, Stdout: claudeQuotaZero}, wantClass: routing.FailureQuotaExhausted, wantTokens: testIntPtr(11), wantPreWork: false},
		{name: "positive result tokens preserved over pre-turn stderr", res: &DispatchResult{ExitCode: 1, Stderr: "Not logged in · Please run /login\n", OutputTokens: testIntPtr(11)}, err: &AgentFailedError{ExitCode: 1, Stderr: "Not logged in · Please run /login\n"}, wantClass: routing.FailureAuthRequired, wantTokens: testIntPtr(11), wantPreWork: false},
		{name: "positive result tokens preserved on invalid envelope", res: &DispatchResult{ExitCode: 1, Stdout: "not json", OutputTokens: testIntPtr(11)}, err: &InvalidProviderEnvelopeError{}, wantClass: routing.FailureInvalidOutput, wantTokens: testIntPtr(11), wantPreWork: false},
	})
	runClassifierCases(t, ClassifyCodex, []failureCase{
		{name: "positive result tokens preserved over startup quota", res: &DispatchResult{ExitCode: 1, Stderr: codexQuota, OutputTokens: testIntPtr(17)}, err: &AgentFailedError{ExitCode: 1, Stderr: codexQuota}, wantClass: routing.FailureQuotaExhausted, wantTokens: testIntPtr(17), wantPreWork: false},
		{name: "positive result tokens preserved on unrecognized midturn", res: &DispatchResult{ExitCode: 1, Stderr: codexMidturn, OutputTokens: testIntPtr(9)}, err: &AgentFailedError{ExitCode: 1, Stderr: codexMidturn}, wantClass: routing.FailureUnrecognized, wantTokens: testIntPtr(9), wantPreWork: false},
	})
	runClassifierCases(t, ClassifyAgy, []failureCase{
		failedExecCase("stderr activity then quota with empty stdout", 3, "", "tool: edit internal/foo.go\nerror: RESOURCE_EXHAUSTED: model quota exhausted\n", routing.FailureQuotaExhausted, nil, false),
		failedExecCase("exit 1 plain stderr quota without json is not startup fixture", 1, "", "error: RESOURCE_EXHAUSTED: model quota exhausted\n", routing.FailureQuotaExhausted, nil, false),
		failedExecCase("error json with num_turns > 0 and zero output_tokens", 3, agyTurnWithZeroOut, "", routing.FailureQuotaExhausted, nil, false),
		failedExecCase("error json with non-empty response and zero output_tokens", 3, agyRespWithZeroOut, "", routing.FailureQuotaExhausted, nil, false),
		{name: "positive result tokens preserved over exit 3 quota json", res: &DispatchResult{ExitCode: 3, Stdout: agyQuotaJSON, OutputTokens: testIntPtr(8)}, err: &AgentFailedError{ExitCode: 3, Stdout: agyQuotaJSON}, wantClass: routing.FailureQuotaExhausted, wantTokens: testIntPtr(8), wantPreWork: false},
		{name: "positive result tokens preserved over unknown model stderr", res: &DispatchResult{ExitCode: 1, Stderr: agyUnknownTxt, OutputTokens: testIntPtr(8)}, err: &AgentFailedError{ExitCode: 1, Stderr: agyUnknownTxt}, wantClass: routing.FailureRejectedModel, wantTokens: testIntPtr(8), wantPreWork: false},
		{name: "positive result tokens preserved on truncated json", res: &DispatchResult{ExitCode: 2, Stdout: `{"error":`, OutputTokens: testIntPtr(8)}, err: &AgentFailedError{ExitCode: 2, Stdout: `{"error":`}, wantClass: routing.FailureInvalidOutput, wantTokens: testIntPtr(8), wantPreWork: false},
	})
}

func TestTC06a_ClassifyAgy_PreWorkFixtures(t *testing.T) {
	quotaJSON := readLauncherFixture(t, "agy", "quota_exit3.json")
	unknownTxt := readLauncherFixture(t, "agy", "unknown_model_exit1.txt")
	unknownJSON := readLauncherFixture(t, "agy", "unknown_model_exit1.json")
	effortTxt := readLauncherFixture(t, "agy", "unsupported_effort_exit1.txt")
	effortJSON := readLauncherFixture(t, "agy", "unsupported_effort_exit1.json")
	authJSON := readLauncherFixture(t, "agy", "auth_required_exit1.json")

	runClassifierCases(t, ClassifyAgy, []failureCase{
		{name: "missing cli", err: &ToolNotFoundError{Tool: "agy"}, wantClass: routing.FailureMissingCLI, wantTokens: testIntPtr(0), wantPreWork: true},
		failedExecCase("exit 3 quota json", 3, quotaJSON, "", routing.FailureQuotaExhausted, testIntPtr(0), true),
		failedExecCase("exit 1 unknown model stderr txt", 1, "", unknownTxt, routing.FailureRejectedModel, testIntPtr(0), true),
		failedExecCase("exit 1 unknown model json", 1, unknownJSON, "", routing.FailureRejectedModel, testIntPtr(0), true),
		failedExecCase("exit 1 unsupported effort stderr txt", 1, "", effortTxt, routing.FailureRejectedModel, testIntPtr(0), true),
		failedExecCase("exit 1 unsupported effort json", 1, effortJSON, "", routing.FailureRejectedModel, testIntPtr(0), true),
		failedExecCase("exit 1 auth required json", 1, authJSON, "", routing.FailureAuthRequired, testIntPtr(0), true),
	})
}

func TestTC06a_ClassifyAgy_PartwayAndBoundaryCases(t *testing.T) {
	quotaNonZero := `{"status":"ERROR","response":"","error":"RESOURCE_EXHAUSTED: quota","usage":{"output_tokens":5}}`
	exit3Timeout := `{"status":"ERROR","response":"","error":"DEADLINE_EXCEEDED: stream idle timeout","usage":{"output_tokens":0}}`
	negTokens := -1

	runClassifierCases(t, ClassifyAgy, []failureCase{
		failedExecCase("quota with nonzero tokens is partway", 3, quotaNonZero, "", routing.FailureQuotaExhausted, testIntPtr(5), false),
		failedExecCase("exit 3 deadline timeout is unrecognized", 3, exit3Timeout, "", routing.FailureUnrecognized, testIntPtr(0), false),
		{name: "negative result tokens treated as unknown", res: &DispatchResult{ExitCode: 0, OutputTokens: &negTokens}, wantClass: routing.FailureNone},
	})
}

func TestTC13_Classifiers_UnrecognizedFixturesNeverPreWork(t *testing.T) {
	codexMidturn := readLauncherFixture(t, "codex", "unrecognized_midturn_exit1.txt")

	runClassifierCases(t, ClassifyClaude, []failureCase{
		failedExecCase("claude generic stderr non-json", 1, "partial text", "upstream connection reset", routing.FailureUnrecognized, nil, false),
		{name: "claude invalid envelope", res: &DispatchResult{Stdout: "bad"}, err: &InvalidProviderEnvelopeError{}, wantClass: routing.FailureInvalidOutput},
		{name: "claude unexpected io error", err: errors.New("unexpected io error"), wantClass: routing.FailureUnrecognized},
	})
	runClassifierCases(t, ClassifyCodex, []failureCase{
		failedExecCase("codex rate limit lookalike inside diff", 1, "", codexMidturn, routing.FailureUnrecognized, nil, false),
	})
	runClassifierCases(t, ClassifyAgy, []failureCase{
		failedExecCase("agy truncated json exit 2", 2, `{"error":`, "", routing.FailureInvalidOutput, nil, false),
		{name: "agy invalid envelope", res: &DispatchResult{Stdout: "bad"}, err: &InvalidProviderEnvelopeError{Provider: "agy"}, wantClass: routing.FailureInvalidOutput},
	})
}

func TestTC13_RunController_CodexMidturnQuotaEmptyStdoutStopsWithoutFallback(t *testing.T) {
	quotaMidturn := readLauncherFixture(t, "codex", "quota_midturn_exit1.txt")
	row := runStopWithoutFallbackCase(t, "codex", "agy", func() (*DispatchResult, error) {
		return &DispatchResult{ExitCode: 1, Stderr: quotaMidturn}, &AgentFailedError{ExitCode: 1, Stderr: quotaMidturn}
	})
	assert.Equal(t, models.StepRunResultPartwayFailed, row.Result)
	assert.Equal(t, string(routing.FailureQuotaExhausted), row.FailureClass)
	assert.Nil(t, row.OutputTokens)
}

func TestTC13_Classifiers_ContextAndSignalKillsNeverPreWork(t *testing.T) {
	classifiers := []struct {
		name string
		fn   func(*DispatchResult, error) (routing.FailureClass, *int)
	}{
		{"claude", ClassifyClaude},
		{"codex", ClassifyCodex},
		{"agy", ClassifyAgy},
	}
	for _, c := range classifiers {
		t.Run(c.name, func(t *testing.T) {
			runClassifierCases(t, c.fn, []failureCase{
				{name: "deadline exceeded", err: context.DeadlineExceeded, wantClass: routing.FailureUnrecognized},
				{name: "context canceled", err: context.Canceled, wantClass: routing.FailureUnrecognized},
				failedExecCase("sigkill exit 137", 137, "", "killed", routing.FailureUnrecognized, nil, false),
			})
		})
	}
}

func TestTC13_ClassifyClaude_DuplicateJSONKeysFailClosed(t *testing.T) {
	runClassifierCases(t, ClassifyClaude, []failureCase{
		failedExecCase("duplicate usage output_tokens positive then zero", 1,
			`{"type":"result","subtype":"error_during_execution","is_error":true,"result":"You've hit your weekly limit","usage":{"output_tokens":42,"output_tokens":0}}`,
			"", routing.FailureUnrecognized, nil, false),
		failedExecCase("duplicate usage output_tokens zero then positive", 1,
			`{"type":"result","subtype":"error_during_execution","is_error":true,"result":"You've hit your weekly limit","usage":{"output_tokens":0,"output_tokens":42}}`,
			"", routing.FailureUnrecognized, nil, false),
		failedExecCase("case-folded duplicate usage output_tokens", 1,
			`{"type":"result","subtype":"error_during_execution","is_error":true,"result":"You've hit your weekly limit","usage":{"output_tokens":42,"OUTPUT_TOKENS":0}}`,
			"", routing.FailureUnrecognized, nil, false),
		failedExecCase("duplicate top-level usage object", 1,
			`{"type":"result","subtype":"error_during_execution","is_error":true,"result":"You've hit your weekly limit","usage":{"output_tokens":42},"usage":{"output_tokens":0}}`,
			"", routing.FailureUnrecognized, nil, false),
		failedExecCase("duplicate modelUsage outputTokens positive then zero", 1,
			`{"type":"result","subtype":"error_during_execution","is_error":true,"result":"You've hit your weekly limit","usage":{"output_tokens":0},"modelUsage":{"claude-sonnet-4-6":{"outputTokens":42,"outputTokens":0}}}`,
			"", routing.FailureUnrecognized, nil, false),
		failedExecCase("duplicate modelUsage outputTokens zero then positive", 1,
			`{"type":"result","subtype":"error_during_execution","is_error":true,"result":"You've hit your weekly limit","usage":{"output_tokens":0},"modelUsage":{"claude-sonnet-4-6":{"outputTokens":0,"outputTokens":42}}}`,
			"", routing.FailureUnrecognized, nil, false),
	})
}

func TestTC13_ClassifyAgy_DuplicateJSONKeysFailClosed(t *testing.T) {
	runClassifierCases(t, ClassifyAgy, []failureCase{
		failedExecCase("duplicate usage output_tokens positive then zero", 3,
			`{"status":"ERROR","response":"","error":"RESOURCE_EXHAUSTED: model quota exhausted","num_turns":0,"usage":{"output_tokens":42,"output_tokens":0}}`,
			"", routing.FailureInvalidOutput, nil, false),
		failedExecCase("duplicate usage output_tokens zero then positive", 3,
			`{"status":"ERROR","response":"","error":"RESOURCE_EXHAUSTED: model quota exhausted","num_turns":0,"usage":{"output_tokens":0,"output_tokens":42}}`,
			"", routing.FailureInvalidOutput, nil, false),
		failedExecCase("duplicate num_turns positive then zero", 3,
			`{"status":"ERROR","response":"","error":"RESOURCE_EXHAUSTED: model quota exhausted","num_turns":1,"num_turns":0,"usage":{"output_tokens":0}}`,
			"", routing.FailureInvalidOutput, nil, false),
	})
}

func TestTC13_Classifiers_DiskQuotaNotMisclassifiedAsProviderQuota(t *testing.T) {
	agyDiskJSON := `{"status":"ERROR","response":"","error":"write /tmp/cache: disk quota exceeded","num_turns":0,"usage":{"output_tokens":0}}`
	agyDiskStderr := "error: write /tmp/cache: disk quota exceeded\n"
	claudeDiskJSON := `{"type":"result","subtype":"error_during_execution","is_error":true,"result":"write /tmp/cache: disk quota exceeded","usage":{"output_tokens":0},"modelUsage":{}}`
	codexDiskStderr := "OpenAI Codex v0.178.0\n--------\nworkdir: /workspace\n--------\nuser\nhi\nERROR: write /tmp/cache: disk quota exceeded\n"

	runClassifierCases(t, ClassifyAgy, []failureCase{
		failedExecCase("agy exit 3 json disk quota exceeded is unrecognized", 3, agyDiskJSON, "", routing.FailureUnrecognized, testIntPtr(0), false),
		failedExecCase("agy exit 1 json disk quota exceeded is unrecognized", 1, agyDiskJSON, "", routing.FailureUnrecognized, testIntPtr(0), false),
		failedExecCase("agy stderr disk quota exceeded is unrecognized", 1, "", agyDiskStderr, routing.FailureUnrecognized, nil, false),
		failedExecCase("agy provider third-party quota matches", 3, `{"status":"ERROR","response":"","error":"third-party quota limit reached","num_turns":0,"usage":{"output_tokens":0}}`, "", routing.FailureQuotaExhausted, testIntPtr(0), true),
		failedExecCase("agy provider quota reached matches", 3, `{"status":"ERROR","response":"","error":"quota reached for this model","num_turns":0,"usage":{"output_tokens":0}}`, "", routing.FailureQuotaExhausted, testIntPtr(0), true),
		failedExecCase("agy provider api quota matches", 3, `{"status":"ERROR","response":"","error":"api quota exhausted","num_turns":0,"usage":{"output_tokens":0}}`, "", routing.FailureQuotaExhausted, testIntPtr(0), true),
		failedExecCase("agy provider account quota matches", 3, `{"status":"ERROR","response":"","error":"account quota exhausted","num_turns":0,"usage":{"output_tokens":0}}`, "", routing.FailureQuotaExhausted, testIntPtr(0), true),
	})
	runClassifierCases(t, ClassifyClaude, []failureCase{
		failedExecCase("claude json disk quota exceeded is unrecognized", 1, claudeDiskJSON, "", routing.FailureUnrecognized, testIntPtr(0), false),
	})
	runClassifierCases(t, ClassifyCodex, []failureCase{
		failedExecCase("codex stderr disk quota exceeded is unrecognized", 1, "", codexDiskStderr, routing.FailureUnrecognized, nil, false),
		failedExecCase("codex stderr bare disk quota exceeded is unrecognized", 1, "", "OpenAI Codex v0.178.0\n--------\nworkdir: /workspace\n--------\nuser\nhi\nERROR: disk quota exceeded\n", routing.FailureUnrecognized, nil, false),
	})
}

func TestTC13_ClassifyClaude_UnicodeSimpleFoldDuplicateKeysFailClosed(t *testing.T) {
	runClassifierCases(t, ClassifyClaude, []failureCase{
		failedExecCase("usage then long-s u\u017fage", 1,
			`{"type":"result","subtype":"error_during_execution","is_error":true,"result":"You've hit your weekly limit","usage":{"output_tokens":42},"u\u017fage":{"output_tokens":0}}`,
			"", routing.FailureUnrecognized, nil, false),
		failedExecCase("long-s u\u017fage then usage", 1,
			`{"type":"result","subtype":"error_during_execution","is_error":true,"result":"You've hit your weekly limit","u\u017fage":{"output_tokens":0},"usage":{"output_tokens":42}}`,
			"", routing.FailureUnrecognized, nil, false),
		failedExecCase("output_tokens then long-s output_token\u017f", 1,
			`{"type":"result","subtype":"error_during_execution","is_error":true,"result":"You've hit your weekly limit","usage":{"output_tokens":42,"output_token\u017f":0}}`,
			"", routing.FailureUnrecognized, nil, false),
		failedExecCase("long-s output_token\u017f then output_tokens", 1,
			`{"type":"result","subtype":"error_during_execution","is_error":true,"result":"You've hit your weekly limit","usage":{"output_token\u017f":0,"output_tokens":42}}`,
			"", routing.FailureUnrecognized, nil, false),
		failedExecCase("kelvin sign output_to\u212aens alias", 1,
			`{"type":"result","subtype":"error_during_execution","is_error":true,"result":"You've hit your weekly limit","usage":{"output_tokens":42,"output_to\u212aens":0}}`,
			"", routing.FailureUnrecognized, nil, false),
	})
}

func TestTC13_ClassifyAgy_UnicodeSimpleFoldDuplicateKeysFailClosed(t *testing.T) {
	runClassifierCases(t, ClassifyAgy, []failureCase{
		failedExecCase("usage then long-s u\u017fage", 3,
			`{"status":"ERROR","response":"","error":"RESOURCE_EXHAUSTED: model quota exhausted","num_turns":0,"usage":{"output_tokens":42},"u\u017fage":{"output_tokens":0}}`,
			"", routing.FailureInvalidOutput, nil, false),
		failedExecCase("long-s u\u017fage then usage", 3,
			`{"status":"ERROR","response":"","error":"RESOURCE_EXHAUSTED: model quota exhausted","num_turns":0,"u\u017fage":{"output_tokens":0},"usage":{"output_tokens":42}}`,
			"", routing.FailureInvalidOutput, nil, false),
		failedExecCase("output_tokens then long-s output_token\u017f", 3,
			`{"status":"ERROR","response":"","error":"RESOURCE_EXHAUSTED: model quota exhausted","num_turns":0,"usage":{"output_tokens":42,"output_token\u017f":0}}`,
			"", routing.FailureInvalidOutput, nil, false),
		failedExecCase("long-s output_token\u017f then output_tokens", 3,
			`{"status":"ERROR","response":"","error":"RESOURCE_EXHAUSTED: model quota exhausted","num_turns":0,"usage":{"output_token\u017f":0,"output_tokens":42}}`,
			"", routing.FailureInvalidOutput, nil, false),
	})
}

func TestTC13_RunController_UnicodeFoldDuplicateKeysNoFallback(t *testing.T) {
	cases := []struct {
		name, primary, backup string
		exitCode              int
		stdout                string
		wantClass             routing.FailureClass
	}{
		{"claude usage/u\u017fage", "claude", "codex", 1,
			`{"type":"result","subtype":"error_during_execution","is_error":true,"result":"You've hit your weekly limit","usage":{"output_tokens":42},"u\u017fage":{"output_tokens":0}}`,
			routing.FailureUnrecognized},
		{"claude output_tokens/output_token\u017f", "claude", "codex", 1,
			`{"type":"result","subtype":"error_during_execution","is_error":true,"result":"You've hit your weekly limit","usage":{"output_tokens":42,"output_token\u017f":0}}`,
			routing.FailureUnrecognized},
		{"agy usage/u\u017fage", "agy", "codex", 3,
			`{"status":"ERROR","response":"","error":"RESOURCE_EXHAUSTED: model quota exhausted","num_turns":0,"usage":{"output_tokens":42},"u\u017fage":{"output_tokens":0}}`,
			routing.FailureInvalidOutput},
		{"agy output_tokens/output_token\u017f", "agy", "codex", 3,
			`{"status":"ERROR","response":"","error":"RESOURCE_EXHAUSTED: model quota exhausted","num_turns":0,"usage":{"output_tokens":42,"output_token\u017f":0}}`,
			routing.FailureInvalidOutput},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			row := runStopWithoutFallbackCase(t, tc.primary, tc.backup, func() (*DispatchResult, error) {
				return &DispatchResult{ExitCode: tc.exitCode, Stdout: tc.stdout}, &AgentFailedError{ExitCode: tc.exitCode, Stdout: tc.stdout}
			})
			assert.Equal(t, models.StepRunResultPartwayFailed, row.Result)
			assert.Equal(t, string(tc.wantClass), row.FailureClass)
			assert.Nil(t, row.OutputTokens)
		})
	}
}

func TestTC13_Classifiers_LocalStorageQuotaReachedNotProviderQuota(t *testing.T) {
	agyDiskReachedJSON := `{"status":"ERROR","response":"","error":"write /tmp/cache: disk quota reached","num_turns":0,"usage":{"output_tokens":0}}`
	agyFsReachedJSON := `{"status":"ERROR","response":"","error":"write /tmp/cache: filesystem quota reached","num_turns":0,"usage":{"output_tokens":0}}`
	agyStorageReachedJSON := `{"status":"ERROR","response":"","error":"write /tmp/cache: storage quota reached","num_turns":0,"usage":{"output_tokens":0}}`
	agyInodeReachedJSON := `{"status":"ERROR","response":"","error":"write /tmp/cache: inode quota reached","num_turns":0,"usage":{"output_tokens":0}}`
	agyEdquotJSON := `{"status":"ERROR","response":"","error":"write /tmp/cache: EDQUOT: no space left on device","num_turns":0,"usage":{"output_tokens":0}}`
	agyModelQuotaReachedJSON := `{"status":"ERROR","response":"","error":"quota reached for this model","num_turns":0,"usage":{"output_tokens":0}}`
	agyProviderQuotaJSON := `{"status":"ERROR","response":"","error":"provider quota exhausted","num_turns":0,"usage":{"output_tokens":0}}`

	runClassifierCases(t, ClassifyAgy, []failureCase{
		failedExecCase("agy exit 3 json disk quota reached is unrecognized", 3, agyDiskReachedJSON, "", routing.FailureUnrecognized, testIntPtr(0), false),
		failedExecCase("agy stderr disk quota reached is unrecognized", 1, "", "error: write /tmp/cache: disk quota reached\n", routing.FailureUnrecognized, nil, false),
		failedExecCase("agy exit 3 json filesystem quota reached is unrecognized", 3, agyFsReachedJSON, "", routing.FailureUnrecognized, testIntPtr(0), false),
		failedExecCase("agy exit 3 json storage quota reached is unrecognized", 3, agyStorageReachedJSON, "", routing.FailureUnrecognized, testIntPtr(0), false),
		failedExecCase("agy exit 3 json unqualified inode quota reached is unrecognized", 3, agyInodeReachedJSON, "", routing.FailureUnrecognized, testIntPtr(0), false),
		failedExecCase("agy exit 3 json edquot is unrecognized", 3, agyEdquotJSON, "", routing.FailureUnrecognized, testIntPtr(0), false),
		failedExecCase("agy exit 3 json quota reached for this model matches", 3, agyModelQuotaReachedJSON, "", routing.FailureQuotaExhausted, testIntPtr(0), true),
		failedExecCase("agy exit 3 json provider quota matches", 3, agyProviderQuotaJSON, "", routing.FailureQuotaExhausted, testIntPtr(0), true),
	})
	runClassifierCases(t, ClassifyClaude, []failureCase{
		failedExecCase("claude json disk quota reached is unrecognized", 1,
			`{"type":"result","subtype":"error_during_execution","is_error":true,"result":"write /tmp/cache: disk quota reached","usage":{"output_tokens":0},"modelUsage":{}}`,
			"", routing.FailureUnrecognized, testIntPtr(0), false),
	})
	runClassifierCases(t, ClassifyCodex, []failureCase{
		failedExecCase("codex stderr disk quota reached is unrecognized", 1, "",
			"OpenAI Codex v0.178.0\n--------\nworkdir: /workspace\n--------\nuser\nhi\nERROR: write /tmp/cache: disk quota reached\n",
			routing.FailureUnrecognized, nil, false),
	})

	row := runStopWithoutFallbackCase(t, "agy", "codex", func() (*DispatchResult, error) {
		return &DispatchResult{ExitCode: 3, Stdout: agyDiskReachedJSON}, &AgentFailedError{ExitCode: 3, Stdout: agyDiskReachedJSON}
	})
	assert.Equal(t, models.StepRunResultPartwayFailed, row.Result)
	assert.Equal(t, string(routing.FailureUnrecognized), row.FailureClass)
}

func TestTC13_ClassifyClaude_ModelUsageOverflowSuppressesPreWorkFallback(t *testing.T) {
	overflowPair := fmt.Sprintf(
		`{"type":"result","subtype":"error_during_execution","is_error":true,"api_error_status":429,"result":"You've hit your weekly limit","usage":{"output_tokens":0},"modelUsage":{"claude-opus-4-6":{"outputTokens":%d},"claude-sonnet-4-6":{"outputTokens":1}}}`,
		math.MaxInt,
	)
	overflowTriple := fmt.Sprintf(
		`{"type":"result","subtype":"error_during_execution","is_error":true,"api_error_status":429,"result":"You've hit your weekly limit","usage":{"output_tokens":0},"modelUsage":{"claude-opus-4-6":{"outputTokens":%d},"claude-sonnet-4-6":{"outputTokens":%d},"claude-haiku-4-5":{"outputTokens":1}}}`,
		math.MaxInt, math.MaxInt,
	)

	runClassifierCases(t, ClassifyClaude, []failureCase{
		failedExecCase("modelUsage MaxInt plus 1 saturates and blocks prework fallback", 1, overflowPair, "", routing.FailureQuotaExhausted, testIntPtr(math.MaxInt), false),
		failedExecCase("modelUsage triple overflow saturates and blocks prework fallback", 1, overflowTriple, "", routing.FailureQuotaExhausted, testIntPtr(math.MaxInt), false),
	})

	row := runStopWithoutFallbackCase(t, "claude", "codex", func() (*DispatchResult, error) {
		return &DispatchResult{ExitCode: 1, Stdout: overflowPair}, &AgentFailedError{ExitCode: 1, Stdout: overflowPair}
	})
	assert.Equal(t, models.StepRunResultPartwayFailed, row.Result)
	assert.Equal(t, string(routing.FailureQuotaExhausted), row.FailureClass)
	require.NotNil(t, row.OutputTokens)
	assert.Equal(t, math.MaxInt, *row.OutputTokens)
}

func TestTC13_Classifiers_StorageGuardPrecedenceOverProviderSignals(t *testing.T) {
	codexPrefix := "OpenAI Codex v0.178.0\n--------\nworkdir: /workspace\n--------\nuser\nhi\n"

	runClassifierCases(t, ClassifyAgy, []failureCase{
		failedExecCase("agy RESOURCE_EXHAUSTED with inode quota json", 3,
			`{"status":"ERROR","response":"","error":"RESOURCE_EXHAUSTED: write /tmp/cache: inode quota reached","num_turns":0,"usage":{"output_tokens":0}}`,
			"", routing.FailureUnrecognized, testIntPtr(0), false),
		failedExecCase("agy RESOURCE_EXHAUSTED with inode quota stderr", 3, "",
			"error: RESOURCE_EXHAUSTED: write /tmp/cache: inode quota reached\n",
			routing.FailureUnrecognized, nil, false),
		failedExecCase("agy RESOURCE_EXHAUSTED with block quota and ENOSPC json", 3,
			`{"status":"ERROR","response":"","error":"RESOURCE_EXHAUSTED: ENOSPC: block quota exceeded","num_turns":0,"usage":{"output_tokens":0}}`,
			"", routing.FailureUnrecognized, testIntPtr(0), false),
		failedExecCase("agy provider-only quota reached for this model control", 3,
			`{"status":"ERROR","response":"","error":"quota reached for this model","num_turns":0,"usage":{"output_tokens":0}}`,
			"", routing.FailureQuotaExhausted, testIntPtr(0), true),
	})
	runClassifierCases(t, ClassifyClaude, []failureCase{
		failedExecCase("claude usage limit with disk quota reached", 1,
			`{"type":"result","subtype":"error_during_execution","is_error":true,"result":"cache usage limit exceeded: disk quota reached","usage":{"output_tokens":0},"modelUsage":{}}`,
			"", routing.FailureUnrecognized, testIntPtr(0), false),
		failedExecCase("claude 429 rate_limit_error with inode quota reached", 1,
			`{"type":"result","subtype":"error_during_execution","is_error":true,"api_error_status":429,"api_error_type":"rate_limit_error","result":"write /tmp/cache: inode quota reached","usage":{"output_tokens":0},"modelUsage":{}}`,
			"", routing.FailureUnrecognized, testIntPtr(0), false),
		failedExecCase("claude provider-only usage limit control", 1,
			`{"type":"result","subtype":"error_during_execution","is_error":true,"result":"usage limit exceeded","usage":{"output_tokens":0},"modelUsage":{}}`,
			"", routing.FailureQuotaExhausted, testIntPtr(0), true),
		failedExecCase("claude provider-only 429 rate_limit_error control", 1,
			`{"type":"result","subtype":"error_during_execution","is_error":true,"api_error_status":429,"api_error_type":"rate_limit_error","result":"rate limit exceeded","usage":{"output_tokens":0},"modelUsage":{}}`,
			"", routing.FailureQuotaExhausted, testIntPtr(0), true),
	})
	runClassifierCases(t, ClassifyCodex, []failureCase{
		failedExecCase("codex usage limit with disk quota reached", 1, "",
			codexPrefix+"ERROR: cache usage limit exceeded: disk quota reached\n",
			routing.FailureUnrecognized, nil, false),
		failedExecCase("codex usage limit with inode quota reached", 1, "",
			codexPrefix+"ERROR: cache usage limit exceeded: inode quota reached\n",
			routing.FailureUnrecognized, nil, false),
		failedExecCase("codex provider-only usage limit control", 1, "",
			codexPrefix+"ERROR: usage limit exceeded\n",
			routing.FailureQuotaExhausted, testIntPtr(0), true),
	})
}

func TestTC13_RunController_StorageGuardPrecedenceNoFallback(t *testing.T) {
	codexPrefix := "OpenAI Codex v0.178.0\n--------\nworkdir: /workspace\n--------\nuser\nhi\n"
	cases := []struct {
		name, primary, backup string
		exitCode              int
		stdout, stderr        string
	}{
		{"agy RESOURCE_EXHAUSTED inode quota", "agy", "codex", 3,
			`{"status":"ERROR","response":"","error":"RESOURCE_EXHAUSTED: write /tmp/cache: inode quota reached","num_turns":0,"usage":{"output_tokens":0}}`, ""},
		{"claude usage limit disk quota", "claude", "codex", 1,
			`{"type":"result","subtype":"error_during_execution","is_error":true,"result":"cache usage limit exceeded: disk quota reached","usage":{"output_tokens":0},"modelUsage":{}}`, ""},
		{"claude 429 inode quota", "claude", "codex", 1,
			`{"type":"result","subtype":"error_during_execution","is_error":true,"api_error_status":429,"api_error_type":"rate_limit_error","result":"write /tmp/cache: inode quota reached","usage":{"output_tokens":0},"modelUsage":{}}`, ""},
		{"codex usage limit disk quota", "codex", "agy", 1,
			"", codexPrefix + "ERROR: cache usage limit exceeded: disk quota reached\n"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			row := runStopWithoutFallbackCase(t, tc.primary, tc.backup, func() (*DispatchResult, error) {
				res := &DispatchResult{ExitCode: tc.exitCode, Stdout: tc.stdout, Stderr: tc.stderr}
				return res, &AgentFailedError{ExitCode: tc.exitCode, Stdout: tc.stdout, Stderr: tc.stderr}
			})
			assert.Equal(t, models.StepRunResultPartwayFailed, row.Result)
			assert.Equal(t, string(routing.FailureUnrecognized), row.FailureClass)
		})
	}
}
