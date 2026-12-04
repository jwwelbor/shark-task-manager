package runner

// TC-C24: the Shark run directory and registered run worktrees never enter
// candidate identity; every other path under the worktree base does.

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func siblingWorktree(t *testing.T, repo, name string) string {
	t.Helper()
	dir := filepath.Join(repo, DefaultWorktreeBaseDir, name)
	reworkGit(t, repo, "worktree", "add", "-q", "--detach", dir)
	return dir
}

// commitInSibling changes both the files and the HEAD of a run worktree.
func commitInSibling(t *testing.T, dir string, visit int) {
	t.Helper()
	reworkWrite(t, dir, "sibling.txt", fmt.Sprintf("round %d\n", visit))
	reworkGit(t, dir, "add", "sibling.txt")
	reworkGit(t, dir, "commit", "-qm", fmt.Sprintf("round %d", visit))
	reworkWrite(t, dir, "scratch.txt", fmt.Sprintf("round %d\n", visit))
}

// assertRepeatPauses is the outcome of an unchanged rework: one retry, then stop.
func assertRepeatPauses(t *testing.T, rig *reworkRig, result *RunResult) {
	t.Helper()
	assert.Equal(t, "paused", result.Outcome, "run error: %s", result.Error)
	assert.Equal(t, "draft", result.FinalStatus)
	assert.Equal(t, []string{"development", "development"}, rig.statuses())
}

func TestB092_C24_SiblingRunWorktreeStaysOutOfRunIdentity(t *testing.T) {
	isolateGit(t)
	rig := newReworkRig(t, "task", "development")
	sibling := siblingWorktree(t, rig.repo, "sibling")
	rig.script("development", "fail")
	rig.beforeReply = func(_ string, visit int) { commitInSibling(t, sibling, visit) }
	keys := rig.record()

	result := rig.run()

	assertRepeatPauses(t, rig, result)
	require.Len(t, *keys, 2)
	assert.Equal(t, (*keys)[0], (*keys)[1])
}

func TestB092_C24_OversizedSiblingCausesNoLimitError(t *testing.T) {
	isolateGit(t)
	root := reworkRepo(t)
	base := projectDigest(t, root, root)
	sibling := siblingWorktree(t, root, "sibling")
	reworkWrite(t, sibling, "large.bin", strings.Repeat("x", 1<<16))
	limits := defaultCandidateLimits
	limits.fileBytes, limits.totalBytes, limits.untracked = 1024, 1<<14, 0

	digest, err := limitedDigest(t, root, root, limits)

	require.NoError(t, err)
	assert.Equal(t, base, digest)
}

// otherCheckouts are the shapes under the worktree base, or registered
// elsewhere, that are real work.
var otherCheckouts = map[string]func(t *testing.T, root string) string{
	"foreign linked worktree": func(t *testing.T, root string) string {
		dir := filepath.Join(root, DefaultWorktreeBaseDir, "foreign")
		reworkGit(t, reworkRepo(t), "worktree", "add", "-q", "--detach", dir)
		return dir
	},
	"registered elsewhere": func(t *testing.T, root string) string {
		dir := filepath.Join(root, "elsewhere")
		reworkGit(t, root, "worktree", "add", "-q", "--detach", dir)
		return dir
	},
	"dangling directory": func(t *testing.T, root string) string {
		dir := filepath.Join(root, DefaultWorktreeBaseDir, "dangling")
		reworkWrite(t, dir, ".git", "gitdir: "+filepath.Join(root, "gone")+"\n")
		return dir
	},
	"plain directory": func(t *testing.T, root string) string {
		return filepath.Join(root, DefaultWorktreeBaseDir, "plain")
	},
}

func TestB092_C24_OtherCheckoutsStayInIdentity(t *testing.T) {
	isolateGit(t)
	for name, create := range otherCheckouts {
		t.Run(name, func(t *testing.T) {
			root := reworkRepo(t)
			dir := create(t, root)
			reworkWrite(t, dir, "work.txt", "one\n")
			first := projectDigest(t, root, root)
			reworkWrite(t, dir, "work.txt", "two\n")
			assert.NotEqual(t, first, projectDigest(t, root, root))
		})
	}
}

// registerBeforeListing puts a git in front of the real one that adds a run
// worktree immediately before the first untracked listing.
func registerBeforeListing(t *testing.T, repo, dir string) {
	t.Helper()
	real, err := exec.LookPath("git")
	require.NoError(t, err)
	bin := t.TempDir()
	marker := filepath.Join(bin, "registered")
	script := fmt.Sprintf(`#!/bin/sh
case " $* " in
*" ls-files "*"--others"*)
	[ -e '%[1]s' ] || { : > '%[1]s'; '%[2]s' -C '%[3]s' worktree add -q --detach '%[4]s' || exit 99; } ;;
esac
exec '%[2]s' "$@"
`, marker, real, repo, dir)
	require.NoError(t, os.WriteFile(filepath.Join(bin, "git"), []byte(script), 0o755))
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
}

var untrackedInventories = map[string]func(t *testing.T, root string) string{
	"candidate": func(t *testing.T, root string) string { return projectDigest(t, root, root) },
	"bug inventory": func(t *testing.T, root string) string {
		digest, err := ReviewSourceInventory(context.Background(), root)
		require.NoError(t, err)
		return digest
	},
}

func TestB092_C24_WorktreeRegisteredBeforeListingIsExcluded(t *testing.T) {
	isolateGit(t)
	for name, inventory := range untrackedInventories {
		t.Run(name, func(t *testing.T) {
			root := reworkRepo(t)
			base := inventory(t, root)
			dir := filepath.Join(root, DefaultWorktreeBaseDir, "late")
			registerBeforeListing(t, root, dir)

			digest := inventory(t, root)

			require.DirExists(t, dir, "the wrapper registered the worktree")
			assert.Equal(t, base, digest)
		})
	}
}

func TestB092_C24_BothInventoriesExcludeTheSibling(t *testing.T) {
	isolateGit(t)
	for name, inventory := range untrackedInventories {
		t.Run(name, func(t *testing.T) {
			root := reworkRepo(t)
			base := inventory(t, root)
			commitInSibling(t, siblingWorktree(t, root, "sibling"), 1)
			assert.Equal(t, base, inventory(t, root))
		})
	}
}

func TestB092_C24_BugInventoryStillRejectsDirectoryEntries(t *testing.T) {
	isolateGit(t)
	root := reworkRepo(t)
	nestedRepo(t, root, "nested")

	_, err := ReviewSourceInventory(context.Background(), root)

	assert.ErrorContains(t, err, "unsupported untracked file type")
}

func TestB092_C24_NestedProjectExclusions(t *testing.T) {
	isolateGit(t)
	root := reworkRepo(t)
	project := nestedRepo(t, root, "inner")
	reworkGit(t, project, "worktree", "add", "-q", "--detach", filepath.Join(project, DefaultWorktreeBaseDir, "run"))
	reworkWrite(t, project, ".shark/runs/run-a/result.json", "{}")
	base := projectDigest(t, root, project)

	reworkWrite(t, project, ".shark/runs/run-a/result.json", `{"n":1}`)
	reworkWrite(t, project, ".shark/runs/run-b/result.json", "{}")
	commitInSibling(t, filepath.Join(project, DefaultWorktreeBaseDir, "run"), 1)
	assert.Equal(t, base, projectDigest(t, root, project), "runner-owned paths")

	reworkWrite(t, project, ".shark/other.txt", "x")
	assert.NotEqual(t, base, projectDigest(t, root, project), "other content")
}
