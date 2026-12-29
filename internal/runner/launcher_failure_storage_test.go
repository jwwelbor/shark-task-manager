package runner

import (
	"fmt"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/jwwelbor/shark-task-manager/internal/models"
	"github.com/jwwelbor/shark-task-manager/internal/routing"
)

const testCodexStorageStartupPrefix = "OpenAI Codex v0.178.0\n--------\nworkdir: /workspace\n--------\nuser\nhi\n"

func agyZeroTokenErrorJSON(errMsg string) string {
	return fmt.Sprintf(`{"status":"ERROR","response":"","error":%q,"num_turns":0,"usage":{"output_tokens":0}}`, errMsg)
}

func TestTC13_Classifiers_StorageGuardPrecedenceOverProviderSignals(t *testing.T) {
	t.Run("agy", testTC13AgyStorageGuardPrecedence)
	t.Run("claude", testTC13ClaudeStorageGuardPrecedence)
	t.Run("codex", testTC13CodexStorageGuardPrecedence)
}

func testTC13AgyStorageGuardPrecedence(t *testing.T) {
	isolatedMarkers := []struct {
		name string
		msg  string
	}{
		{"disk quota json", "RESOURCE_EXHAUSTED: write /tmp/cache: disk quota reached"},
		{"filesystem quota json", "RESOURCE_EXHAUSTED: write /tmp/cache: filesystem quota reached"},
		{"file system quota spaced json", "RESOURCE_EXHAUSTED: write /tmp/cache: file system quota reached"},
		{"storage quota json", "RESOURCE_EXHAUSTED: write /tmp/cache: storage quota reached"},
		{"inode quota json", "RESOURCE_EXHAUSTED: write /tmp/cache: inode quota reached"},
		{"block quota exceeded json", "RESOURCE_EXHAUSTED: write /tmp/cache: block quota exceeded"},
		{"EDQUOT json", "RESOURCE_EXHAUSTED: write /tmp/cache: EDQUOT"},
		{"ENOSPC json", "RESOURCE_EXHAUSTED: write /tmp/cache: ENOSPC"},
		{"no space left on device json", "RESOURCE_EXHAUSTED: write /tmp/cache: no space left on device"},
	}

	cases := make([]failureCase, 0, len(isolatedMarkers)+3)
	for _, m := range isolatedMarkers {
		cases = append(cases, failedExecCase(
			"agy RESOURCE_EXHAUSTED with "+m.name, 3,
			agyZeroTokenErrorJSON(m.msg), "",
			routing.FailureUnrecognized, testIntPtr(0), false,
		))
	}
	cases = append(cases,
		failedExecCase("agy RESOURCE_EXHAUSTED with inode quota stderr", 3, "",
			"error: RESOURCE_EXHAUSTED: write /tmp/cache: inode quota reached\n",
			routing.FailureUnrecognized, nil, false),
		failedExecCase("agy provider-only quota reached for this model control", 3,
			agyZeroTokenErrorJSON("quota reached for this model"), "",
			routing.FailureQuotaExhausted, testIntPtr(0), true),
		failedExecCase("agy provider-only RESOURCE_EXHAUSTED control", 3,
			agyZeroTokenErrorJSON("RESOURCE_EXHAUSTED: upstream capacity limit"), "",
			routing.FailureQuotaExhausted, testIntPtr(0), true),
	)
	runClassifierCases(t, ClassifyAgy, cases)
}

func testTC13ClaudeStorageGuardPrecedence(t *testing.T) {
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
}

func testTC13CodexStorageGuardPrecedence(t *testing.T) {
	runClassifierCases(t, ClassifyCodex, []failureCase{
		failedExecCase("codex usage limit with disk quota reached", 1, "",
			testCodexStorageStartupPrefix+"ERROR: cache usage limit exceeded: disk quota reached\n",
			routing.FailureUnrecognized, nil, false),
		failedExecCase("codex usage limit with inode quota reached", 1, "",
			testCodexStorageStartupPrefix+"ERROR: cache usage limit exceeded: inode quota reached\n",
			routing.FailureUnrecognized, nil, false),
		failedExecCase("codex provider-only usage limit control", 1, "",
			testCodexStorageStartupPrefix+"ERROR: usage limit exceeded\n",
			routing.FailureQuotaExhausted, testIntPtr(0), true),
	})
}

func TestTC13_RunController_StorageGuardPrecedenceNoFallback(t *testing.T) {
	cases := []struct {
		name, primary, backup string
		exitCode              int
		stdout, stderr        string
		wantTokens            *int
	}{
		{"agy RESOURCE_EXHAUSTED inode quota", "agy", "codex", 3,
			agyZeroTokenErrorJSON("RESOURCE_EXHAUSTED: write /tmp/cache: inode quota reached"), "", testIntPtr(0)},
		{"agy RESOURCE_EXHAUSTED ENOSPC", "agy", "codex", 3,
			agyZeroTokenErrorJSON("RESOURCE_EXHAUSTED: write /tmp/cache: ENOSPC"), "", testIntPtr(0)},
		{"agy RESOURCE_EXHAUSTED block quota exceeded", "agy", "codex", 3,
			agyZeroTokenErrorJSON("RESOURCE_EXHAUSTED: write /tmp/cache: block quota exceeded"), "", testIntPtr(0)},
		{"agy RESOURCE_EXHAUSTED file system quota spaced", "agy", "codex", 3,
			agyZeroTokenErrorJSON("RESOURCE_EXHAUSTED: write /tmp/cache: file system quota reached"), "", testIntPtr(0)},
		{"agy RESOURCE_EXHAUSTED no space left on device", "agy", "codex", 3,
			agyZeroTokenErrorJSON("RESOURCE_EXHAUSTED: write /tmp/cache: no space left on device"), "", testIntPtr(0)},
		{"claude usage limit disk quota", "claude", "codex", 1,
			`{"type":"result","subtype":"error_during_execution","is_error":true,"result":"cache usage limit exceeded: disk quota reached","usage":{"output_tokens":0},"modelUsage":{}}`, "", testIntPtr(0)},
		{"claude 429 inode quota", "claude", "codex", 1,
			`{"type":"result","subtype":"error_during_execution","is_error":true,"api_error_status":429,"api_error_type":"rate_limit_error","result":"write /tmp/cache: inode quota reached","usage":{"output_tokens":0},"modelUsage":{}}`, "", testIntPtr(0)},
		{"codex usage limit disk quota", "codex", "agy", 1,
			"", testCodexStorageStartupPrefix + "ERROR: cache usage limit exceeded: disk quota reached\n", nil},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			row := runStopWithoutFallbackCase(t, tc.primary, tc.backup, func() (*DispatchResult, error) {
				res := &DispatchResult{ExitCode: tc.exitCode, Stdout: tc.stdout, Stderr: tc.stderr}
				return res, &AgentFailedError{ExitCode: tc.exitCode, Stdout: tc.stdout, Stderr: tc.stderr}
			})
			assert.Equal(t, models.StepRunResultPartwayFailed, row.Result)
			assert.Equal(t, string(routing.FailureUnrecognized), row.FailureClass)
			if tc.wantTokens == nil {
				assert.Nil(t, row.OutputTokens)
			} else {
				require.NotNil(t, row.OutputTokens)
				assert.Equal(t, *tc.wantTokens, *row.OutputTokens)
			}
		})
	}
}
