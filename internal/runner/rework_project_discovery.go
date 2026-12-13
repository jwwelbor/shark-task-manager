package runner

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
)

// proveNoProjectRepository treats only a normal Git exit with no discovery
// overrides or repository markers as a plain non-repository. All ambiguous
// failures retain the original error instead of hiding candidate work.
func proveNoProjectRepository(ctx context.Context, dir string, gitErr error) error {
	if ctx.Err() != nil {
		return ctx.Err()
	}
	var exit *exec.ExitError
	if !errors.As(gitErr, &exit) || exit.ExitCode() < 0 || errors.Is(gitErr, errCandidateTooLarge) {
		return gitErr
	}
	if err := checkDiscoveryEnvironment(gitErr); err != nil {
		return err
	}
	return checkRepositoryMarkers(dir, gitErr)
}

// gitDiscoveryEnv lists Git environment variables that affect repository
// discovery, object/index/worktree location, or configuration sources and
// could cause git rev-parse to misreport a repository as absent.
var gitDiscoveryEnv = map[string]bool{
	"GIT_ALTERNATE_OBJECT_DIRECTORIES": true,
	"GIT_CEILING_DIRECTORIES":          true,
	"GIT_COMMON_DIR":                   true,
	"GIT_CONFIG":                       true,
	"GIT_CONFIG_COUNT":                 true,
	"GIT_CONFIG_GLOBAL":                true,
	"GIT_CONFIG_NOSYSTEM":              true,
	"GIT_CONFIG_PARAMETERS":            true,
	"GIT_CONFIG_SYSTEM":                true,
	"GIT_DIR":                          true,
	"GIT_DISCOVERY_ACROSS_FILESYSTEM":  true,
	"GIT_GRAFT_FILE":                   true,
	"GIT_IMPLICIT_WORK_TREE":           true,
	"GIT_INDEX_FILE":                   true,
	"GIT_NO_REPLACE_OBJECTS":           true,
	"GIT_OBJECT_DIRECTORY":             true,
	"GIT_PREFIX":                       true,
	"GIT_REPLACE_REF_BASE":             true,
	"GIT_SHALLOW_FILE":                 true,
	"GIT_TEST_ASSUME_DIFFERENT_OWNER":  true,
	"GIT_WORK_TREE":                    true,
}

func isGitDiscoveryEnv(name string) bool {
	if gitDiscoveryEnv[name] {
		return true
	}
	return strings.HasPrefix(name, "GIT_CONFIG_KEY_") || strings.HasPrefix(name, "GIT_CONFIG_VALUE_")
}

func checkDiscoveryEnvironment(gitErr error) error {
	for _, item := range os.Environ() {
		name, value, _ := strings.Cut(item, "=")
		if value == "" || !isGitDiscoveryEnv(name) {
			continue
		}
		// The fixture and normal deployment may explicitly disable global config.
		if (name == "GIT_CONFIG_GLOBAL" || name == "GIT_CONFIG_SYSTEM") && value == os.DevNull {
			continue
		}
		if name == "GIT_CONFIG_NOSYSTEM" && value == "1" {
			continue
		}
		return fmt.Errorf("Git discovery environment %s is set: %w", name, gitErr)
	}
	return nil
}

func checkRepositoryMarkers(dir string, gitErr error) error {
	for current := dir; ; current = filepath.Dir(current) {
		for _, marker := range []string{".git", "HEAD", "objects", "refs", "config"} {
			_, err := os.Lstat(filepath.Join(current, marker))
			if err == nil {
				return fmt.Errorf("repository marker at %s: %w", current, gitErr)
			}
			if !errors.Is(err, os.ErrNotExist) {
				return fmt.Errorf("inspect repository marker: %w", err)
			}
		}
		if parent := filepath.Dir(current); parent == current {
			break
		}
	}
	return nil
}
