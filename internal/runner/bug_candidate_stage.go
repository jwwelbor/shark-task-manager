package runner

import (
	"path"
	"path/filepath"
	"strings"
)

// stageSelectedPaths replays the snapshot's staging over the index named in env.
// `add -u` stages changes to tracked files, even under an ignored directory,
// where `add -A` exits non-zero. `add -A` is therefore limited to names that hold
// untracked files that are not ignored. Neither reaches a new ignored file that
// the source index holds, so those are added by file name. A removal that the
// source commit already contains is named by none of them.
func stageSelectedPaths(env, selected []string, git bugGitWithEnv) error {
	staged, err := stagedAdditions(env, selected, git)
	if err != nil {
		return err
	}
	if err := stageListedPaths(env, selected, git, "-u", "--cached"); err != nil {
		return err
	}
	if err := stageListedPaths(env, selected, git, "-A", "--others", "--exclude-standard"); err != nil {
		return err
	}
	if len(staged) == 0 {
		return nil
	}
	// `-f` is given file names only, so it takes no unstaged ignored file along.
	_, err = git(env, append([]string{"--literal-pathspecs", "add", "-f", "--"}, staged...)...)
	return err
}

// stagedAdditions lists the selected files that the source index (the ambient
// one) holds, the index named in env does not, and the worktree still has.
func stagedAdditions(env, selected []string, git bugGitWithEnv) ([]string, error) {
	list := func(index []string, mode string) ([]string, error) {
		args := []string{"--literal-pathspecs", "ls-files", "-z", mode, "--"}
		listed, err := git(index, append(args, selected...)...)
		return strings.Split(string(listed), "\x00"), err
	}
	committed, err := list(env, "--cached")
	if err != nil {
		return nil, err
	}
	deleted, err := list(nil, "--deleted")
	if err != nil {
		return nil, err
	}
	indexed, err := list(nil, "--cached")
	if err != nil {
		return nil, err
	}
	skip := map[string]bool{"": true}
	for _, name := range append(committed, deleted...) {
		skip[name] = true
	}
	var staged []string
	for _, name := range indexed {
		if !skip[name] {
			staged = append(staged, name)
			skip[name] = true
		}
	}
	return staged, nil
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
