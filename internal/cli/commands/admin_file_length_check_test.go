package commands

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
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
	require.True(t, passed.InventoryComplete)
	require.Equal(t, "passed", passed.Reason)
	require.Equal(t, baseline, passed.Baseline)
	require.NotEmpty(t, passed.CandidateTree)
	require.Equal(t, 0, *passed.ChangedFiles)

	require.NoError(t, os.WriteFile(filepath.Join(root, "Makefile"), []byte("check-file-length:\n\t@echo password=checker-secret\n"), 0600))
	require.NoError(t, os.WriteFile(filepath.Join(root, "APİ_KEY.go"), []byte(strings.Repeat("package p\n", 501)), 0600))
	failed := checkFileLengthWorktree(context.Background(), root, baseline)
	require.False(t, failed.Passed)
	require.True(t, failed.InventoryComplete)
	require.Equal(t, "file_length_exceeded", failed.Reason)
	require.Equal(t, 1, *failed.ChangedFiles)
	require.Equal(t, []string{"4150c4b05f4b45592e676f"}, failed.ChangedPathsHex)
	require.Equal(t, &fileLengthViolationFields{BaselineLines: 0, CandidateLines: 501, Limit: 500, PathHex: "4150c4b05f4b45592e676f", PathTruncated: false}, failed.Violation)

	var encoded bytes.Buffer
	require.NoError(t, writeFileLengthCheckResponse(&encoded, failed))
	var roundTrip fileLengthCheckResponse
	require.NoError(t, json.Unmarshal(encoded.Bytes(), &roundTrip))
	require.Equal(t, failed, roundTrip)
	require.NotContains(t, encoded.String(), "APİ_KEY.go")
	require.NotContains(t, encoded.String(), "checker-secret")
	require.Equal(t, fileLengthCheckSchemaVersion, roundTrip.SchemaVersion)
}

func TestCheckFileLengthWorktreeDoesNotInventCountWhenInventoryFails(t *testing.T) {
	root := t.TempDir()
	checkCommandGit(t, root, "init", "-q")
	checkCommandGit(t, root, "config", "user.email", "test@example.com")
	checkCommandGit(t, root, "config", "user.name", "Test")
	require.NoError(t, os.WriteFile(filepath.Join(root, "baseline.go"), []byte("package p\n"), 0600))
	checkCommandGit(t, root, "add", "--", ".")
	checkCommandGit(t, root, "commit", "-qm", "baseline")
	baseline := checkCommandGit(t, root, "rev-parse", "HEAD")

	empty := checkFileLengthWorktree(context.Background(), root, baseline)
	require.True(t, empty.Passed)
	require.True(t, empty.InventoryComplete)
	require.Equal(t, 0, *empty.ChangedFiles)
	t.Setenv("GIT_CONFIG_COUNT", "1")
	t.Setenv("GIT_CONFIG_KEY_0", "diff.renames")
	t.Setenv("GIT_CONFIG_VALUE_0", "not-a-bool")

	unavailable := checkFileLengthWorktree(context.Background(), root, baseline)
	require.False(t, unavailable.Passed)
	require.False(t, unavailable.InventoryComplete)
	require.Nil(t, unavailable.ChangedFiles)
	require.NotEqual(t, "unavailable", unavailable.CandidateTree)
	require.Equal(t, "local_check_unavailable", unavailable.Reason)
}

func TestCheckFileLengthWorktreeIdentifiesViolationAfterPathListTruncates(t *testing.T) {
	root := t.TempDir()
	checkCommandGit(t, root, "init", "-q")
	checkCommandGit(t, root, "config", "user.email", "test@example.com")
	checkCommandGit(t, root, "config", "user.name", "Test")
	require.NoError(t, os.WriteFile(filepath.Join(root, "baseline.go"), []byte("package p\n"), 0600))
	checkCommandGit(t, root, "add", "--", ".")
	checkCommandGit(t, root, "commit", "-qm", "baseline")
	baseline := checkCommandGit(t, root, "rev-parse", "HEAD")
	for index := 0; index < 9; index++ {
		name := fmt.Sprintf("a-%02d-%s.go", index, strings.Repeat("x", 40))
		require.NoError(t, os.WriteFile(filepath.Join(root, name), []byte("package p\n"), 0600))
	}
	violationPath := "z-violation.go"
	require.NoError(t, os.WriteFile(filepath.Join(root, violationPath), []byte(strings.Repeat("package p\n", 501)), 0600))

	response := checkFileLengthWorktree(context.Background(), root, baseline)
	require.False(t, response.Passed)
	require.True(t, response.InventoryComplete)
	require.True(t, response.ChangedPathsTruncated)
	require.Len(t, response.ChangedPathsHex, 4)
	require.Equal(t, 10, *response.ChangedFiles)
	require.NotContains(t, response.ChangedPathsHex, fmt.Sprintf("%x", violationPath))
	require.Equal(t, fmt.Sprintf("%x", violationPath), response.Violation.PathHex)
}

func TestCheckFileLengthWorktreeBoundsOverlongViolationPath(t *testing.T) {
	root := t.TempDir()
	checkCommandGit(t, root, "init", "-q")
	checkCommandGit(t, root, "config", "user.email", "test@example.com")
	checkCommandGit(t, root, "config", "user.name", "Test")
	require.NoError(t, os.WriteFile(filepath.Join(root, "baseline.go"), []byte("package p\n"), 0600))
	checkCommandGit(t, root, "add", "--", ".")
	checkCommandGit(t, root, "commit", "-qm", "baseline")
	baseline := checkCommandGit(t, root, "rev-parse", "HEAD")

	directory := root
	for index := 0; index < 4; index++ {
		directory = filepath.Join(directory, fmt.Sprintf("nested-%d-%s", index, strings.Repeat("x", 36)))
	}
	require.NoError(t, os.MkdirAll(directory, 0700))
	violationPath := filepath.Join(directory, "oversized.go")
	require.NoError(t, os.WriteFile(violationPath, []byte(strings.Repeat("package p\n", 501)), 0600))

	response := checkFileLengthWorktree(context.Background(), root, baseline)
	require.False(t, response.Passed)
	require.True(t, response.InventoryComplete)
	require.NotEqual(t, "unavailable", response.CandidateTree)
	require.Equal(t, 1, *response.ChangedFiles)
	require.Equal(t, "file_length_exceeded", response.Reason)
	require.True(t, response.Violation.PathTruncated)
	require.Empty(t, response.Violation.PathHex)
	require.Equal(t, 0, response.Violation.BaselineLines)
	require.Equal(t, 501, response.Violation.CandidateLines)
}

func checkCommandGit(t *testing.T, root string, args ...string) string {
	t.Helper()
	cmd := exec.Command("git", args...)
	cmd.Dir = root
	data, err := cmd.CombinedOutput()
	require.NoError(t, err, string(data))
	return strings.TrimSpace(string(data))
}
