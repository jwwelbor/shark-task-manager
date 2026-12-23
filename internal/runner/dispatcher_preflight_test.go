package runner

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestDispatcherPreflightChecksExecutableAndModelSelector(t *testing.T) {
	for _, tc := range []struct {
		name      string
		preflight func(DispatchInput) error
	}{
		{
			name: "claude",
			preflight: func(input DispatchInput) error {
				return (&ClaudeDispatcher{lookPathFunc: func(string) (string, error) { return "/bin/claude", nil }}).Preflight(input)
			},
		},
		{
			name: "codex",
			preflight: func(input DispatchInput) error {
				return (&CodexDispatcher{lookPathFunc: func(string) (string, error) { return "/bin/codex", nil }}).Preflight(input)
			},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if err := tc.preflight(DispatchInput{Model: "model-selector"}); err != nil {
				t.Fatalf("valid selector rejected: %v", err)
			}
			if err := tc.preflight(DispatchInput{Model: "bad\x00selector"}); err == nil || !strings.Contains(err.Error(), "NUL") {
				t.Fatalf("invalid selector error = %v, want NUL diagnostic", err)
			}
		})
	}
}

func TestDispatcherPreflightRejectsMissingExecutable(t *testing.T) {
	missing := errors.New("not on PATH")
	claude := &ClaudeDispatcher{lookPathFunc: func(string) (string, error) { return "", missing }}
	if err := claude.Preflight(DispatchInput{Model: "model"}); err == nil || !strings.Contains(err.Error(), "claude") {
		t.Fatalf("Claude preflight error = %v, want missing executable", err)
	}
	codex := &CodexDispatcher{lookPathFunc: func(string) (string, error) { return "", missing }}
	if err := codex.Preflight(DispatchInput{Model: "model"}); err == nil || !strings.Contains(err.Error(), "codex") {
		t.Fatalf("Codex preflight error = %v, want missing executable", err)
	}
}

func TestDispatchPreflight_EffortAndNULSafety(t *testing.T) {
	cases := []struct {
		name    string
		input   DispatchInput
		wantErr string
		isNUL   bool
	}{
		{name: "empty effort", input: DispatchInput{Model: "m", Effort: ""}},
		{name: "low effort", input: DispatchInput{Model: "m", Effort: "low"}},
		{name: "medium effort", input: DispatchInput{Model: "m", Effort: "medium"}},
		{name: "high effort", input: DispatchInput{Model: "m", Effort: "high"}},
		{name: "xhigh effort", input: DispatchInput{Model: "m", Effort: "xhigh"}},
		{name: "normalized uppercase and spaces", input: DispatchInput{Model: "m", Effort: " HIGH "}},
		{name: "invalid effort", input: DispatchInput{Model: "m", Effort: "extreme"}, wantErr: "invalid effort"},
		{name: "raw NUL in model", input: DispatchInput{Model: "bad\x00model", Effort: "low"}, wantErr: "NUL", isNUL: true},
		{name: "raw NUL in effort", input: DispatchInput{Model: "m", Effort: "high\x00"}, wantErr: "NUL", isNUL: true},
	}

	dispatchers := []struct {
		name      string
		preflight func(DispatchInput) error
	}{
		{
			name: "claude",
			preflight: func(input DispatchInput) error {
				return (&ClaudeDispatcher{lookPathFunc: func(string) (string, error) { return "/bin/claude", nil }}).Preflight(input)
			},
		},
		{
			name: "codex",
			preflight: func(input DispatchInput) error {
				return (&CodexDispatcher{lookPathFunc: func(string) (string, error) { return "/bin/codex", nil }}).Preflight(input)
			},
		},
	}

	for _, d := range dispatchers {
		t.Run(d.name, func(t *testing.T) {
			assertPreflightCases(t, d.preflight, cases)
		})
	}
}

func assertPreflightCases(t *testing.T, preflight func(DispatchInput) error, cases []struct {
	name    string
	input   DispatchInput
	wantErr string
	isNUL   bool
}) {
	t.Helper()
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			err := preflight(tc.input)
			if tc.wantErr == "" {
				if err != nil {
					t.Fatalf("unexpected error for %+v: %v", tc.input, err)
				}
				return
			}
			if err == nil || !strings.Contains(err.Error(), tc.wantErr) {
				t.Fatalf("error = %v, want substring %q", err, tc.wantErr)
			}
			if tc.isNUL && !errors.Is(err, errShellQuoteNUL) {
				t.Fatalf("error = %v, want errShellQuoteNUL", err)
			}
		})
	}
}

func TestDispatch_RejectsInvalidAndCredentialEffortWithoutSubprocess(t *testing.T) {
	const secret = "disp_secret_456"
	marker := filepath.Join(t.TempDir(), "launched")
	fakeBin := t.TempDir()
	for _, name := range []string{"claude", "codex"} {
		script := "#!/bin/sh\necho launched > " + marker + "\nexit 0\n"
		if err := os.WriteFile(filepath.Join(fakeBin, name), []byte(script), 0o700); err != nil {
			t.Fatalf("write fake %s: %v", name, err)
		}
	}
	dispatchers := []struct {
		name     string
		dispatch func(DispatchInput) error
	}{
		{
			name: "claude",
			dispatch: func(input DispatchInput) error {
				d := &ClaudeDispatcher{lookPathFunc: func(string) (string, error) { return filepath.Join(fakeBin, "claude"), nil }}
				_, err := d.Dispatch(context.Background(), input)
				return err
			},
		},
		{
			name: "codex",
			dispatch: func(input DispatchInput) error {
				d := &CodexDispatcher{lookPathFunc: func(string) (string, error) { return filepath.Join(fakeBin, "codex"), nil }}
				_, err := d.Dispatch(context.Background(), input)
				return err
			},
		},
	}
	for _, d := range dispatchers {
		for _, effort := range []string{"extreme", "password=" + secret} {
			t.Run(d.name+"/"+effort, func(t *testing.T) {
				err := d.dispatch(DispatchInput{Model: "test-model", Effort: effort, Instruction: "hi"})
				if err == nil || !strings.Contains(err.Error(), "invalid effort") {
					t.Fatalf("error = %v, want invalid effort", err)
				}
				if strings.Contains(err.Error(), secret) {
					t.Fatalf("error leaked secret: %v", err)
				}
				if _, statErr := os.Stat(marker); !errors.Is(statErr, os.ErrNotExist) {
					t.Fatalf("expected subprocess not to start; marker stat err = %v", statErr)
				}
			})
		}
	}
}
