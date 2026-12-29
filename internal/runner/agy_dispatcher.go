package runner

import (
	"context"
	"os"
	"os/exec"
	"strings"
)

// AgyDispatcher implements AgentDispatcher and DispatchPreflighter by invoking
// the Antigravity CLI (`agy`) via os/exec. It validates binary availability at
// dispatch/preflight time rather than construction time.
//
// Command format (TD-13):
//
//	agy -p <instruction> --output-format json [--model <model>] [--effort <effort>]
//
// Testing: The cmdFactory and lookPathFunc fields can be replaced in tests to
// capture command arguments or serve saved fixtures without running real `agy`.
type AgyDispatcher struct {
	cmdFactory   func(ctx context.Context, name string, args ...string) *exec.Cmd
	lookPathFunc func(file string) (string, error)
}

// NewAgyDispatcher creates an AgyDispatcher with default os/exec helpers.
func NewAgyDispatcher() *AgyDispatcher {
	return &AgyDispatcher{
		cmdFactory:   exec.CommandContext,
		lookPathFunc: exec.LookPath,
	}
}

// Name returns the human-readable identifier for this dispatcher.
func (d *AgyDispatcher) Name() string {
	return "agy"
}

// BuildCommand returns the POSIX shell-equivalent agy CLI command string that
// Dispatch executes for input without spawning a subprocess.
func (d *AgyDispatcher) BuildCommand(input DispatchInput) (string, error) {
	return joinCommand("agy", buildAgyArgs(input))
}

// Preflight checks local executable availability, effort validity, and
// selector command shape without starting a subprocess.
func (d *AgyDispatcher) Preflight(input DispatchInput) error {
	return preflightDispatchInput("agy", d.lookPathFunc, input, d.BuildCommand)
}

// Dispatch validates binary availability, invokes agy with JSON output, and
// strictly decodes the final response text into DispatchResult.WorkerReply.
func (d *AgyDispatcher) Dispatch(ctx context.Context, input DispatchInput) (*DispatchResult, error) {
	if err := d.Preflight(DispatchInput{Model: input.Model, Effort: input.Effort}); err != nil {
		return nil, err
	}

	args := buildAgyArgs(input)
	cmdStr, err := joinCommand("agy", args)
	if err != nil {
		return nil, err
	}

	factory := d.cmdFactory
	if factory == nil {
		factory = exec.CommandContext
	}
	cmd := factory(ctx, "agy", args...)
	if input.WorkingDir != "" {
		cmd.Dir = input.WorkingDir
	}
	if len(input.Env) > 0 {
		base := cmd.Env
		if len(base) == 0 {
			base = os.Environ()
		}
		cmd.Env = append(base, input.Env...)
	}

	return captureAgy(cmd, cmdStr)
}

// buildAgyArgs constructs argv for agy print mode (REQ-F-013, TD-13).
// Permission flags, --print-timeout, and Claude-only tool flags are never sent.
func buildAgyArgs(input DispatchInput) []string {
	args := []string{"-p", input.Instruction, "--output-format", "json"}
	if input.Model != "" {
		args = append(args, "--model", input.Model)
	}
	if effort := strings.TrimSpace(input.Effort); effort != "" {
		args = append(args, "--effort", effort)
	}
	return args
}

func captureAgy(cmd *exec.Cmd, command string) (*DispatchResult, error) {
	result, err := execAndCapture(cmd, command)
	if err != nil {
		return result, err
	}
	reply, outputTokens, err := decodeAgyEnvelope(result.Stdout)
	if err != nil {
		return result, err
	}
	result.WorkerReply = &reply
	result.OutputTokens = outputTokens
	return result, nil
}
