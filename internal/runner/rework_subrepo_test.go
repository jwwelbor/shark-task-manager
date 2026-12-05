package runner

// TC-C21: work inside submodules and embedded repositories is candidate
// content, so an unchanged one stops the repeat and a changed one does not.

import (
	"fmt"
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

var dirtyShapes = map[string]func(t *testing.T, repo string){
	"untracked files": func(t *testing.T, repo string) { reworkWrite(t, repo, "new.txt", "x") },
	"unborn nested repository": func(t *testing.T, repo string) {
		reworkWrite(t, repo, "nested/new.txt", "x")
		reworkGit(t, filepath.Join(repo, "nested"), "init", "-q")
	},
	"committed nested repository": func(t *testing.T, repo string) { nestedRepo(t, repo, "nested") },
	"dirty submodule": func(t *testing.T, repo string) {
		reworkWrite(t, addSubmodule(t, repo, "sm"), "source.txt", "dirty\n")
	},
}

func TestB092_C21_UnchangedShapesStopTheRepeat(t *testing.T) {
	isolateGit(t)
	for name, shape := range dirtyShapes {
		t.Run(name, func(t *testing.T) {
			rig := newReworkRig(t, "task", "development")
			shape(t, rig.repo)
			rig.script("development", "fail")

			assertRepeatPauses(t, rig, rig.run())
		})
	}
}

var subWork = map[string]func(t *testing.T, sub string){
	"HEAD": func(t *testing.T, sub string) { reworkGit(t, sub, "commit", "-q", "--allow-empty", "-m", "next") },
	"index": func(t *testing.T, sub string) {
		reworkWrite(t, sub, "source.txt", "staged\n")
		reworkGit(t, sub, "add", "source.txt")
		reworkWrite(t, sub, "source.txt", "one\n")
	},
	"tracked bytes":   func(t *testing.T, sub string) { reworkWrite(t, sub, "source.txt", "two\n") },
	"executable mode": func(t *testing.T, sub string) { require.NoError(t, os.Chmod(filepath.Join(sub, "source.txt"), 0o755)) },
	"deletion":        func(t *testing.T, sub string) { require.NoError(t, os.Remove(filepath.Join(sub, "source.txt"))) },
	"untracked bytes": func(t *testing.T, sub string) { reworkWrite(t, sub, "untracked.txt", "two\n") },
}

var subKinds = map[string]func(t *testing.T, repo string) string{
	"submodule": func(t *testing.T, repo string) string { return addSubmodule(t, repo, "sm") },
	"nested":    func(t *testing.T, repo string) string { return nestedRepo(t, repo, "nested") },
	"nested submodule": func(t *testing.T, repo string) string {
		return filepath.Join(addNestedSubmodule(t, repo), "inner")
	},
}

// addNestedSubmodule adds submodule sm, which has its own submodule inner.
func addNestedSubmodule(t *testing.T, repo string) string {
	t.Helper()
	library := reworkRepo(t)
	addSubmodule(t, library, "inner")
	reworkGit(t, repo, "-c", "protocol.file.allow=always", "submodule", "add", "-q", library, "sm")
	reworkGit(t, repo, "-c", "protocol.file.allow=always", "submodule", "update", "-q", "--init", "--recursive")
	reworkGit(t, repo, "commit", "-qm", "add sm")
	return filepath.Join(repo, "sm")
}

func TestB092_C21_SubRepositoryWorkChangesIdentity(t *testing.T) {
	isolateGit(t)
	for kind, create := range subKinds {
		for name, change := range subWork {
			t.Run(kind+" "+name, func(t *testing.T) {
				root := reworkRepo(t)
				sub := create(t, root)
				reworkWrite(t, sub, "untracked.txt", "one\n")
				before := projectDigest(t, root, root)
				require.Equal(t, before, projectDigest(t, root, root))

				change(t, sub)

				assert.NotEqual(t, before, projectDigest(t, root, root))
			})
		}
		t.Run(kind+" ignored output", func(t *testing.T) {
			root := reworkRepo(t)
			sub := create(t, root)
			reworkWrite(t, sub, ".gitignore", "build/\n")
			before := projectDigest(t, root, root)
			reworkWrite(t, sub, "build/out.bin", "x")
			assert.Equal(t, before, projectDigest(t, root, root))
		})
	}
}

// ignoreSubmoduleChanges configures Git to hide every submodule change.
func ignoreSubmoduleChanges(t *testing.T, root string) {
	t.Helper()
	reworkGit(t, root, "config", "submodule.sm.ignore", "all")
	reworkGit(t, root, "config", "diff.ignoreSubmodules", "all")
	reworkGit(t, root, "config", "diff.submodule", "diff")
}

func TestB092_C21_IgnoreSettingsDoNotHideGitlinkChanges(t *testing.T) {
	isolateGit(t)
	root := reworkRepo(t)
	sub := addSubmodule(t, root, "sm")
	ignoreSubmoduleChanges(t, root)
	before := projectDigest(t, root, root)

	reworkGit(t, sub, "commit", "-q", "--allow-empty", "-m", "next")
	moved := projectDigest(t, root, root)
	reworkGit(t, root, "update-index", "--cacheinfo", "160000,"+reworkGit(t, sub, "rev-parse", "HEAD")+",sm")

	assert.NotEqual(t, before, moved, "moved HEAD")
	assert.NotEqual(t, moved, projectDigest(t, root, root), "staged gitlink")
}

// With no checkout in the submodule only the cached diff sees its index entry.
func TestB092_C21_StagedGitlinkOfEmptySubmoduleChangesIdentity(t *testing.T) {
	isolateGit(t)
	root := reworkRepo(t)
	sub := addSubmodule(t, root, "sm")
	first := reworkGit(t, sub, "rev-parse", "HEAD")
	reworkGit(t, sub, "commit", "-q", "--allow-empty", "-m", "next")
	second := reworkGit(t, sub, "rev-parse", "HEAD")
	require.NoError(t, os.RemoveAll(sub))
	require.NoError(t, os.Mkdir(sub, 0o755))
	ignoreSubmoduleChanges(t, root)
	stage := func(commit string) string {
		reworkGit(t, root, "update-index", "--cacheinfo", "160000,"+commit+",sm")
		return projectDigest(t, root, root)
	}

	assert.NotEqual(t, stage(first), stage(second))
}

func TestB092_C21_GitlinkShapesAreDistinct(t *testing.T) {
	isolateGit(t)
	root := reworkRepo(t)
	sub := addSubmodule(t, root, "sm")
	outside := t.TempDir()
	seen := map[string]string{projectDigest(t, root, root): "initialized"}
	record := func(shape string) string {
		digest := projectDigest(t, root, root)
		assert.Empty(t, seen[digest], "%s matches an earlier shape", shape)
		seen[digest] = shape
		return digest
	}
	replace := func(create func()) {
		require.NoError(t, os.RemoveAll(sub))
		create()
	}

	replace(func() {})
	record("missing")
	replace(func() { reworkWrite(t, root, "sm", "file") })
	record("file")
	replace(func() { require.NoError(t, os.Symlink(outside, sub)) })
	link := record("symlink")
	reworkWrite(t, outside, "elsewhere.txt", "x")
	assert.Equal(t, link, projectDigest(t, root, root), "the link is not followed")
	replace(func() { require.NoError(t, os.Mkdir(sub, 0o755)) })
	record("empty")
	reworkGit(t, sub, "init", "-q")
	record("unborn")
}

func TestB092_C21_LinksInSubRepositoryAreNotFollowed(t *testing.T) {
	isolateGit(t)
	root := reworkRepo(t)
	sub := nestedRepo(t, root, "nested")
	reworkWrite(t, sub, "dir/file.txt", "x")
	reworkGit(t, sub, "add", "-A")
	reworkGit(t, sub, "commit", "-qm", "dir")
	outside := t.TempDir()
	reworkWrite(t, outside, "file.txt", "one")
	require.NoError(t, os.RemoveAll(filepath.Join(sub, "dir")))
	require.NoError(t, os.Symlink(outside, filepath.Join(sub, "dir")))
	require.NoError(t, os.Symlink(filepath.Join(outside, "file.txt"), filepath.Join(sub, "link")))
	before := projectDigest(t, root, root)

	reworkWrite(t, outside, "file.txt", "two")

	assert.Equal(t, before, projectDigest(t, root, root))
}

// nestRepositories creates depth untracked repositories, each inside the last.
func nestRepositories(t *testing.T, root string, depth int) {
	t.Helper()
	dir := root
	for i := range depth {
		dir = filepath.Join(dir, fmt.Sprintf("n%d", i))
		reworkWrite(t, dir, "file.txt", "x")
		reworkGit(t, dir, "init", "-q")
	}
}

func TestB092_C21_NestingDepthIsBounded(t *testing.T) {
	isolateGit(t)
	allowed, refused := reworkRepo(t), reworkRepo(t)
	nestRepositories(t, allowed, maxRepositoryDepth)
	nestRepositories(t, refused, maxRepositoryDepth+1)

	projectDigest(t, allowed, allowed)
	_, err := limitedDigest(t, refused, refused, defaultCandidateLimits)

	assert.ErrorContains(t, err, "nest deeper")
}

func TestB092_C21_LevelsShareTheLimits(t *testing.T) {
	isolateGit(t)
	root := reworkRepo(t)
	reworkWrite(t, root, "outer.txt", "x")
	sub := nestedRepo(t, root, "nested")
	limits := defaultCandidateLimits
	// outer.txt, nested/ and the one file inside it.
	limits.untracked = 3
	_, err := limitedDigest(t, root, root, limits)
	require.NoError(t, err)
	limits.untracked = 2
	_, err = limitedDigest(t, root, root, limits)
	assert.ErrorIs(t, err, errCandidateTooLarge, "paths")

	reworkWrite(t, sub, "large.bin", string(make([]byte, 4096)))
	limits = defaultCandidateLimits
	limits.fileBytes = 1024
	_, err = limitedDigest(t, root, root, limits)
	assert.ErrorIs(t, err, errCandidateTooLarge, "file bytes")
	limits = defaultCandidateLimits
	limits.totalBytes = 4096
	_, err = limitedDigest(t, root, root, limits)
	assert.ErrorIs(t, err, errCandidateTooLarge, "total bytes")
}

var unusableRepositories = map[string]func(t *testing.T, root string){
	"hidden index flag in the checkout": func(t *testing.T, root string) {
		reworkGit(t, root, "update-index", "--assume-unchanged", "source.txt")
	},
	"non-repository submodule directory": func(t *testing.T, root string) {
		sub := addSubmodule(t, root, "sm")
		require.NoError(t, os.Remove(filepath.Join(sub, ".git")))
	},
	"broken HEAD": func(t *testing.T, root string) {
		sub := nestedRepo(t, root, "nested")
		reworkWrite(t, sub, ".git/"+reworkGit(t, sub, "symbolic-ref", "HEAD"), "garbage\n")
	},
	"hidden index flag": func(t *testing.T, root string) {
		reworkGit(t, nestedRepo(t, root, "nested"), "update-index", "--assume-unchanged", "source.txt")
	},
}

func TestB092_C21_UnusableRepositoriesAreErrors(t *testing.T) {
	isolateGit(t)
	for name, create := range unusableRepositories {
		t.Run(name, func(t *testing.T) {
			root := reworkRepo(t)
			create(t, root)
			_, err := limitedDigest(t, root, root, defaultCandidateLimits)
			assert.Error(t, err)
		})
	}
}
