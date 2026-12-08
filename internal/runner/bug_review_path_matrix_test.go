package runner

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/jwwelbor/shark-task-manager/internal/gatepersist"
	"github.com/stretchr/testify/require"
)

func TestReviewComparisonPortableGitPaths(t *testing.T) {
	root := t.TempDir()
	git := func(args ...string) string {
		t.Helper()
		out, err := exec.Command("git", append([]string{"-C", root}, args...)...).CombinedOutput()
		require.NoError(t, err, string(out))
		return strings.TrimSpace(string(out))
	}
	git("init")
	git("config", "user.name", "T")
	git("config", "user.email", "t@example.com")
	git("config", "commit.gpgsign", "false")
	if runtime.GOOS != "windows" {
		git("config", "core.filemode", "true")
	}
	paths := []string{"space name.txt", "rename from.txt", "deleted.txt", "mode.txt"}
	for _, name := range paths {
		require.NoError(t, os.WriteFile(filepath.Join(root, name), []byte("content\n"), 0600))
	}
	raw := "raw-" + string([]byte{0xff}) + ".txt"
	rawSupported := writeRawReviewPath(t, root, raw)
	git("add", "--all")
	git("commit", "-m", "before")
	before := git("rev-parse", "HEAD^{tree}")
	require.NoError(t, os.Rename(filepath.Join(root, "rename from.txt"), filepath.Join(root, "rename to.txt")))
	require.NoError(t, os.Remove(filepath.Join(root, "deleted.txt")))
	if runtime.GOOS != "windows" {
		require.NoError(t, os.Chmod(filepath.Join(root, "mode.txt"), 0700))
	}
	git("add", "--all")
	git("commit", "-m", "after")
	after := git("rev-parse", "HEAD^{tree}")
	units := []bugCarriedUnit{{Path: "space name.txt", Inputs: reviewGitPaths{"rename from.txt", "rename to.txt", "deleted.txt", "mode.txt"}}}
	if rawSupported {
		units[0].Inputs = append(units[0].Inputs, raw)
	} else {
		t.Log("non-UTF-8 filenames unsupported on this platform; skipped")
	}
	comparison := newReviewComparison(context.Background(), gatepersist.Request{EvidenceRoot: root}, bugCandidateScope{}, units)
	require.NoError(t, comparison.sameEntries(before, after, []string{"space name.txt"}))
	for _, name := range []string{"rename from.txt", "rename to.txt", "deleted.txt"} {
		require.ErrorContains(t, comparison.sameEntries(before, after, []string{name}), "differs")
	}
	if rawSupported {
		require.NoError(t, comparison.sameEntries(before, after, []string{raw}))
	}
	assertReviewModeChange(t, comparison, before, after)
	require.Equal(t, 2, comparison.treeReads)
}

func assertReviewModeChange(t *testing.T, comparison *reviewComparison, before, after string) {
	t.Helper()
	if runtime.GOOS == "windows" {
		t.Log("executable mode transitions unsupported on this platform; skipped")
		return
	}
	require.ErrorContains(t, comparison.sameEntries(before, after, []string{"mode.txt"}), "differs")
}

func writeRawReviewPath(t *testing.T, root, raw string) bool {
	t.Helper()
	if runtime.GOOS == "windows" {
		return false
	}
	if err := os.WriteFile(filepath.Join(root, raw), []byte("bytes\n"), 0600); err != nil {
		t.Logf("non-UTF-8 filename unsupported: %v", err)
		return false
	}
	return true
}
