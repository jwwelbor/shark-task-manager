package entitydoc

import (
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestB112UnlinkSQLiteExtendedLocalPath(t *testing.T) {
	const prefix = `\\?\`
	dir := strings.TrimPrefix(t.TempDir(), prefix)
	if len(filepath.VolumeName(dir)) != 2 {
		t.Skip("extended-local fixture requires a drive-letter temporary directory")
	}
	path := filepath.Join(dir, "fixture#%20.db")

	assertUnlinkFixtureDatabaseIdentity(t, prefix+path)
	require.FileExists(t, path)
}
