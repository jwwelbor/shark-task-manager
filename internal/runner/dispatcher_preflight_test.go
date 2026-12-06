package runner

import (
	"errors"
	"strings"
	"testing"
)

func TestDispatcherPreflightChecksExecutableAndModelSelector(t *testing.T) {
	for _, tc := range []struct {
		name      string
		preflight func(string) error
	}{
		{
			name: "claude",
			preflight: func(model string) error {
				return (&ClaudeDispatcher{lookPathFunc: func(string) (string, error) { return "/bin/claude", nil }}).Preflight(model)
			},
		},
		{
			name: "codex",
			preflight: func(model string) error {
				return (&CodexDispatcher{lookPathFunc: func(string) (string, error) { return "/bin/codex", nil }}).Preflight(model)
			},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if err := tc.preflight("model-selector"); err != nil {
				t.Fatalf("valid selector rejected: %v", err)
			}
			if err := tc.preflight("bad\x00selector"); err == nil || !strings.Contains(err.Error(), "NUL") {
				t.Fatalf("invalid selector error = %v, want NUL diagnostic", err)
			}
		})
	}
}

func TestDispatcherPreflightRejectsMissingExecutable(t *testing.T) {
	missing := errors.New("not on PATH")
	claude := &ClaudeDispatcher{lookPathFunc: func(string) (string, error) { return "", missing }}
	if err := claude.Preflight("model"); err == nil || !strings.Contains(err.Error(), "claude") {
		t.Fatalf("Claude preflight error = %v, want missing executable", err)
	}
	codex := &CodexDispatcher{lookPathFunc: func(string) (string, error) { return "", missing }}
	if err := codex.Preflight("model"); err == nil || !strings.Contains(err.Error(), "codex") {
		t.Fatalf("Codex preflight error = %v, want missing executable", err)
	}
}
