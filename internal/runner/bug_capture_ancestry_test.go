package runner

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestSnapshotSourceAnchorsAllowSiblingCandidates(t *testing.T) {
	root := t.TempDir()
	git := func(args ...string) string {
		t.Helper()
		out, err := exec.Command("git", append([]string{"-C", root}, args...)...).CombinedOutput()
		require.NoError(t, err, string(out))
		return strings.TrimSpace(string(out))
	}
	git("init", "-b", "main")
	git("config", "user.name", "T")
	git("config", "user.email", "t@example.invalid")
	require.NoError(t, os.WriteFile(filepath.Join(root, "a"), []byte("a"), 0600))
	git("add", "a")
	git("commit", "-m", "base")
	anchor := git("rev-parse", "HEAD")
	tree := git("rev-parse", "HEAD^{tree}")
	one := git("commit-tree", tree, "-p", anchor, "-m", "one")
	two := git("commit-tree", tree, "-p", anchor, "-m", "two")
	prev := bugCandidateScope{CandidateCommit: one, Source: &bugSourceSnapshot{SourceCommit: anchor}}
	next := bugCandidateScope{CandidateCommit: two, Source: &bugSourceSnapshot{SourceCommit: anchor}}
	require.NoError(t, verifySnapshotSourceAncestry(context.Background(), root, prev, next))
	next.Source.SourceCommit = strings.Repeat("0", 40)
	require.Error(t, verifySnapshotSourceAncestry(context.Background(), root, prev, next))
}
