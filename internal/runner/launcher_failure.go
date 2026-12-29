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
		return classifyClaudeEnvelopeError(env, stderr), preservePositiveTokens(res, env.OutputTokens)
	}
	var envErr *InvalidProviderEnvelopeError
	if errors.As(err, &envErr) {
		return routing.FailureInvalidOutput, tokensFromResult(res)
	}
	if class, startupOnly := classifyClaudeStderr(stderr); class != routing.FailureUnrecognized {
		return class, stderrFailureTokens(res, stdout, startupOnly)
	}
	return routing.FailureUnrecognized, tokensFromResult(res)
}

// ClassifyCodex classifies a Codex CLI dispatch outcome without I/O.
func ClassifyCodex(res *DispatchResult, err error) (routing.FailureClass, *int) {
	if class, tokens, done := classifyCommonFailure(res, err); done {
		return class, tokens
	}
	stdout, stderr, _ := extractFailureOutput(res, err)
	class, startupOnly := classifyCodexStderr(stderr)
	if class == routing.FailureUnrecognized {
		return routing.FailureUnrecognized, tokensFromResult(res)
	}
	return class, stderrFailureTokens(res, stdout, startupOnly)
}

// ClassifyAgy classifies an agy CLI dispatch outcome without I/O.
func ClassifyAgy(res *DispatchResult, err error) (routing.FailureClass, *int) {
	if class, tokens, done := classifyCommonFailure(res, err); done {
		return class, tokens
	}
	stdout, stderr, exitCode := extractFailureOutput(res, err)
	if env, ok := parseAgyErrorEnvelope(stdout); ok {
		class := classifyAgyErrorMessage(env.ErrorMsg)
		return class, agyErrorOutputTokens(class, env, exitCode, res)
	}
	var envErr *InvalidProviderEnvelopeError
	if errors.As(err, &envErr) || strings.HasPrefix(strings.TrimSpace(stdout), "{") {
		return routing.FailureInvalidOutput, tokensFromResult(res)
	}
	if class, startupOnly := classifyAgyStderr(stderr); class != routing.FailureUnrecognized {
		return class, stderrFailureTokens(res, stdout, startupOnly && isAgyZeroTokenPreTurn(class, exitCode))
	}
	return routing.FailureUnrecognized, tokensFromResult(res)
}

func classifyCommonFailure(res *DispatchResult, err error) (routing.FailureClass, *int, bool) {
	if err == nil && (res == nil || res.ExitCode == 0) {
		return routing.FailureNone, tokensFromResult(res), true
	}
	var toolErr *ToolNotFoundError
	if errors.As(err, &toolErr) {
		return routing.FailureMissingCLI, preservePositiveTokens(res, intPtr(0)), true
	}
	if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
		return routing.FailureUnrecognized, tokensFromResult(res), true
	}
	return routing.FailureNone, nil, false
}

func stderrFailureTokens(res *DispatchResult, stdout string, startupOnly bool) *int {
	if pos := positiveResultTokens(res); pos != nil {
		return pos
	}
	if strings.TrimSpace(stdout) == "" && startupOnly {
		return intPtr(0)
	}
	return nil
}

func preservePositiveTokens(res *DispatchResult, derived *int) *int {
	resTok := positiveResultTokens(res)
	if resTok != nil && (derived == nil || *resTok > *derived) {
		return resTok
	}
	return derived
}

func positiveResultTokens(res *DispatchResult) *int {
	tok := tokensFromResult(res)
	if tok != nil && *tok > 0 {
		return tok
	}
	return nil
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
	if isLocalStorageQuotaError(msg) {
		return false
	}
	if env.APIErrorType == "rate_limit_error" || (env.APIErrorStatus != nil && *env.APIErrorStatus == 429) {
		return true
	}
	if strings.Contains(msg, "you've hit your") && strings.Contains(msg, "limit") {
		return true
	}
	return containsAny(msg, "usage limit", "rate limit", "out of extra usage", "api quota", "account quota", "model quota", "billing quota")
}

