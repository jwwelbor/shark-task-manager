package commands

import (
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	cli "github.com/jwwelbor/shark-task-manager/internal/cli"
	"github.com/jwwelbor/shark-task-manager/internal/sharkdata"
	"github.com/spf13/cobra"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestRunSharkValidate_ExitCodesTextAndJSON(t *testing.T) {
	dir := t.TempDir()
	require.NoError(t, os.WriteFile(filepath.Join(dir, ".sharkconfig.json"), []byte(`{}`), 0644))
	dataRoot := filepath.Join(dir, sharkdata.SharkDataDirName)
	_, err := sharkdata.InitAt(dataRoot)
	require.NoError(t, err)
	require.NoError(t, os.Remove(filepath.Join(dataRoot, "workflow", "question.yaml")))

	origDir, err := os.Getwd()
	require.NoError(t, err)
	require.NoError(t, os.Chdir(dir))
	t.Cleanup(func() { _ = os.Chdir(origDir) })

	origJSON := cli.GlobalConfig.JSON
	t.Cleanup(func() { cli.GlobalConfig.JSON = origJSON })

	t.Run("text mode returns non-silent ExitError code 1", func(t *testing.T) {
		cli.GlobalConfig.JSON = false
		var runErr error
		_ = captureStdout(t, func() {
			runErr = runSharkValidate(&cobra.Command{}, nil)
		})
		var exitErr *cli.ExitError
		require.True(t, errors.As(runErr, &exitErr), "expected *cli.ExitError, got %T (%v)", runErr, runErr)
		assert.Equal(t, 1, exitErr.Code)
		assert.False(t, exitErr.Silent)
	})

	t.Run("json mode emits single object with ok=false and returns silent ExitError code 1", func(t *testing.T) {
		cli.GlobalConfig.JSON = true
		var runErr error
		out := captureStdout(t, func() {
			runErr = runSharkValidate(&cobra.Command{}, nil)
		})
		var exitErr *cli.ExitError
		require.True(t, errors.As(runErr, &exitErr), "expected *cli.ExitError, got %T (%v)", runErr, runErr)
		assert.Equal(t, 1, exitErr.Code)
		assert.True(t, exitErr.Silent)

		dec := json.NewDecoder(strings.NewReader(out))
		var payload map[string]interface{}
		require.NoError(t, dec.Decode(&payload), "stdout was not valid JSON: %q", out)
		assert.Equal(t, false, payload["ok"])

		var extra interface{}
		assert.Equal(t, io.EOF, dec.Decode(&extra), "expected exactly one JSON object on stdout, got: %q", out)
	})
}
