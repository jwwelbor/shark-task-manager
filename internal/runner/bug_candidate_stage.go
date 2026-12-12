package runner

import (
	"path"
	"path/filepath"
	"strings"
)

// stageSelectedPaths replays the snapshot's staging over the index named in env.
// `add -u` stages changes to tracked files, even under an ignored directory,
// where `add -A` exits non-zero. `add -A` is therefore limited to names that hold
// untracked files that are not ignored. A removal that the source commit already
// contains is named by neither.
func stageSelectedPaths(env, selected []string, git bugGitWithEnv) error {
	if err := stageListedPaths(env, selected, git, "-u", "--cached"); err != nil {
		return err
	}
	return stageListedPaths(env, selected, git, "-A", "--others", "--exclude-standard")
}

// stageListedPaths runs `git add <mode>` for the selected names that the
// ls-files listing holds.
func stageListedPaths(env, selected []string, git bugGitWithEnv, mode string, listing ...string) error {
	args := append([]string{"--literal-pathspecs", "ls-files", "-z"}, listing...)
	listed, err := git(env, append(append(args, "--"), selected...)...)
	if err != nil {
		return err
	}
	present := presentGitPaths(string(listed))
	add := []string{"--literal-pathspecs", "add", mode, "--"}
	options := len(add)
	for _, name := range selected {
		if present[path.Clean(filepath.ToSlash(name))] {
			add = append(add, name)
		}
	}
	// `git add` without a pathspec would stage the whole worktree.
	if len(add) == options {
		return nil
	}
	_, err = git(env, add...)
	return err
}

// presentGitPaths indexes NUL-separated Git names and their parent directories.
func presentGitPaths(listed string) map[string]bool {
	// "." is the whole tree, present as soon as anything is listed.
	present := map[string]bool{".": listed != ""}
	for _, name := range strings.Split(listed, "\x00") {
		for name = strings.TrimSuffix(name, "/"); name != "" && name != "." && !present[name]; name = path.Dir(name) {
			present[name] = true
		}
	}
	return present
}
