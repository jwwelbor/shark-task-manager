package commands

import (
	"context"
	"os"
	"testing"

	"github.com/spf13/cobra"
	"github.com/stretchr/testify/require"

	"github.com/jwwelbor/shark-task-manager/internal/services"
	"github.com/jwwelbor/shark-task-manager/tests/b117witness"
)

func b117WithStdin(t *testing.T, input string) {
	t.Helper()
	reader, writer, err := os.Pipe()
	require.NoError(t, err)
	_, err = writer.WriteString(input)
	require.NoError(t, err)
	require.NoError(t, writer.Close())
	original := os.Stdin
	os.Stdin = reader
	t.Cleanup(func() { os.Stdin = original; _ = reader.Close() })
}

// TestB117C01InteractiveSelectionTransitionsToChosenNonFirstTarget proves the
// interactive chooser sends the operator's pick, not the first choice, with the
// force flag, reason and document.
func TestB117C01InteractiveSelectionTransitionsToChosenNonFirstTarget(t *testing.T) {
	for _, tc := range []struct {
		input, target string
	}{{"2\n", "beta-status"}, {"3\n", "gamma-status"}} {
		t.Run("select "+tc.input, func(t *testing.T) {
			b117WithStdin(t, tc.input)
			svc := &b091Service{info: b091Info("T-E01-F01-001", "alpha-status", "alpha-next", "beta-status", "gamma-status")}
			cmd := &cobra.Command{}
			cmd.SetContext(context.Background())
			run := &taskNextRun{
				svc: svc, cmd: cmd, taskKey: "T-E01-F01-001", info: svc.info, result: buildTaskNextResult(svc.info),
				flags: taskNextFlags{force: true, reason: "operator choice", documentPath: "docs/why.md"},
			}
			_, err := b091Output(t, false, run.interactive)
			require.NoError(t, err)
			require.Equal(t, []b091Call{{
				Key: "T-E01-F01-001", Target: tc.target,
				Opts: services.TransitionOptions{Force: true, Reason: "operator choice", DocumentPath: "docs/why.md"},
			}}, svc.calls)
			b117witness.Record(t, "C01.interactive-nonfirst")
		})
	}
}

// TestB117C01InteractiveCancelWritesNothing proves an invalid choice cancels.
func TestB117C01InteractiveCancelWritesNothing(t *testing.T) {
	b117WithStdin(t, "9\n")
	svc := &b091Service{info: b091Info("T-E01-F01-001", "alpha-status", "alpha-next", "beta-status")}
	cmd := &cobra.Command{}
	cmd.SetContext(context.Background())
	run := &taskNextRun{svc: svc, cmd: cmd, taskKey: "T-E01-F01-001", info: svc.info, result: buildTaskNextResult(svc.info), flags: taskNextFlags{force: true, reason: "r"}}
	_, err := b091Output(t, false, run.interactive)
	require.NoError(t, err)
	require.Empty(t, svc.calls)
	b117witness.Record(t, "C01.interactive-cancel")
}
