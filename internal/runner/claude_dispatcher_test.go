package runner

import (
	"context"
	"fmt"
	"github.com/stretchr/testify/require"
	"os/exec"
	"testing"
)

// =============================================================================
// Test infrastructure: cmdFactory and lookPathFunc overrides
// =============================================================================

// capturedCmd records what was passed to cmdFactory without executing a real subprocess.
type capturedCmd struct {
	name string
	args []string
	cmd  *exec.Cmd // the Cmd created (used to inspect Dir, etc.)
}

// recordingFactory returns a cmdFactory that records the command and returns a
// successful JSON-producing Cmd so tests can still call Start/Wait.
// captured is written on each factory call.
func recordingFactory(captured *capturedCmd) func(ctx context.Context, name string, args ...string) *exec.Cmd {
	return func(ctx context.Context, name string, args ...string) *exec.Cmd {
		captured.name = name
		captured.args = append([]string{}, args...) // defensive copy
		// Return a real Cmd pointing at a no-op process so Start/Wait succeed.
		// A deterministic result keeps command tests independent of the provider.
		cmd := exec.CommandContext(ctx, "printf", `%s`, `{"type":"result","subtype":"success","is_error":false,"result":"ok"}`)
		captured.cmd = cmd
		return cmd
	}
}

// failedLookPath returns a lookPathFunc that always reports the binary as missing.
func failedLookPath(string) (string, error) {
	return "", fmt.Errorf("not found")
}

// successLookPath returns a lookPathFunc that always reports the binary as found.
func successLookPath(file string) (string, error) {
	return "/usr/bin/" + file, nil
}

// newTestDispatcher creates a ClaudeDispatcher with a recording cmdFactory and
// a successful lookPathFunc so tests don't need the real claude binary.
func newTestDispatcher(captured *capturedCmd) *ClaudeDispatcher {
	return &ClaudeDispatcher{
		cmdFactory:   recordingFactory(captured),
		lookPathFunc: successLookPath,
	}
}

// =============================================================================
// TC-007: ClaudeDispatcher.Name() returns "claude"
// =============================================================================

func TestClaudeDispatcher_Name(t *testing.T) {
	d := NewClaudeDispatcher()
	if d.Name() != "claude" {
		t.Errorf("Name() = %q, want %q", d.Name(), "claude")
	}
}

func TestClaudeDispatcher_Name_NotEmpty(t *testing.T) {
	d := NewClaudeDispatcher()
	if d.Name() == "" {
		t.Error("Name() must not return empty string")
	}
	if d.Name() == "anthropic" {
		t.Error("Name() must return 'claude', not 'anthropic'")
	}
}

// =============================================================================
// TC-008: Basic claude command structure
// =============================================================================

func TestClaudeDispatcher_BasicCommand(t *testing.T) {
	var captured capturedCmd
	d := newTestDispatcher(&captured)

	_, _ = d.Dispatch(context.Background(), DispatchInput{
		Instruction: "implement the feature",
		EntityKey:   "E07-F01-001",
	})

	// Verify binary name
	if captured.name != "claude" {
		t.Errorf("binary name = %q, want %q", captured.name, "claude")
	}

	// Verify -p is args[0]
	if len(captured.args) < 2 || captured.args[0] != "-p" {
		t.Errorf("expected args[0] = '-p', got %v", captured.args)
	}

	// Verify instruction is a single argument (not split by whitespace)
	if captured.args[1] != "implement the feature" {
		t.Errorf("args[1] = %q, want %q", captured.args[1], "implement the feature")
	}

	// Verify --output-format json is present
	if !containsConsecutive(captured.args, "--output-format", "json") {
		t.Errorf("args must contain '--output-format json', got %v", captured.args)
	}
}

