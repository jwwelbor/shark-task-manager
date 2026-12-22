package runner

import (
	"context"
	"fmt"
	"testing"
)

// =============================================================================
// Test infrastructure: helpers specific to CodexDispatcher
// =============================================================================

// newTestCodexDispatcher creates a CodexDispatcher with a recording cmdFactory and
// a successful lookPathFunc so tests don't need the real codex binary.
func newTestCodexDispatcher(captured *capturedCmd) *CodexDispatcher {
	return &CodexDispatcher{
		cmdFactory:   recordingFactory(captured),
		lookPathFunc: successLookPath,
	}
}

// =============================================================================
// Name() tests
// =============================================================================

func TestCodexDispatcher_Name(t *testing.T) {
	d := NewCodexDispatcher()
	if d.Name() != "codex" {
		t.Errorf("Name() = %q, want %q", d.Name(), "codex")
	}
}

func TestCodexDispatcher_Name_NotEmpty(t *testing.T) {
	d := NewCodexDispatcher()
	if d.Name() == "" {
		t.Error("Name() must not return empty string")
	}
	if d.Name() == "claude" {
		t.Error("Name() must return 'codex', not 'claude'")
	}
}

func TestCodexDispatcher_Name_NotClaude(t *testing.T) {
	d := NewCodexDispatcher()
	if d.Name() == "claude" || d.Name() == "anthropic" {
		t.Errorf("Name() = %q; CodexDispatcher must not identify as claude/anthropic", d.Name())
	}
}

// =============================================================================
// Basic command structure tests
// =============================================================================

func TestCodexDispatcher_BasicCommand_BinaryName(t *testing.T) {
	var captured capturedCmd
	d := newTestCodexDispatcher(&captured)

	_, _ = d.Dispatch(context.Background(), DispatchInput{
		Instruction: "implement the feature",
		EntityKey:   "E07-F01-001",
	})

	if captured.name != "codex" {
		t.Errorf("binary name = %q, want %q", captured.name, "codex")
	}
}

func TestCodexDispatcher_BasicCommand_ExecSubcommand(t *testing.T) {
	var captured capturedCmd
	d := newTestCodexDispatcher(&captured)

	_, _ = d.Dispatch(context.Background(), DispatchInput{
		Instruction: "implement the feature",
	})

	if len(captured.args) == 0 || captured.args[0] != "exec" {
		t.Errorf("expected args[0] = 'exec', got %v", captured.args)
	}
}

func TestCodexDispatcher_BasicCommand_WorkspaceWriteSandboxFlag(t *testing.T) {
	var captured capturedCmd
	d := newTestCodexDispatcher(&captured)

	_, _ = d.Dispatch(context.Background(), DispatchInput{
		Instruction: "test",
	})

	if !containsConsecutive(captured.args, "-s", "workspace-write") || containsArg(captured.args, "--full-auto") {
		t.Errorf("expected '-s workspace-write' without '--full-auto', got %v", captured.args)
	}
}

func TestCodexDispatcher_BasicCommand_SkipGitRepoCheckFlag(t *testing.T) {
	var captured capturedCmd
	d := newTestCodexDispatcher(&captured)

	_, _ = d.Dispatch(context.Background(), DispatchInput{
		Instruction: "test",
	})

	if !containsArg(captured.args, "--skip-git-repo-check") {
		t.Errorf("expected '--skip-git-repo-check' in args, got %v", captured.args)
	}
}

func TestCodexDispatcher_BasicCommand_InstructionIsLastArg(t *testing.T) {
	var captured capturedCmd
	d := newTestCodexDispatcher(&captured)

	instruction := "implement the feature"
	_, _ = d.Dispatch(context.Background(), DispatchInput{
		Instruction: instruction,
	})

	if len(captured.args) == 0 {
		t.Fatal("no args captured")
	}
	last := captured.args[len(captured.args)-1]
	if last != instruction {
		t.Errorf("last arg = %q, want instruction %q", last, instruction)
	}
}

