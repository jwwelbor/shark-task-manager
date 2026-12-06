package commands

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestCheckFileLengthWorktreeReturnsBoundedStructuredResult(t *testing.T) {
	root := t.TempDir()
	checkCommandGit(t, root, "init", "-q")
	checkCommandGit(t, root, "config", "user.email", "test@example.com")
	checkCommandGit(t, root, "config", "user.name", "Test")
	require.NoError(t, os.WriteFile(filepath.Join(root, "baseline.go"), []byte("package p\n"), 0600))
	checkCommandGit(t, root, "add", "--", ".")
	checkCommandGit(t, root, "commit", "-qm", "baseline")
	baseline := checkCommandGit(t, root, "rev-parse", "HEAD")

	passed := checkFileLengthWorktree(context.Background(), root, baseline)
	require.True(t, passed.Passed)
	require.Equal(t, "passed", passed.Reason)
	require.Equal(t, baseline, passed.Baseline)
	require.NotEmpty(t, passed.CandidateTree)
	require.Equal(t, 0, *passed.ChangedFiles)

	require.NoError(t, os.WriteFile(filepath.Join(root, "Makefile"), []byte("check-file-length:\n\t@echo password=checker-secret\n"), 0600))
	require.NoError(t, os.WriteFile(filepath.Join(root, "APİ_KEY.go"), []byte(strings.Repeat("package p\n", 501)), 0600))
	failed := checkFileLengthWorktree(context.Background(), root, baseline)
	require.False(t, failed.Passed)
	require.Equal(t, "file_length_exceeded", failed.Reason)
	require.Equal(t, 1, *failed.ChangedFiles)
	require.Equal(t, []string{"4150c4b05f4b45592e676f"}, failed.ChangedPathsHex)
	require.Equal(t, &fileLengthViolationFields{BaselineLines: 0, CandidateLines: 501, Limit: 500}, failed.Violation)

	var encoded bytes.Buffer
	require.NoError(t, writeFileLengthCheckResponse(&encoded, failed))
	var roundTrip fileLengthCheckResponse
	require.NoError(t, json.Unmarshal(encoded.Bytes(), &roundTrip))
	require.Equal(t, failed, roundTrip)
	require.NotContains(t, encoded.String(), "APİ_KEY.go")
	require.NotContains(t, encoded.String(), "checker-secret")
	require.Equal(t, fileLengthCheckSchemaVersion, roundTrip.SchemaVersion)
}

func checkCommandGit(t *testing.T, root string, args ...string) string {
	t.Helper()
	cmd := exec.Command("git", args...)
	cmd.Dir = root
	data, err := cmd.CombinedOutput()
	require.NoError(t, err, string(data))
	return strings.TrimSpace(string(data))
}
