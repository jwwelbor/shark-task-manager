package server

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestLoadAuthTokenFileConfig(t *testing.T) {
	t.Run("missing config returns empty", func(t *testing.T) {
		assert.Equal(t, "", loadAuthTokenFileConfig(t.TempDir()))
	})

	t.Run("expands env var", func(t *testing.T) {
		root := t.TempDir()
		t.Setenv("SHARK_TEST_TOKEN_FILE", "secrets/turso.tok")
		cfg := `{"database":{"backend":"turso","auth_token_file":"$SHARK_TEST_TOKEN_FILE"}}`
		require.NoError(t, os.WriteFile(filepath.Join(root, ".sharkconfig.json"), []byte(cfg), 0o644))
		assert.Equal(t, "secrets/turso.tok", loadAuthTokenFileConfig(root))
	})

	t.Run("skips direct JWT value", func(t *testing.T) {
		root := t.TempDir()
		cfg := `{"database":{"backend":"turso","auth_token_file":"eyJhbGciOiJIUzI1NiJ9.payload.sig"}}`
		require.NoError(t, os.WriteFile(filepath.Join(root, ".sharkconfig.json"), []byte(cfg), 0o644))
		assert.Equal(t, "", loadAuthTokenFileConfig(root))
	})
}
