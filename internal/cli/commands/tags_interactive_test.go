package commands

import (
	"bytes"
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/jwwelbor/shark-task-manager/internal/cli"
	"github.com/jwwelbor/shark-task-manager/internal/models"
	"github.com/spf13/cobra"
	"github.com/stretchr/testify/require"
)

type failingReader struct{ err error }

func (f failingReader) Read([]byte) (int, error) { return 0, f.err }

func TestNB20_TagsInteractiveEdgeCases(t *testing.T) {
	orig := tagInteractiveModeFn
	defer func() { tagInteractiveModeFn = orig }()
	origJSON := cli.GlobalConfig.JSON
	defer func() { cli.GlobalConfig.JSON = origJSON }()

	t.Run("json_flag_fails_closed_even_when_interactive", func(t *testing.T) {
		assertTagsRmInteractiveRejects(t, strings.NewReader("y\n"), []string{"tags", "rm", "voice", "--json"}, "", "confirmation_required")
	})
	t.Run("eof_stdin_cancels", func(t *testing.T) {
		assertTagsRmInteractiveRejects(t, strings.NewReader(""), []string{"tags", "rm", "voice"}, "", "cancelled")
	})
	t.Run("non_eof_read_error_reports_io_error", func(t *testing.T) {
		assertTagsRmInteractiveRejects(t, failingReader{err: errors.New("stdin broken")}, []string{"tags", "rm", "voice"}, "exit code 2", "stdin broken")
	})
	t.Run("rename_interactive_confirm_and_cancel", testTagsRenameInteractiveConfirmAndCancel)
}

func assertTagsRmInteractiveRejects(t *testing.T, stdin io.Reader, args []string, wantErr, wantStderr string) {
	t.Helper()
	tagInteractiveModeFn = func(*cobra.Command) bool { return true }
	cli.GlobalConfig.JSON = false
	called := false
	svc := &mockTagService{removeTagFn: func(context.Context, string, bool) error { called = true; return nil }}
	_, errBuf, err := runTagsMockArgs(t, svc, stdin, args)
	require.Error(t, err)
	if wantErr != "" {
		require.Contains(t, err.Error(), wantErr)
	}
	require.False(t, called)
	require.Contains(t, errBuf, wantStderr)
}

func testTagsRenameInteractiveConfirmAndCancel(t *testing.T) {
	tagInteractiveModeFn = func(*cobra.Command) bool { return true }
	cli.GlobalConfig.JSON = false
	called := false
	svc := &mockTagService{renameTagFn: func(_ context.Context, _, newName string) (*models.Tag, error) {
		called = true
		return &models.Tag{Name: newName}, nil
	}}
	out, _, err := runTagsMockArgs(t, svc, strings.NewReader("y\n"), []string{"tags", "rename", "old", "new"})
	require.NoError(t, err)
	require.True(t, called)
	require.Contains(t, out, "Renamed old to new")

	called = false
	_, errBuf, err := runTagsMockArgs(t, svc, strings.NewReader("n\n"), []string{"tags", "rename", "old", "new"})
	require.Error(t, err)
	require.False(t, called)
	require.Contains(t, errBuf, "cancelled")
}

func TestNB3_TagInteractiveModeRejectsNonTTYFileEvenWithConfigEnabled(t *testing.T) {
	dir := t.TempDir()
	require.NoError(t, os.WriteFile(filepath.Join(dir, ".sharkconfig.json"), []byte(`{"interactive_mode":true}`), 0o600))
	origWd, err := os.Getwd()
	require.NoError(t, err)
	require.NoError(t, os.Chdir(dir))
	t.Cleanup(func() { _ = os.Chdir(origWd) })

	r, w, err := os.Pipe()
	require.NoError(t, err)
	defer r.Close()
	defer w.Close()

	called := false
	svc := &mockTagService{removeTagFn: func(context.Context, string, bool) error { called = true; return nil }}
	_, errBuf, execErr := runTagsMockArgs(t, svc, r, []string{"tags", "rm", "voice"})
	require.Error(t, execErr)
	require.False(t, called)
	require.Contains(t, errBuf, "confirmation required")
}

func runTagsMockArgs(t *testing.T, svc tagServiceIface, stdin io.Reader, args []string) (string, string, error) {
	t.Helper()
	root := buildTagsCmdWithMock(svc)
	root.SilenceErrors = true
	root.SilenceUsage = true
	var outBuf, errBuf bytes.Buffer
	root.SetIn(stdin)
	root.SetOut(&outBuf)
	root.SetErr(&errBuf)
	root.SetArgs(args)
	err := root.Execute()
	return outBuf.String(), errBuf.String(), err
}