func classifyClaudeStderr(stderr string) (routing.FailureClass, bool) {
	lines := nonEmptyTrimmedLines(stderr)
	for idx, rawLine := range lines {
		class := classifyClaudeStderrLine(rawLine)
		if class != routing.FailureUnrecognized {
			return class, len(lines) == 1 && idx == 0
		}
	}
	return routing.FailureUnrecognized, false
}

func classifyClaudeStderrLine(rawLine string) routing.FailureClass {
	if strings.Contains(rawLine, "[claude-code:unrecognized_model]") {
		return routing.FailureRejectedModel
	}
	if strings.Contains(normalizeFailureText(rawLine), "not logged in · please run /login") {
		return routing.FailureAuthRequired
	}
	return routing.FailureUnrecognized
}

func classifyCodexStderr(stderr string) (routing.FailureClass, bool) {
	lines := nonEmptyTrimmedLines(stderr)
	matched := routing.FailureUnrecognized
	errIdx, errCount := -1, 0
	for i, rawLine := range lines {
		norm := normalizeFailureText(rawLine)
		if !strings.HasPrefix(norm, "error:") {
			continue
		}
		errCount++
		if class := classifyCodexErrorLine(norm); class != routing.FailureUnrecognized && matched == routing.FailureUnrecognized {
			matched, errIdx = class, i
		}
	}
	if matched == routing.FailureUnrecognized {
		return routing.FailureUnrecognized, false
	}
	startupOnly := errCount == 1 && errIdx == len(lines)-1 && isCodexStartupPrefix(lines[:errIdx])
	return matched, startupOnly
}

func isCodexStartupPrefix(prefix []string) bool {
	if allWarningLines(prefix) {
		return true
	}
	return isCodexBannerUserPrefix(prefix)
}

func allWarningLines(lines []string) bool {
	for _, line := range lines {
		if !strings.HasPrefix(normalizeFailureText(line), "warning:") {
			return false
		}
	}
	return true
}

func isCodexBannerUserPrefix(lines []string) bool {
	i := skipWarningLines(lines)
	if i+2 >= len(lines) || !strings.HasPrefix(normalizeFailureText(lines[i]), "openai codex ") || lines[i+1] != "--------" {
		return false
	}
	closeIdx := findCodexMetadataEnd(lines, i+2)
	if closeIdx < 0 || closeIdx+1 >= len(lines) || normalizeFailureText(lines[closeIdx+1]) != "user" {
		return false
	}
	return !hasCodexActivity(lines[closeIdx+2:])
}

func skipWarningLines(lines []string) int {
	i := 0
	for i < len(lines) && strings.HasPrefix(normalizeFailureText(lines[i]), "warning:") {
		i++
	}
	return i
}

func hasCodexActivity(lines []string) bool {
	for _, line := range lines {
		if isCodexActivityLine(line) {
			return true
		}
	}
	return false
}

func findCodexMetadataEnd(lines []string, start int) int {
	for i := start; i < len(lines); i++ {
		if lines[i] == "--------" {
			return i
		}
		colon := strings.IndexByte(lines[i], ':')
		if colon <= 0 {
			return -1
		}
	}
	return -1
}

func isCodexActivityLine(rawLine string) bool {
	norm := normalizeFailureText(rawLine)
	switch norm {
	case "thinking", "exec", "codex", "tokens used", "file update", "file update:", "apply_patch", "reconnecting...":
		return true
	}
	if strings.HasPrefix(norm, "diff --git ") || strings.HasPrefix(norm, "tool call") || strings.HasPrefix(norm, "process terminated") {
		return true
	}
	if strings.HasPrefix(norm, "mcp:") && !strings.HasPrefix(norm, "mcp startup:") {
		return true
	}
	return containsAny(norm, " succeeded in ", " exited ", " failed in ")
}