func TestClaudeGateTransportPreservesOtherEntityTranscripts(t *testing.T) {
	for _, tc := range []struct{ entity, contract, format string }{
		{"bug", resultContractGateResultV1, "text"},
		{"bug", "legacy", "json"},
		{"task", resultContractGateResultV1, "json"},
		{"feature", resultContractGateResultV1, "json"},
		{"change", resultContractGateResultV1, "json"},
		{"tech_debt", resultContractGateResultV1, "json"},
	} {
		t.Run(tc.entity+"/"+tc.contract, func(t *testing.T) {
			args := buildClaudeArgs(DispatchInput{EntityType: tc.entity, ResultContract: tc.contract})
			require.True(t, containsConsecutive(args, "--output-format", tc.format), "format = %v, want %s", args, tc.format)
		})
	}
}

func TestClaudeDispatcher_BasicCommand_InstructionWithNewlines(t *testing.T) {
	var captured capturedCmd
	d := newTestDispatcher(&captured)

	instruction := "line one\nline two\nline three"
	_, _ = d.Dispatch(context.Background(), DispatchInput{
		Instruction: instruction,
		EntityKey:   "E07-F01-001",
	})

	// Instruction with newlines must still be a single arg
	if len(captured.args) >= 2 && captured.args[1] != instruction {
		t.Errorf("multi-line instruction split: got %q, want %q", captured.args[1], instruction)
	}
}

func TestClaudeDispatcher_BasicCommand_NoShellExpansion(t *testing.T) {
	var captured capturedCmd
	d := newTestDispatcher(&captured)

	instruction := `"quoted" $HOME ` + "`backtick`"
	_, _ = d.Dispatch(context.Background(), DispatchInput{
		Instruction: instruction,
		EntityKey:   "E07-F01-001",
	})

	// Must not shell-expand; instruction passed literally
	if len(captured.args) >= 2 && captured.args[1] != instruction {
		t.Errorf("shell metacharacters were expanded: got %q, want %q", captured.args[1], instruction)
	}
}

// =============================================================================
// TC-009: Default disallowed tools — all 6 patterns present
// =============================================================================

func TestClaudeDispatcher_DisallowedTools_AllDefaults(t *testing.T) {
	var captured capturedCmd
	d := newTestDispatcher(&captured)

	_, _ = d.Dispatch(context.Background(), DispatchInput{
		Instruction: "test",
	})

	expectedTools := []string{
		"Bash(shark status advance*)",
		"Bash(shark task next-status*)",
		"Bash(shark status set*)",
		"Bash(shark task set-status*)",
		"Bash(shark feature next-status*)",
		"Bash(shark epic next-status*)",
	}

	for _, expected := range expectedTools {
		if !containsFlag(captured.args, "--disallowedTools", expected) {
			t.Errorf("missing --disallowedTools %q in args %v", expected, captured.args)
		}
	}
}

func TestClaudeDispatcher_DisallowedTools_NilInput(t *testing.T) {
	var captured capturedCmd
	d := newTestDispatcher(&captured)

	// nil DisallowedTools — only defaults should appear
	_, _ = d.Dispatch(context.Background(), DispatchInput{
		Instruction:     "test",
		DisallowedTools: nil,
	})

	count := countFlag(captured.args, "--disallowedTools")
	if count != 6 {
		t.Errorf("expected 6 --disallowedTools entries, got %d (args: %v)", count, captured.args)
	}
}

// =============================================================================
// TC-010: User-specified DisallowedTools are additive (not replacing defaults)
// =============================================================================

func TestClaudeDispatcher_DisallowedTools_Additive(t *testing.T) {
	var captured capturedCmd
	d := newTestDispatcher(&captured)

	_, _ = d.Dispatch(context.Background(), DispatchInput{
		Instruction:     "test",
		DisallowedTools: []string{"Bash(rm -rf*)"},
	})

	// All 6 defaults must be present
	for _, expected := range DefaultDisallowedTools {
		if !containsFlag(captured.args, "--disallowedTools", expected) {
			t.Errorf("default tool missing: --disallowedTools %q", expected)
		}
	}

	// User tool must also be present
	if !containsFlag(captured.args, "--disallowedTools", "Bash(rm -rf*)") {
		t.Errorf("user-specified tool missing from args: %v", captured.args)
	}

	// Total count must be 7 (6 defaults + 1 user)
	count := countFlag(captured.args, "--disallowedTools")
	if count != 7 {
		t.Errorf("expected 7 --disallowedTools entries (6 defaults + 1 user), got %d", count)
	}
}