func TestCodexDispatcher_BasicCommand_InstructionAsSingleArg(t *testing.T) {
	var captured capturedCmd
	d := newTestCodexDispatcher(&captured)

	instruction := "implement the feature with spaces"
	_, _ = d.Dispatch(context.Background(), DispatchInput{
		Instruction: instruction,
	})

	// Instruction must be passed as a single argument (not split by whitespace)
	for _, arg := range captured.args {
		if arg == "implement" {
			t.Errorf("instruction was split on whitespace; found 'implement' as separate arg in %v", captured.args)
			break
		}
	}

	last := captured.args[len(captured.args)-1]
	if last != instruction {
		t.Errorf("instruction not passed as single arg: last=%q, want %q", last, instruction)
	}
}

func TestCodexDispatcher_BasicCommand_InstructionWithNewlines(t *testing.T) {
	var captured capturedCmd
	d := newTestCodexDispatcher(&captured)

	instruction := "line one\nline two\nline three"
	_, _ = d.Dispatch(context.Background(), DispatchInput{
		Instruction: instruction,
	})

	last := captured.args[len(captured.args)-1]
	if last != instruction {
		t.Errorf("multi-line instruction split: got %q, want %q", last, instruction)
	}
}

func TestCodexDispatcher_BasicCommand_NoShellExpansion(t *testing.T) {
	var captured capturedCmd
	d := newTestCodexDispatcher(&captured)

	instruction := `"quoted" $HOME ` + "`backtick`"
	_, _ = d.Dispatch(context.Background(), DispatchInput{
		Instruction: instruction,
	})

	last := captured.args[len(captured.args)-1]
	if last != instruction {
		t.Errorf("shell metacharacters were expanded: got %q, want %q", last, instruction)
	}
}

// =============================================================================
// Model flag tests
// =============================================================================

func TestCodexDispatcher_ModelOverride(t *testing.T) {
	var captured capturedCmd
	d := newTestCodexDispatcher(&captured)

	_, _ = d.Dispatch(context.Background(), DispatchInput{
		Instruction: "test",
		Model:       "synthetic-codex-model",
	})

	if !containsConsecutive(captured.args, "-m", "synthetic-codex-model") {
		t.Errorf("expected '-m synthetic-codex-model' in args, got %v", captured.args)
	}
}

func TestCodexDispatcher_ModelOverride_Empty_NotAdded(t *testing.T) {
	var captured capturedCmd
	d := newTestCodexDispatcher(&captured)

	_, _ = d.Dispatch(context.Background(), DispatchInput{
		Instruction: "test",
		Model:       "",
	})

	if containsArg(captured.args, "-m") {
		t.Errorf("-m must NOT appear when Model is empty, got %v", captured.args)
	}
}

func TestCodexDispatcher_ModelOverride_DifferentModels(t *testing.T) {
	tests := []string{"synthetic-codex-model-a", "synthetic-codex-model-b", "synthetic-codex-model-c"}

	for _, model := range tests {
		t.Run(model, func(t *testing.T) {
			var captured capturedCmd
			d := newTestCodexDispatcher(&captured)

			_, _ = d.Dispatch(context.Background(), DispatchInput{
				Instruction: "test",
				Model:       model,
			})

			if !containsConsecutive(captured.args, "-m", model) {
				t.Errorf("expected '-m %s' in args, got %v", model, captured.args)
			}
		})
	}
}

func TestCodexDispatcher_ModelFlag_AppearsBeforeInstruction(t *testing.T) {
	var captured capturedCmd
	d := newTestCodexDispatcher(&captured)

	_, _ = d.Dispatch(context.Background(), DispatchInput{
		Instruction: "test instruction",
		Model:       "synthetic-codex-model",
	})

	// Find positions of -m and instruction
	mIdx := -1
	instrIdx := -1
	for i, arg := range captured.args {
		if arg == "-m" {
			mIdx = i
		}
		if arg == "test instruction" {
			instrIdx = i
		}
	}

	if mIdx == -1 {
		t.Fatal("'-m' flag not found in args")
	}
	if instrIdx == -1 {
		t.Fatal("instruction not found in args")
	}
	if mIdx > instrIdx {
		t.Errorf("-m flag (pos %d) must appear before instruction (pos %d)", mIdx, instrIdx)
	}
}

// =============================================================================
// WorkingDir tests
// =============================================================================

