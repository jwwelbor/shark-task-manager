package runner

import (
	"context"
	"errors"
	"strings"

	"github.com/jwwelbor/shark-task-manager/internal/routing"
)

// IsPreWorkFailure reports whether a classified failure is eligible for
// pre-work fallback: the failure class is one of the four pre-work classes AND
// output tokens are known to be zero (REQ-F-014).
func IsPreWorkFailure(class routing.FailureClass, outputTokens *int) bool {
	return class.IsPreWorkEligible() && outputTokens != nil && *outputTokens == 0
}

// ClassifyClaude classifies a Claude CLI dispatch outcome without I/O.
func ClassifyClaude(res *DispatchResult, err error) (routing.FailureClass, *int) {
	if class, tokens, done := classifyCommonFailure(res, err); done {
		return class, tokens
	}
	stdout, stderr, _ := extractFailureOutput(res, err)
	if env, ok := parseClaudeErrorEnvelope(stdout); ok {
		return classifyClaudeEnvelopeError(env, stderr), env.OutputTokens
	}
	var envErr *InvalidProviderEnvelopeError
	if errors.As(err, &envErr) {
		return routing.FailureInvalidOutput, nil
	}
	if strings.TrimSpace(stdout) == "" {
		if class := classifyClaudePreTurnStderr(stderr); class != routing.FailureUnrecognized {
			return class, intPtr(0)
		}
	}
	return routing.FailureUnrecognized, tokensFromResult(res)
}

// ClassifyCodex classifies a Codex CLI dispatch outcome without I/O.
func ClassifyCodex(res *DispatchResult, err error) (routing.FailureClass, *int) {
	if class, tokens, done := classifyCommonFailure(res, err); done {
		return class, tokens
	}
	stdout, stderr, _ := extractFailureOutput(res, err)
	class := classifyCodexStderrLines(stderr)
	if class == routing.FailureUnrecognized {
		return routing.FailureUnrecognized, nil
	}
	if strings.TrimSpace(stdout) == "" {
		return class, intPtr(0)
	}
	return class, nil
}

// ClassifyAgy classifies an agy CLI dispatch outcome without I/O.
func ClassifyAgy(res *DispatchResult, err error) (routing.FailureClass, *int) {
	if class, tokens, done := classifyCommonFailure(res, err); done {
		return class, tokens
	}
	stdout, stderr, exitCode := extractFailureOutput(res, err)
	if env, ok := parseAgyErrorEnvelope(stdout); ok {
		class := classifyAgyErrorMessage(env.ErrorMsg)
		tokens := agyErrorOutputTokens(class, env, exitCode)
		return class, tokens
	}
	var envErr *InvalidProviderEnvelopeError
	if errors.As(err, &envErr) || strings.HasPrefix(strings.TrimSpace(stdout), "{") {
		return routing.FailureInvalidOutput, nil
	}
	if strings.TrimSpace(stdout) == "" {
		if class := classifyAgyStderrLines(stderr); class != routing.FailureUnrecognized {
			return class, intPtr(0)
		}
	}
	return routing.FailureUnrecognized, tokensFromResult(res)
}

func classifyCommonFailure(res *DispatchResult, err error) (routing.FailureClass, *int, bool) {
	if err == nil && (res == nil || res.ExitCode == 0) {
		return routing.FailureNone, tokensFromResult(res), true
	}
	var toolErr *ToolNotFoundError
	if errors.As(err, &toolErr) {
		return routing.FailureMissingCLI, intPtr(0), true
	}
	if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
		return routing.FailureUnrecognized, tokensFromResult(res), true
	}
	return routing.FailureNone, nil, false
}

func extractFailureOutput(res *DispatchResult, err error) (string, string, int) {
	var stdout, stderr string
	var exitCode int
	if res != nil {
		stdout, stderr, exitCode = res.Stdout, res.Stderr, res.ExitCode
	}
	var agentErr *AgentFailedError
	if errors.As(err, &agentErr) {
		if stdout == "" {
			stdout = agentErr.Stdout
		}
		if stderr == "" {
			stderr = agentErr.Stderr
		}
		if exitCode == 0 {
			exitCode = agentErr.ExitCode
		}
	}
	return stdout, stderr, exitCode
}

func classifyClaudeEnvelopeError(env claudeErrorEnvelope, stderr string) routing.FailureClass {
	msg := normalizeFailureText(env.Result)
	if isClaudeAuthError(env, msg) {
		return routing.FailureAuthRequired
	}
	if isClaudeRejectedModelError(env, msg, stderr) {
		return routing.FailureRejectedModel
	}
	if isClaudeQuotaError(env, msg) {
		return routing.FailureQuotaExhausted
	}
	return routing.FailureUnrecognized
}

func isClaudeAuthError(env claudeErrorEnvelope, msg string) bool {
	if env.APIError == "no_credential" || env.APIErrorType == "authentication_error" {
		return true
	}
	if env.APIErrorStatus != nil && *env.APIErrorStatus == 401 {
		return true
	}
	return containsAny(msg, "not logged in", "please run /login", "invalid api key", "oauth token has expired")
}