func TestClaudeDispatcher_DisallowedTools_EmptySlice(t *testing.T) {
	var captured capturedCmd
	d := newTestDispatcher(&captured)

	_, _ = d.Dispatch(context.Background(), DispatchInput{
		Instruction:     "test",
		DisallowedTools: []string{},
	})

	// Empty slice — only 6 defaults
	count := countFlag(captured.args, "--disallowedTools")
	if count != 6 {
		t.Errorf("expected exactly 6 --disallowedTools entries, got %d", count)
	}
}

// =============================================================================
// TC-011: MaxTurns > 0 adds --max-turns flag
// =============================================================================

func TestClaudeDispatcher_MaxTurns_Added(t *testing.T) {
	var captured capturedCmd
	d := newTestDispatcher(&captured)

	_, _ = d.Dispatch(context.Background(), DispatchInput{
		Instruction: "test",
		MaxTurns:    15,
	})

	if !containsConsecutive(captured.args, "--max-turns", "15") {
		t.Errorf("expected '--max-turns 15' in args, got %v", captured.args)
	}
}

func TestClaudeDispatcher_MaxTurns_Zero_NotAdded(t *testing.T) {
	var captured capturedCmd
	d := newTestDispatcher(&captured)

	_, _ = d.Dispatch(context.Background(), DispatchInput{
		Instruction: "test",
		MaxTurns:    0,
	})

	if containsArg(captured.args, "--max-turns") {
		t.Errorf("--max-turns must NOT appear when MaxTurns == 0, got %v", captured.args)
	}
}

func TestClaudeDispatcher_MaxTurns_Values(t *testing.T) {
	tests := []struct {
		maxTurns int
		want     string
	}{
		{1, "1"},
		{100, "100"},
	}

	for _, tt := range tests {
		t.Run(fmt.Sprintf("MaxTurns=%d", tt.maxTurns), func(t *testing.T) {
			var captured capturedCmd
			d := newTestDispatcher(&captured)

			_, _ = d.Dispatch(context.Background(), DispatchInput{
				Instruction: "test",
				MaxTurns:    tt.maxTurns,
			})

			if !containsConsecutive(captured.args, "--max-turns", tt.want) {
				t.Errorf("expected '--max-turns %s' in args, got %v", tt.want, captured.args)
			}
		})
	}
}

// =============================================================================
// TC-012: AllowedTools non-empty adds --allowedTools entries
// =============================================================================

func TestClaudeDispatcher_AllowedTools_NonEmpty(t *testing.T) {
	var captured capturedCmd
	d := newTestDispatcher(&captured)

	_, _ = d.Dispatch(context.Background(), DispatchInput{
		Instruction:  "test",
		AllowedTools: []string{"Read", "Write", "Bash"},
	})

	for _, tool := range []string{"Read", "Write", "Bash"} {
		if !containsFlag(captured.args, "--allowedTools", tool) {
			t.Errorf("missing --allowedTools %q in args %v", tool, captured.args)
		}
	}
}

func TestClaudeDispatcher_AllowedTools_Empty_NotAdded(t *testing.T) {
	var captured capturedCmd
	d := newTestDispatcher(&captured)

	_, _ = d.Dispatch(context.Background(), DispatchInput{
		Instruction:  "test",
		AllowedTools: []string{},
	})

	if containsArg(captured.args, "--allowedTools") {
		t.Errorf("--allowedTools must NOT appear when AllowedTools is empty, got %v", captured.args)
	}
}

func TestClaudeDispatcher_AllowedTools_Nil_NotAdded(t *testing.T) {
	var captured capturedCmd
	d := newTestDispatcher(&captured)

	_, _ = d.Dispatch(context.Background(), DispatchInput{
		Instruction:  "test",
		AllowedTools: nil,
	})

	if containsArg(captured.args, "--allowedTools") {
		t.Errorf("--allowedTools must NOT appear when AllowedTools is nil, got %v", captured.args)
	}
}

