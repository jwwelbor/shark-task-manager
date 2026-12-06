package contracts

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/require"
)

func commitFileCheckFixture(t *testing.T, project string, git func(...string) string) string {
	t.Helper()
	root, err := filepath.Abs(filepath.Join("..", ".."))
	require.NoError(t, err)
	paths := []string{"Makefile", "go.mod", filepath.Join("scripts", "check_file_length.go")}
	for _, relative := range paths {
		data, readErr := os.ReadFile(filepath.Join(root, relative))
		require.NoError(t, readErr)
		target := filepath.Join(project, relative)
		require.NoError(t, os.MkdirAll(filepath.Dir(target), 0o755))
		require.NoError(t, os.WriteFile(target, data, 0o600))
	}
	git("add", "--", "Makefile", "go.mod", "scripts/check_file_length.go")
	git("commit", "-m", "baseline")
	return git("rev-parse", "HEAD")
}