func TestCodexDispatcher_WorkingDir_Set(t *testing.T) {
	var captured capturedCmd
	d := newTestCodexDispatcher(&captured)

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

func TestCodexDispatcher_WorkingDir_Empty_NotSet(t *testing.T) {
	var captured capturedCmd
	d := newTestCodexDispatcher(&captured)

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

func TestCodexDispatcher_WorkingDir_WithSpaces(t *testing.T) {
	var captured capturedCmd
	d := newTestCodexDispatcher(&captured)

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
// No disallowed tools tests (codex does not support claude's --disallowedTools flag)
// =============================================================================

func TestCodexDispatcher_NoDisallowedToolsFlag(t *testing.T) {
	var captured capturedCmd
	d := newTestCodexDispatcher(&captured)

	_, _ = d.Dispatch(context.Background(), DispatchInput{
		Instruction:     "test",
		DisallowedTools: []string{"Bash(rm -rf*)"},
	})

	// Codex does not support --disallowedTools; it must not appear in args
	if containsArg(captured.args, "--disallowedTools") {
		t.Errorf("--disallowedTools must NOT appear in codex args, got %v", captured.args)
	}
}

func TestCodexDispatcher_NoAllowedToolsFlag(t *testing.T) {
	var captured capturedCmd
	d := newTestCodexDispatcher(&captured)

	_, _ = d.Dispatch(context.Background(), DispatchInput{
		Instruction:  "test",
		AllowedTools: []string{"Read", "Write"},
	})

	// Codex does not support --allowedTools in the same format; it must not appear
	if containsArg(captured.args, "--allowedTools") {
		t.Errorf("--allowedTools must NOT appear in codex args, got %v", captured.args)
	}
}

// =============================================================================
// Interface compliance test
// =============================================================================

func TestCodexDispatcher_ImplementsAgentDispatcher(t *testing.T) {
	// Compile-time check: CodexDispatcher must implement AgentDispatcher.
	// If this doesn't compile, the interface is not satisfied.
	var _ AgentDispatcher = (*CodexDispatcher)(nil)
}

// =============================================================================
// Table-driven scenarios
// =============================================================================

func TestCodexDispatcher_ModelScenarios(t *testing.T) {
	tests := []struct {
		name         string
		model        string
		expectMFlag  bool
		expectedArgs []string
	}{
		{
			name:        "no model",
			model:       "",
			expectMFlag: false,
		},
		{
			name:         "first synthetic model",
			model:        "synthetic-codex-model-a",
			expectMFlag:  true,
			expectedArgs: []string{"-m", "synthetic-codex-model-a"},
		},
		{
			name:         "second synthetic model",
			model:        "synthetic-codex-model-b",
			expectMFlag:  true,
			expectedArgs: []string{"-m", "synthetic-codex-model-b"},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var captured capturedCmd
			d := newTestCodexDispatcher(&captured)

			_, _ = d.Dispatch(context.Background(), DispatchInput{
				Instruction: "test",
				Model:       tt.model,
			})

			if tt.expectMFlag {
				if !containsConsecutive(captured.args, "-m", tt.model) {
					t.Errorf("expected '-m %s' in args, got %v", tt.model, captured.args)
				}
			} else {
				if containsArg(captured.args, "-m") {
					t.Errorf("-m must NOT appear when model is empty, got %v", captured.args)
				}
			}
		})
	}
}

func TestCodexDispatcher_RequiredFlagsAlwaysPresent(t *testing.T) {
	// Verify required flags and no removed --full-auto flag regardless of input

	instructions := []string{
		"simple instruction",
		"",
		"instruction with\nnewlines",
		`instruction with "quotes"`,
	}

	for _, instruction := range instructions {
		t.Run(fmt.Sprintf("instruction=%q", instruction), func(t *testing.T) {
			var captured capturedCmd
			d := newTestCodexDispatcher(&captured)

			_, _ = d.Dispatch(context.Background(), DispatchInput{
				Instruction: instruction,
			})

			if !containsArg(captured.args, "exec") || !containsArg(captured.args, "--skip-git-repo-check") {
				t.Errorf("missing 'exec' or '--skip-git-repo-check' in args %v", captured.args)
			}
			if !containsConsecutive(captured.args, "-s", "workspace-write") || containsArg(captured.args, "--full-auto") {
				t.Errorf("expected '-s workspace-write' without '--full-auto' in args %v", captured.args)
			}
		})
	}
}
