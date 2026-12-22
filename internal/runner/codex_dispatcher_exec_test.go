package runner

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"
)

// =============================================================================
// ToolNotFoundError tests
// =============================================================================

func TestCodexDispatcher_ToolNotFound(t *testing.T) {
	d := &CodexDispatcher{
		cmdFactory:   nil, // should never be called
		lookPathFunc: failedLookPath,
	}

	result, err := d.Dispatch(context.Background(), DispatchInput{Instruction: "test"})

	if result != nil {
		t.Errorf("expected nil result, got %v", result)
	}
	if err == nil {
		t.Fatal("expected error, got nil")
	}

	var toolErr *ToolNotFoundError
	if !errors.As(err, &toolErr) {
		t.Fatalf("expected *ToolNotFoundError, got %T: %v", err, err)
	}
	if toolErr.Tool != "codex" {
		t.Errorf("ToolNotFoundError.Tool = %q, want %q", toolErr.Tool, "codex")
	}
	if !strings.Contains(err.Error(), "codex") {
		t.Errorf("error message must contain 'codex': %q", err.Error())
	}
}

func TestCodexDispatcher_ToolNotFound_ConstructionSucceeds(t *testing.T) {
	// Construction must succeed even when codex is not on PATH.
	// Validation happens at dispatch time (lazy), not at construction time.
	d := NewCodexDispatcher()
	if d == nil {
		t.Error("NewCodexDispatcher() must not return nil")
	}
}

func TestCodexDispatcher_ToolNotFound_ErrorMessage(t *testing.T) {
	d := &CodexDispatcher{
		cmdFactory:   nil,
		lookPathFunc: failedLookPath,
	}

	_, err := d.Dispatch(context.Background(), DispatchInput{Instruction: "test"})
	if err == nil {
		t.Fatal("expected error")
	}

	msg := err.Error()
	if !strings.Contains(msg, "codex") {
		t.Errorf("error message %q does not contain 'codex'", msg)
	}
	if !strings.Contains(msg, "PATH") {
		t.Errorf("error message %q does not mention PATH", msg)
	}
}

// =============================================================================
// Context cancellation tests
// =============================================================================

func TestCodexDispatcher_ContextCancellation(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())

	d := &CodexDispatcher{
		cmdFactory:   helperCommand(t, "sleep"),
		lookPathFunc: successLookPath,
	}

	// Cancel context immediately after launching dispatch
	done := make(chan struct{})
	var dispatchErr error
	go func() {
		defer close(done)
		_, dispatchErr = d.Dispatch(ctx, DispatchInput{Instruction: "test"})
	}()

	// Cancel shortly after starting
	cancel()

	select {
	case <-done:
		// Good — dispatch returned
	case <-time.After(5 * time.Second):
		t.Fatal("Dispatch did not return after context cancellation (timeout)")
	}

	if dispatchErr == nil {
		t.Error("Dispatch must return non-nil error when context is cancelled")
	}
}

func TestCodexDispatcher_ContextAlreadyCancelled(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel() // Cancel before Dispatch

	d := &CodexDispatcher{
		cmdFactory:   helperCommand(t, "sleep"),
		lookPathFunc: successLookPath,
	}

	_, err := d.Dispatch(ctx, DispatchInput{Instruction: "test"})
	if err == nil {
		t.Error("Dispatch must return error when context is already cancelled")
	}
}

// =============================================================================
// Output capture tests
// =============================================================================

func TestCodexDispatcher_OutputCapture_Stdout(t *testing.T) {
	d := &CodexDispatcher{
		cmdFactory:   helperCommand(t, "stdout", "hello stdout"),
		lookPathFunc: successLookPath,
	}

	result, err := d.Dispatch(context.Background(), DispatchInput{Instruction: "test"})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if result == nil {
		t.Fatal("expected non-nil result")
	}

	if !strings.Contains(result.Stdout, "hello stdout") {
		t.Errorf("Stdout = %q, want it to contain %q", result.Stdout, "hello stdout")
	}
	if strings.Contains(result.Stderr, "hello stdout") {
		t.Errorf("stdout content appeared in Stderr: %q", result.Stderr)
	}
}

func TestCodexDispatcher_OutputCapture_Stderr(t *testing.T) {
	d := &CodexDispatcher{
		cmdFactory:   helperCommand(t, "stderr", "hello stderr"),
		lookPathFunc: successLookPath,
	}

	result, err := d.Dispatch(context.Background(), DispatchInput{Instruction: "test"})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if result == nil {
		t.Fatal("expected non-nil result")
	}

	if !strings.Contains(result.Stderr, "hello stderr") {
		t.Errorf("Stderr = %q, want it to contain %q", result.Stderr, "hello stderr")
	}
	if strings.Contains(result.Stdout, "hello stderr") {
		t.Errorf("stderr content appeared in Stdout: %q", result.Stdout)
	}
}