func classifyCodexErrorLine(line string) routing.FailureClass {
	if containsAny(line, "not logged in", "codex login", "invalid_api_key", "unauthorized") {
		return routing.FailureAuthRequired
	}
	if containsAny(line, "model is not supported", "model_not_found", "unsupported model", "invalid model", "unsupported reasoning effort") {
		return routing.FailureRejectedModel
	}
	if isLocalStorageQuotaError(line) {
		return routing.FailureUnrecognized
	}
	body := strings.TrimSpace(strings.TrimPrefix(line, "error:"))
	if strings.TrimSuffix(body, ".") == "quota exceeded" || containsAny(line, "you've hit your usage limit", "usage limit", "usage_limit_reached", "insufficient_quota", "current quota", "api quota", "account quota", "model quota", "billing quota") {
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
	if isLocalStorageQuotaError(msg) {
		return routing.FailureUnrecognized
	}
	if containsAny(msg, "resource_exhausted", "third-party quota", "quota reached for this model", "model quota", "api quota", "account quota", "provider quota", "billing quota", "rate limit", "usage limit", "too many requests") {
		return routing.FailureQuotaExhausted
	}
	return routing.FailureUnrecognized
}

func isLocalStorageQuotaError(msg string) bool {
	return containsAny(msg, "disk quota", "filesystem quota", "file system quota", "storage quota", "inode quota", "block quota", "edquot", "enospc", "no space left on device")
}

func isAgyRejectedModelText(msg string) bool {
	if containsAny(msg, "invalid model selection", "not recognized as a known model", "unknown model", "unsupported model", "unsupported effort") {
		return true
	}
	return strings.Contains(msg, "has no ") && strings.Contains(msg, " effort")
}

func agyErrorOutputTokens(class routing.FailureClass, env agyErrorEnvelope, exitCode int, res *DispatchResult) *int {
	if pos := preservePositiveTokens(res, env.OutputTokens); pos != nil && *pos > 0 {
		return pos
	}
	if agyEnvelopeShowsWork(env) {
		return nil
	}
	if env.OutputTokens != nil {
		return env.OutputTokens
	}
	if agyCanInferZeroTokens(class, env, exitCode) {
		return intPtr(0)
	}
	return nil
}

func agyCanInferZeroTokens(class routing.FailureClass, env agyErrorEnvelope, exitCode int) bool {
	return env.NumTurns != nil && *env.NumTurns == 0 && strings.TrimSpace(env.Response) == "" && isAgyZeroTokenPreTurn(class, exitCode)
}

func agyEnvelopeShowsWork(env agyErrorEnvelope) bool {
	if env.NumTurns != nil && *env.NumTurns > 0 {
		return true
	}
	if strings.TrimSpace(env.Response) != "" {
		return true
	}
	return env.ThinkingTokens != nil && *env.ThinkingTokens > 0
}

func isAgyZeroTokenPreTurn(class routing.FailureClass, exitCode int) bool {
	if class == routing.FailureRejectedModel || class == routing.FailureAuthRequired {
		return true
	}
	return class == routing.FailureQuotaExhausted && exitCode == 3
}

func classifyAgyStderr(stderr string) (routing.FailureClass, bool) {
	lines := nonEmptyTrimmedLines(stderr)
	for i, rawLine := range lines {
		norm := normalizeFailureText(rawLine)
		if !strings.HasPrefix(norm, "error:") {
			continue
		}
		if class := classifyAgyErrorMessage(norm); class != routing.FailureUnrecognized {
			return class, i == 0 && isAgyStartupTrailingLines(class, lines[1:])
		}
	}
	return routing.FailureUnrecognized, false
}

func isAgyStartupTrailingLines(class routing.FailureClass, trailing []string) bool {
	if len(trailing) == 0 {
		return true
	}
	if class != routing.FailureRejectedModel || normalizeFailureText(trailing[0]) != "available models:" {
		return false
	}
	for _, line := range trailing[1:] {
		if strings.HasPrefix(normalizeFailureText(line), "error:") {
			return false
		}
	}
	return true
}

func nonEmptyTrimmedLines(s string) []string {
	raw := strings.Split(s, "\n")
	out := make([]string, 0, len(raw))
	for _, line := range raw {
		if trimmed := strings.TrimSpace(line); trimmed != "" {
			out = append(out, trimmed)
		}
	}
	return out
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
