package commands

import (
	"context"
	"testing"

	"github.com/jwwelbor/shark-task-manager/internal/config"
	"github.com/jwwelbor/shark-task-manager/internal/services"
	"github.com/spf13/cobra"
	"github.com/stretchr/testify/require"
)

const b091TaskKey = "T-E01-F01-001"

// b091Advance replaces every `status advance` dependency with a fake for one
// test. No database is touched.
func b091Advance(t *testing.T, svc *b091Service) {
	t.Helper()
	next, transition, blocker := advanceNextStatus, advanceTransition, advanceQuestionBlocker
	cfg, note := advanceConfig, advanceRejectionNote
	t.Cleanup(func() {
		advanceNextStatus, advanceTransition, advanceQuestionBlocker = next, transition, blocker
		advanceConfig, advanceRejectionNote = cfg, note
	})
	advanceNextStatus = func(ctx context.Context, _, key string) (*services.NextStatusInfo, error) {
		return svc.GetNextStatus(ctx, key)
	}
	advanceTransition = func(ctx context.Context, _, key, target string, opts services.TransitionOptions) (*services.TransitionResult, error) {
		return svc.TransitionStatus(ctx, key, target, opts)
	}
	advanceQuestionBlocker = func() questionBlockChecker { return nil }
	advanceConfig = func() (*config.Config, error) { return &config.Config{}, nil }
	advanceRejectionNote = func(context.Context, string, string) bool { return false }
}

// b091Command builds a command carrying the production flag registration, with
// the given flags set, so flag reading is exercised without shared state.
func b091Command(t *testing.T, register func(*cobra.Command), flags map[string]string) *cobra.Command {
	t.Helper()
	cmd := &cobra.Command{}
	register(cmd)
	for name, value := range flags {
		require.NoError(t, cmd.Flags().Set(name, value))
	}
	cmd.SetContext(context.Background())
	return cmd
}

// b091RunAdvance runs runStatusAdvance for b091TaskKey with the given flags.
func b091RunAdvance(t *testing.T, flags map[string]string) (string, error) {
	t.Helper()
	cmd := b091Command(t, addStatusAdvanceFlags, flags)
	return b091Output(t, false, func() error { return runStatusAdvance(cmd, []string{b091TaskKey}) })
}