func TestCodexDispatcher_OutputCapture_BothStreams(t *testing.T) {
	d := &CodexDispatcher{
		cmdFactory:   helperCommand(t, "both", "hello stdout", "hello stderr"),
		lookPathFunc: successLookPath,
	}

	result, err := d.Dispatch(context.Background(), DispatchInput{Instruction: "test"})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if result == nil {
		t.Fatal("expected non-nil result")
	}

	if !strings.Contains(result.Stdout, "hello stdout") {
		t.Errorf("Stdout = %q, want it to contain 'hello stdout'", result.Stdout)
	}
	if !strings.Contains(result.Stderr, "hello stderr") {
		t.Errorf("Stderr = %q, want it to contain 'hello stderr'", result.Stderr)
	}
	// Streams must NOT be combined
	if strings.Contains(result.Stdout, "hello stderr") {
		t.Error("stderr content must not appear in Stdout")
	}
	if strings.Contains(result.Stderr, "hello stdout") {
		t.Error("stdout content must not appear in Stderr")
	}
}

// =============================================================================
// Exit code capture tests
// =============================================================================

func TestCodexDispatcher_ExitCodeCapture_NonZero(t *testing.T) {
	d := &CodexDispatcher{
		cmdFactory:   helperCommand(t, "exit", "2"),
		lookPathFunc: successLookPath,
	}

	result, err := d.Dispatch(context.Background(), DispatchInput{Instruction: "test"})

	// Either result or error must expose exit code 2
	if result != nil && result.ExitCode == 2 {
		// OK — exit code accessible via result
		return
	}

	if err != nil {
		var agentErr *AgentFailedError
		if errors.As(err, &agentErr) && agentErr.ExitCode == 2 {
			// OK — exit code accessible via error
			return
		}
	}

	t.Errorf("exit code 2 not accessible: result=%v, err=%v", result, err)
}

func TestCodexDispatcher_ExitCodeCapture_Zero(t *testing.T) {
	d := &CodexDispatcher{
		cmdFactory:   helperCommand(t, "exit", "0"),
		lookPathFunc: successLookPath,
	}

	result, err := d.Dispatch(context.Background(), DispatchInput{Instruction: "test"})

	if err != nil {
		t.Errorf("exit code 0 must not produce error, got: %v", err)
	}
	if result == nil {
		t.Fatal("expected non-nil result for exit code 0")
	}
	if result.ExitCode != 0 {
		t.Errorf("result.ExitCode = %d, want 0", result.ExitCode)
	}
}

// =============================================================================
// Duration tests
// =============================================================================

func TestCodexDispatcher_Duration(t *testing.T) {
	d := &CodexDispatcher{
		cmdFactory:   helperCommand(t, "exit", "0"),
		lookPathFunc: successLookPath,
	}

	result, err := d.Dispatch(context.Background(), DispatchInput{Instruction: "test"})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if result == nil {
		t.Fatal("expected non-nil result")
	}

	// Duration must be non-negative
	if result.Duration < 0 {
		t.Errorf("Duration = %v, must be >= 0", result.Duration)
	}

	// Duration must be reasonable (< 10 seconds for a no-op process)
	if result.Duration > 10*time.Second {
		t.Errorf("Duration = %v, unexpectedly large for no-op process", result.Duration)
	}
}

// =============================================================================
// Command string tests
// =============================================================================

func TestCodexDispatcher_CommandString(t *testing.T) {
	var captured capturedCmd
	d := newTestCodexDispatcher(&captured)

	result, _ := d.Dispatch(context.Background(), DispatchInput{Instruction: "test instruction"})

	if result == nil {
		t.Fatal("expected non-nil result")
	}
	if result.Command == "" {
		t.Error("DispatchResult.Command must not be empty")
	}
	if !strings.Contains(result.Command, "codex") {
		t.Errorf("Command must contain 'codex': %q", result.Command)
	}
	if !strings.Contains(result.Command, "exec") {
		t.Errorf("Command must contain 'exec': %q", result.Command)
	}
	if !containsConsecutive(strings.Fields(result.Command), "-s", "workspace-write") || strings.Contains(result.Command, "--full-auto") {
		t.Errorf("Command must contain '-s workspace-write' without '--full-auto': %q", result.Command)
	}
}

func TestCodexDispatcher_CommandString_ContainsInstruction(t *testing.T) {
	var captured capturedCmd
	d := newTestCodexDispatcher(&captured)

	result, _ := d.Dispatch(context.Background(), DispatchInput{Instruction: "my test instruction"})

	if result == nil {
		t.Fatal("expected non-nil result")
	}
	if !strings.Contains(result.Command, "my test instruction") {
		t.Errorf("Command must contain the instruction: %q", result.Command)
	}
}
