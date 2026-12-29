package runner

import (
	"context"
	"errors"
	"fmt"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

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
		{name: "nil result with AgentFailedError", err: &AgentFailedError{ExitCode: 1, Stdout: quotaZero}, wantClass: routing.FailureQuotaExhausted, wantTokens: testIntPtr(0), wantPreWork: true},
		{name: "success returns none", res: &DispatchResult{ExitCode: 0, OutputTokens: testIntPtr(50)}, wantClass: routing.FailureNone, wantTokens: testIntPtr(50)},
		{name: "nil result and nil error", wantClass: routing.FailureNone},
	})
}

func TestTC06a_ClassifyCodex_PreWorkAndPartway(t *testing.T) {
	quota := readLauncherFixture(t, "codex", "quota_startup_exit1.txt")
	rejected := readLauncherFixture(t, "codex", "rejected_model_exit1.txt")
	auth := readLauncherFixture(t, "codex", "auth_required_exit1.txt")

	runClassifierCases(t, ClassifyCodex, []failureCase{
		{name: "missing cli", err: &ToolNotFoundError{Tool: "codex"}, wantClass: routing.FailureMissingCLI, wantTokens: testIntPtr(0), wantPreWork: true},
		failedExecCase("startup quota error", 1, "", quota, routing.FailureQuotaExhausted, testIntPtr(0), true),
		failedExecCase("rejected model", 1, "", rejected, routing.FailureRejectedModel, testIntPtr(0), true),
		failedExecCase("auth required", 1, "", auth, routing.FailureAuthRequired, testIntPtr(0), true),
		failedExecCase("quota after stdout emitted is partway", 1, "partial work output", quota, routing.FailureQuotaExhausted, nil, false),
		{name: "success returns none", res: &DispatchResult{ExitCode: 0}, wantClass: routing.FailureNone},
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