func TestClaudeDispatcher_AllowedTools_Single(t *testing.T) {
	var captured capturedCmd
	d := newTestDispatcher(&captured)

	_, _ = d.Dispatch(context.Background(), DispatchInput{
		Instruction:  "test",
		AllowedTools: []string{"Read"},
	})

	count := countFlag(captured.args, "--allowedTools")
	if count != 1 {
		t.Errorf("expected 1 --allowedTools entry, got %d", count)
	}
	if !containsFlag(captured.args, "--allowedTools", "Read") {
		t.Errorf("--allowedTools Read missing from args %v", captured.args)
	}
}

// =============================================================================
// TC-013: Model override adds --model flag
// =============================================================================

func TestClaudeDispatcher_ModelOverride(t *testing.T) {
	var captured capturedCmd
	d := newTestDispatcher(&captured)

	_, _ = d.Dispatch(context.Background(), DispatchInput{
		Instruction: "test",
		Model:       "claude-opus-4-5",
	})

	if !containsConsecutive(captured.args, "--model", "claude-opus-4-5") {
		t.Errorf("expected '--model claude-opus-4-5' in args, got %v", captured.args)
	}
}

func TestClaudeDispatcher_ModelOverride_Empty_NotAdded(t *testing.T) {
	var captured capturedCmd
	d := newTestDispatcher(&captured)

	_, _ = d.Dispatch(context.Background(), DispatchInput{
		Instruction: "test",
		Model:       "",
	})

	if containsArg(captured.args, "--model") {
		t.Errorf("--model must NOT appear when Model is empty, got %v", captured.args)
	}
}

func TestClaudeDispatcher_ModelOverride_DifferentModels(t *testing.T) {
	tests := []string{"claude-haiku-3", "claude-sonnet-4-5", "synthetic-codex-model"}

	for _, model := range tests {
		t.Run(model, func(t *testing.T) {
			var captured capturedCmd
			d := newTestDispatcher(&captured)

			_, _ = d.Dispatch(context.Background(), DispatchInput{
				Instruction: "test",
				Model:       model,
			})

			if !containsConsecutive(captured.args, "--model", model) {
				t.Errorf("expected '--model %s' in args, got %v", model, captured.args)
			}
		})
	}
}

// =============================================================================
// TC-27: Bug gate_result_v1 preserves --output-format text and unknown metadata
// =============================================================================

func TestTC27_ClaudeDispatcher_BugGateResultV1PreservesTextMode(t *testing.T) {
	rawGate := `{"kind":"final","recommended_outcome":"pass","evidence":[],"gate_result":{"schema_version":1,"summary":"verified"}}`
	d := &ClaudeDispatcher{
		cmdFactory:   helperCommand(t, "stdout", rawGate),
		lookPathFunc: successLookPath,
	}
	input := DispatchInput{
		Instruction:    "verify bug fix",
		EntityType:     "bug",
		ResultContract: resultContractGateResultV1,
		Model:          "sonnet",
	}

	cmdStr, err := d.BuildCommand(input)
	require.NoError(t, err)
	require.Contains(t, cmdStr, "--output-format text")

	res, err := d.Dispatch(context.Background(), input)
	require.NoError(t, err)
	require.Nil(t, res.WorkerReply)
	require.Equal(t, rawGate, res.Reply())
	require.Empty(t, res.ReportedModel)
	require.Nil(t, res.OutputTokens)

	failRes := &DispatchResult{ExitCode: 1, Stderr: "transient transport failure"}
	class, tokens := ClassifyClaude(failRes, &AgentFailedError{ExitCode: 1, Stderr: failRes.Stderr})
	require.Equal(t, "unrecognized", string(class))
	require.Nil(t, tokens)
	require.False(t, IsPreWorkFailure(class, tokens))
}