func isClaudeRejectedModelError(env claudeErrorEnvelope, msg, stderr string) bool {
	if strings.Contains(stderr, "[claude-code:unrecognized_model]") {
		return true
	}
	is404 := env.APIErrorType == "not_found_error" || (env.APIErrorStatus != nil && *env.APIErrorStatus == 404)
	if is404 && strings.Contains(msg, "model") {
		return true
	}
	return containsAny(msg, "issue with the selected model", "invalid model", "unsupported effort", "model is not supported")
}

func isClaudeQuotaError(env claudeErrorEnvelope, msg string) bool {
	if env.APIErrorType == "rate_limit_error" || (env.APIErrorStatus != nil && *env.APIErrorStatus == 429) {
		return true
	}
	if strings.Contains(msg, "you've hit your") && strings.Contains(msg, "limit") {
		return true
	}
	return containsAny(msg, "usage limit", "rate limit", "out of extra usage", "quota exceeded")
}

func classifyClaudePreTurnStderr(stderr string) routing.FailureClass {
	if strings.Contains(stderr, "[claude-code:unrecognized_model]") {
		return routing.FailureRejectedModel
	}
	if strings.Contains(normalizeFailureText(stderr), "not logged in · please run /login") {
		return routing.FailureAuthRequired
	}
	return routing.FailureUnrecognized
}

func classifyCodexStderrLines(stderr string) routing.FailureClass {
	for _, rawLine := range strings.Split(stderr, "\n") {
		line := normalizeFailureText(rawLine)
		if !strings.HasPrefix(line, "error:") {
			continue
		}
		if class := classifyCodexErrorLine(line); class != routing.FailureUnrecognized {
			return class
		}
	}
	return routing.FailureUnrecognized
}

func classifyCodexErrorLine(line string) routing.FailureClass {
	if containsAny(line, "not logged in", "codex login", "invalid_api_key", "unauthorized") {
		return routing.FailureAuthRequired
	}
	if containsAny(line, "model is not supported", "model_not_found", "unsupported model", "invalid model", "unsupported reasoning effort") {
		return routing.FailureRejectedModel
	}
	if containsAny(line, "you've hit your usage limit", "usage limit", "usage_limit_reached", "insufficient_quota", "quota exceeded") {
		return routing.FailureQuotaExhausted
	}
	return routing.FailureUnrecognized
}

func classifyAgyErrorMessage(raw string) routing.FailureClass {
	msg := normalizeFailureText(raw)
	if isAgyRejectedModelText(msg) {
		return routing.FailureRejectedModel
	}
	if containsAny(msg, "not logged in", "not authenticated", "unauthenticated", "agy login", "authentication required", "expired credentials") {
		return routing.FailureAuthRequired
	}
	if containsAny(msg, "resource_exhausted", "quota", "rate limit", "usage limit", "too many requests") {
		return routing.FailureQuotaExhausted
	}
	return routing.FailureUnrecognized
}

func isAgyRejectedModelText(msg string) bool {
	if containsAny(msg, "invalid model selection", "not recognized as a known model", "unknown model", "unsupported model", "unsupported effort") {
		return true
	}
	return strings.Contains(msg, "has no ") && strings.Contains(msg, " effort")
}

func agyErrorOutputTokens(class routing.FailureClass, env agyErrorEnvelope, exitCode int) *int {
	if env.OutputTokens != nil {
		return env.OutputTokens
	}
	noTurns := env.NumTurns != nil && *env.NumTurns == 0
	if noTurns && strings.TrimSpace(env.Response) == "" && isAgyZeroTokenPreTurn(class, exitCode) {
		return intPtr(0)
	}
	return nil
}

func isAgyZeroTokenPreTurn(class routing.FailureClass, exitCode int) bool {
	if class == routing.FailureRejectedModel || class == routing.FailureAuthRequired {
		return true
	}
	return class == routing.FailureQuotaExhausted && exitCode == 3
}

func classifyAgyStderrLines(stderr string) routing.FailureClass {
	for _, rawLine := range strings.Split(stderr, "\n") {
		line := normalizeFailureText(rawLine)
		if !strings.HasPrefix(line, "error:") {
			continue
		}
		if class := classifyAgyErrorMessage(line); class != routing.FailureUnrecognized {
			return class
		}
	}
	return routing.FailureUnrecognized
}

func normalizeFailureText(s string) string {
	s = strings.ReplaceAll(s, "\u2019", "'")
	s = strings.ReplaceAll(s, "\u2018", "'")
	return strings.ToLower(strings.TrimSpace(s))
}

func containsAny(haystack string, needles ...string) bool {
	for _, needle := range needles {
		if strings.Contains(haystack, needle) {
			return true
		}
	}
	return false
}

func tokensFromResult(res *DispatchResult) *int {
	if res == nil || res.OutputTokens == nil {
		return nil
	}
	return nonNegIntPtr(res.OutputTokens)
}

func intPtr(v int) *int { return &v }
