package runner

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"testing"
	"time"
)

// =============================================================================
// TC-014: WorkingDir sets cmd.Dir
// =============================================================================

func TestClaudeDispatcher_WorkingDir_Set(t *testing.T) {
	var captured capturedCmd
	d := newTestDispatcher(&captured)

	_, _ = d.Dispatch(context.Background(), DispatchInput{
		Instruction: "test",
		WorkingDir:  "/tmp/worktree-E07-F01-001",
	})

	if captured.cmd == nil {
		t.Fatal("cmdFactory was not called")
	}
	if captured.cmd.Dir != "/tmp/worktree-E07-F01-001" {
		t.Errorf("cmd.Dir = %q, want %q", captured.cmd.Dir, "/tmp/worktree-E07-F01-001")
	}
}

func TestClaudeDispatcher_WorkingDir_Empty_NotSet(t *testing.T) {
	var captured capturedCmd
	d := newTestDispatcher(&captured)

	_, _ = d.Dispatch(context.Background(), DispatchInput{
		Instruction: "test",
		WorkingDir:  "",
	})

	if captured.cmd == nil {
		t.Fatal("cmdFactory was not called")
	}
	if captured.cmd.Dir != "" {
		t.Errorf("cmd.Dir should not be set when WorkingDir is empty, got %q", captured.cmd.Dir)
	}
}

func TestClaudeDispatcher_WorkingDir_WithSpaces(t *testing.T) {
	var captured capturedCmd
	d := newTestDispatcher(&captured)

	_, _ = d.Dispatch(context.Background(), DispatchInput{
		Instruction: "test",
		WorkingDir:  "/home/user/my project",
	})

	if captured.cmd == nil {
		t.Fatal("cmdFactory was not called")
	}
	if captured.cmd.Dir != "/home/user/my project" {
		t.Errorf("cmd.Dir = %q, want %q", captured.cmd.Dir, "/home/user/my project")
	}
}

// =============================================================================
// TC-015: Context cancellation kills subprocess
// =============================================================================

// claudeReply is the provider envelope the claude CLI prints for a reply.
func claudeReply(text string) string {
	raw, _ := json.Marshal(map[string]any{"type": "result", "subtype": "success", "is_error": false, "result": text})
	return string(raw)
}

// TestHelperProcess is invoked by tests via exec.Command(os.Args[0], "-test.run=TestHelperProcess").
// It checks GO_TEST_HELPER_PROCESS=1 before acting.
func TestHelperProcess(t *testing.T) {
	if os.Getenv("GO_TEST_HELPER_PROCESS") != "1" {
		return
	}

	// Find the helper action from args after "--"
	args := os.Args
	for i, arg := range args {
		if arg == "--" {
			args = args[i+1:]
			break
		}
	}

	if len(args) == 0 {
		os.Exit(0)
	}

	switch args[0] {
	case "sleep":
		// Sleep for a long time (to be killed by context cancellation)
		time.Sleep(30 * time.Second)
		os.Exit(0)
	case "exit", "stdout", "stderr":
		helperSimple(args)
		os.Exit(0)
	case "repeat_stdout", "repeat_stderr":
		helperRepeat(t, args)
		os.Exit(0)
	case "both":
		helperBoth(args)
		os.Exit(0)
	case "invalid_utf8_envelope":
		fmt.Printf(`{"type":"result","subtype":"success","is_error":false,"result":"%s"}`, []byte{0xff})
		os.Exit(0)
	default:
		os.Exit(0)
	}
}

func helperSimple(args []string) {
	switch args[0] {
	case "exit":
		code := 0
		if len(args) > 1 {
			_, _ = fmt.Sscanf(args[1], "%d", &code)
		}
		os.Exit(code)
	case "stdout":
		if len(args) > 1 {
			fmt.Print(args[1])
		}
	case "stderr":
		if len(args) > 1 {
			fmt.Fprint(os.Stderr, args[1])
		}
	}
}

func helperRepeat(t *testing.T, args []string) {
	t.Helper()
	if len(args) <= 1 {
		return
	}
	n, err := strconv.Atoi(args[1])
	if err != nil {
		t.Fatalf("parse repeat length: %v", err)
	}
	if args[0] == "repeat_stdout" {
		fmt.Print(strings.Repeat("x", n))
	} else {
		fmt.Fprint(os.Stderr, strings.Repeat("x", n))
	}
}

func helperBoth(args []string) {
	if len(args) > 1 {
		fmt.Print(args[1])
	}
	if len(args) > 2 {
		fmt.Fprint(os.Stderr, args[2])
	}
}

// helperCommand returns an exec.Cmd pointing at the test binary's TestHelperProcess.
func helperCommand(t *testing.T, action string, args ...string) func(ctx context.Context, name string, a ...string) *exec.Cmd {
	t.Helper()
	coverageDir := t.TempDir()
	return func(ctx context.Context, _ string, _ ...string) *exec.Cmd {
		cs := []string{"-test.run=TestHelperProcess", "--"}
		cs = append(cs, action)
		cs = append(cs, args...)
		cmd := exec.CommandContext(ctx, os.Args[0], cs...)
		cmd.Env = []string{"GO_TEST_HELPER_PROCESS=1", "GOCOVERDIR=" + coverageDir}
		return cmd
	}
}

