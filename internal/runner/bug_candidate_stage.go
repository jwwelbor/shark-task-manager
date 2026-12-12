package runner

import (
	"path"
	"path/filepath"
	"strings"
)

// stageSelectedPaths replays the snapshot's staging over the index named in env.
// `git add` rejects a name that is in neither that index nor the worktree, which
// is the state of a removal that the source commit already contains.
func stageSelectedPaths(env, selected []string, git bugGitWithEnv) error {
	args := append([]string{"--literal-pathspecs", "ls-files", "-z", "--cached", "--others", "--"}, selected...)
	listed, err := git(env, args...)
	if err != nil {
		return err
	}
	present := presentGitPaths(string(listed))
	add := []string{"--literal-pathspecs", "add", "-A", "--"}
	options := len(add)
	for _, name := range selected {
		if present[path.Clean(filepath.ToSlash(name))] {
			add = append(add, name)
		}
	}
	// `git add -A --` without a pathspec would stage the whole worktree.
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
