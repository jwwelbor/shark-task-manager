package commands

import (
	"context"
	"os"
	"os/exec"
	"testing"

	"github.com/jwwelbor/shark-task-manager/internal/cli"
	"github.com/jwwelbor/shark-task-manager/internal/services"
	"github.com/jwwelbor/shark-task-manager/internal/workflow"
	"github.com/spf13/cobra"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// b091Call is one TransitionStatus call observed by b091Service.
type b091Call struct {
	Key    string
	Target string
	Opts   services.TransitionOptions
}

// b091Service is a recording fake for the next-status and set-status commands
// and for the status advance dependencies.
type b091Service struct {
	info     *services.NextStatusInfo
	infoErr  error
	result   *services.TransitionResult
	transErr error
	reads    []string
	calls    []b091Call
}

func (s *b091Service) GetNextStatus(_ context.Context, key string) (*services.NextStatusInfo, error) {
	s.reads = append(s.reads, key)
	return s.info, s.infoErr
}

func (s *b091Service) GetNextStatusIgnoringUnmetDependencies(ctx context.Context, key string) (*services.NextStatusInfo, error) {
	return s.GetNextStatus(ctx, key)
}

func (s *b091Service) TransitionStatus(_ context.Context, key, target string, opts services.TransitionOptions) (*services.TransitionResult, error) {
	s.calls = append(s.calls, b091Call{Key: key, Target: target, Opts: opts})
	if s.transErr != nil {
		return nil, s.transErr
	}
	if s.result != nil {
		return s.result, nil
	}
	return &services.TransitionResult{EntityKey: key, FromStatus: s.fromStatus(), ToStatus: target, Transitioned: true}, nil
}

func (s *b091Service) fromStatus() string {
	if s.info == nil {
		return ""
	}
	return s.info.CurrentStatus
}

// b091Info builds next-status info. The status names are deliberately not part
// of any shipped or repository workflow, so no fake status is a parking step.
func b091Info(key, current string, targets ...string) *services.NextStatusInfo {
	info := &services.NextStatusInfo{EntityKey: key, CurrentStatus: current}
	for _, target := range targets {
		info.AvailableTransitions = append(info.AvailableTransitions, services.TransitionInfoWithAction{
			TransitionInfo: workflow.TransitionInfo{TargetStatus: target},
		})
	}
	return info
}

// b091Output runs a command function in plain or JSON mode and captures stdout.
func b091Output(t *testing.T, jsonMode bool, run func() error) (string, error) {
	t.Helper()
	original := cli.GlobalConfig
	cli.GlobalConfig = &cli.Config{NoColor: true, JSON: jsonMode}
	t.Cleanup(func() { cli.GlobalConfig = original })
	return captureStdoutForTest(t, run)
}

func b091Execute(t *testing.T, jsonMode bool, cmd *cobra.Command, args ...string) (string, error) {
	t.Helper()
	cmd.SilenceErrors, cmd.SilenceUsage = true, true
	cmd.SetArgs(args)
	return b091Output(t, jsonMode, cmd.Execute)
}

// b091ExitCode re-executes the calling test in a child process, where child
// runs the os.Exit branch, and asserts the exit code. It returns the child's
// combined output.
func b091ExitCode(t *testing.T, want int, child func()) string {
	t.Helper()
	if os.Getenv("B091_EXIT_CHILD") == t.Name() {
		child()
		return ""
	}
	cmd := exec.Command(os.Args[0], "-test.run=^"+t.Name()+"$")
	cmd.Env = append(os.Environ(), "B091_EXIT_CHILD="+t.Name())
	out, err := cmd.CombinedOutput()
	var exit *exec.ExitError
	require.ErrorAs(t, err, &exit)
	assert.Equal(t, want, exit.ExitCode())
	return string(out)
}
