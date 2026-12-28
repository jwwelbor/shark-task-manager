package cli

import (
	"errors"
	"testing"

	"github.com/spf13/cobra"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// executePanickingCommand runs Execute() against a temporary command whose RunE
// panics with value. The command's own PersistentPreRunE keeps the root hook
// (config and observability setup) out of the test.
func executePanickingCommand(t *testing.T, value any) error {
	t.Helper()
	cmd := &cobra.Command{
		Use:               "b138-panic",
		PersistentPreRunE: func(*cobra.Command, []string) error { return nil },
		RunE:              func(*cobra.Command, []string) error { panic(value) },
	}
	RootCmd.AddCommand(cmd)
	RootCmd.SetArgs([]string{"b138-panic"})
	t.Cleanup(func() {
		RootCmd.RemoveCommand(cmd)
		RootCmd.SetArgs(nil)
		ResetDB()
	})
	return Execute()
}

func TestB138_ExecuteConvertsDBInitPanicAndRunsCleanup(t *testing.T) {
	before := loadDBContainer()

	err := executePanickingCommand(t, "failed to get database for TagService: boom")

	var exitErr *ExitError
	require.True(t, errors.As(err, &exitErr), "got %v", err)
	assert.Equal(t, 2, exitErr.Code)
	assert.False(t, exitErr.Silent, "main must still print the error")
	assert.EqualError(t, err, "failed to get database for TagService: boom")
	assert.NotSame(t, before, loadDBContainer(), "CloseDB must run on the converted error path")
}

func TestB138_ExecuteRePanicsOtherPanics(t *testing.T) {
	tests := []struct {
		name  string
		value any
	}{
		{name: "string", value: "unexpected bug"},
		{name: "error", value: errors.New("nil map write")},
		{name: "non-database constructor", value: "failed to create IdeaService: boom"},
		{name: "integer", value: 7},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			assert.PanicsWithValue(t, tt.value, func() { _ = executePanickingCommand(t, tt.value) })
		})
	}
}
