package runner

import (
	"fmt"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestB092_ConflictAncestorChangesCandidateIdentity(t *testing.T) {
	root := reworkRepo(t)
	reworkWrite(t, root, "ancestor-a", "ancestor a\n")
	a := strings.TrimSpace(reworkGit(t, root, "hash-object", "-w", "ancestor-a"))
	reworkWrite(t, root, "ancestor-b", "ancestor b\n")
	b := strings.TrimSpace(reworkGit(t, root, "hash-object", "-w", "ancestor-b"))
	tip := strings.TrimSpace(reworkGit(t, root, "rev-parse", "HEAD:source.txt"))
	install := func(ancestor string) {
		cmd := exec.Command("git", "update-index", "--index-info")
		cmd.Dir = root
		cmd.Stdin = strings.NewReader(fmt.Sprintf("0 %040d\tsource.txt\n100644 %s 1\tsource.txt\n100644 %s 2\tsource.txt\n100644 %s 3\tsource.txt\n", 0, ancestor, tip, tip))
		out, err := cmd.CombinedOutput()
		require.NoError(t, err, string(out))
	}
	install(a)
	before := candidateDigestForTest(t, root)
	install(b)
	require.NotEqual(t, before, candidateDigestForTest(t, root), "changing conflict ancestor must change identity")
}

func TestB092_ForeignRuntimeChangesCandidateIdentity(t *testing.T) {
	project := reworkRepo(t)
	selected := reworkRepo(t)
	reworkWrite(t, selected, ".shark/runs/foreign/result", "first")
	before := projectDigest(t, selected, project)
	reworkWrite(t, selected, ".shark/runs/foreign/result", "second")
	require.NotEqual(t, before, projectDigest(t, selected, project), "foreign runtime content is candidate work")
}

func TestB092_LinkedCheckoutRetainsRuntimeExclusions(t *testing.T) {
	project := reworkRepo(t)
	selected := filepath.Join(t.TempDir(), "checkout")
	reworkGit(t, project, "worktree", "add", "--detach", selected)
	reworkWrite(t, selected, ".shark/runs/own/result", "first")
	before := projectDigest(t, selected, project)
	reworkWrite(t, selected, ".shark/runs/own/result", "second")
	require.Equal(t, before, projectDigest(t, selected, project), "linked checkout runtime artifacts remain excluded")
}