func TestClaudeDispatcher_ContextCancellation(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())

	d := &ClaudeDispatcher{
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

func TestClaudeDispatcher_ContextAlreadyCancelled(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel() // Cancel before Dispatch

	d := &ClaudeDispatcher{
		cmdFactory:   helperCommand(t, "sleep"),
		lookPathFunc: successLookPath,
	}

	_, err := d.Dispatch(ctx, DispatchInput{Instruction: "test"})
	if err == nil {
		t.Error("Dispatch must return error when context is already cancelled")
	}
}

// =============================================================================
// TC-016: ToolNotFoundError returned when claude not on PATH
// =============================================================================

func TestClaudeDispatcher_ToolNotFound(t *testing.T) {
	d := &ClaudeDispatcher{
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
	if toolErr.Tool != "claude" {
		t.Errorf("ToolNotFoundError.Tool = %q, want %q", toolErr.Tool, "claude")
	}
	if !strings.Contains(err.Error(), "claude") {
		t.Errorf("error message must contain 'claude': %q", err.Error())
	}
}

func TestClaudeDispatcher_ToolNotFound_ConstructionSucceeds(t *testing.T) {
	// Construction must succeed even when claude is not on PATH.
	// Validation happens at dispatch time (lazy), not at construction time.
	d := NewClaudeDispatcher()
	if d == nil {
		t.Error("NewClaudeDispatcher() must not return nil")
	}
}

// =============================================================================
// TC-017: DispatchResult captures stdout and stderr separately
// =============================================================================

func TestClaudeDispatcher_OutputCapture_Stdout(t *testing.T) {
	d := &ClaudeDispatcher{
		cmdFactory:   helperCommand(t, "stdout", claudeReply("hello stdout")),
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

func TestClaudeDispatcher_OutputCapture_Stderr(t *testing.T) {
	d := &ClaudeDispatcher{
		cmdFactory:   helperCommand(t, "both", claudeReply("ok"), "hello stderr"),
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

func TestClaudeDispatcher_OutputCapture_BothStreams(t *testing.T) {
	d := &ClaudeDispatcher{
		cmdFactory:   helperCommand(t, "both", claudeReply("hello stdout"), "hello stderr"),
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
// TC-018: DispatchResult captures non-zero exit code
// =============================================================================

func TestClaudeDispatcher_ExitCodeCapture_NonZero(t *testing.T) {
	d := &ClaudeDispatcher{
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

func TestClaudeDispatcher_ExitCodeCapture_Zero(t *testing.T) {
	d := &ClaudeDispatcher{
		cmdFactory:   helperCommand(t, "stdout", claudeReply("ok")),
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
// TC-019: DispatchResult.Duration captures wall-clock execution time
// =============================================================================

func TestClaudeDispatcher_Duration(t *testing.T) {
	d := &ClaudeDispatcher{
		cmdFactory:   helperCommand(t, "stdout", claudeReply("ok")),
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
// TC-020: DispatchResult.Command contains the executed command string
// =============================================================================

func TestClaudeDispatcher_CommandString(t *testing.T) {
	var captured capturedCmd
	d := newTestDispatcher(&captured)

	result, _ := d.Dispatch(context.Background(), DispatchInput{Instruction: "test instruction"})

	if result == nil {
		t.Fatal("expected non-nil result")
	}
	if result.Command == "" {
		t.Error("DispatchResult.Command must not be empty")
	}
	if !strings.Contains(result.Command, "claude") {
		t.Errorf("Command must contain 'claude': %q", result.Command)
	}
	if !strings.Contains(result.Command, "-p") {
		t.Errorf("Command must contain '-p': %q", result.Command)
	}
	if !strings.Contains(result.Command, "--output-format") {
		t.Errorf("Command must contain '--output-format': %q", result.Command)
	}
}

// =============================================================================
// Helper utilities for argument inspection
// =============================================================================

// containsArg reports whether flag appears in args.
func containsArg(args []string, flag string) bool {
	for _, a := range args {
		if a == flag {
			return true
		}
	}
	return false
}

// containsConsecutive reports whether flag immediately followed by value appears in args.
func containsConsecutive(args []string, flag, value string) bool {
	for i := 0; i < len(args)-1; i++ {
		if args[i] == flag && args[i+1] == value {
			return true
		}
	}
	return false
}

// containsFlag reports whether "--flag value" pair appears anywhere in args.
func containsFlag(args []string, flag, value string) bool {
	return containsConsecutive(args, flag, value)
}

// countFlag counts how many times flag appears in args.
func countFlag(args []string, flag string) int {
	count := 0
	for _, a := range args {
		if a == flag {
			count++
		}
	}
	return count
}
