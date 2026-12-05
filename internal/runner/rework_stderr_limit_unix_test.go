//go:build !windows

package runner

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestB092_GitStderrRespectsSnapshotBudget(t *testing.T) {
	bin := t.TempDir()
	script := "#!/bin/sh\nhead -c 4096 /dev/zero | tr '\\000' x >&2\nexit 9\n"
	require.NoError(t, os.WriteFile(filepath.Join(bin, "git"), []byte(script), 0755))
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
	snapshot := &candidateSnapshot{remaining: 1024}
	_, err := snapshot.git(context.Background(), t.TempDir(), "rev-parse")
	require.ErrorIs(t, err, errCandidateTooLarge)
}

func TestB092_GitOutputSharesSnapshotBudget(t *testing.T) {
	bin := t.TempDir()
	script := "#!/bin/sh\nhead -c 700 /dev/zero\nhead -c 700 /dev/zero >&2\n"
	require.NoError(t, os.WriteFile(filepath.Join(bin, "git"), []byte(script), 0755))
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
	snapshot := &candidateSnapshot{remaining: 1024}
	_, err := snapshot.git(context.Background(), t.TempDir(), "rev-parse")
	require.ErrorIs(t, err, errCandidateTooLarge)
}
