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

func checkDiscoveryEnvironment(gitErr error) error {
	for _, item := range os.Environ() {
		name, value, _ := strings.Cut(item, "=")
		if !strings.HasPrefix(name, "GIT_") || value == "" {
			continue
		}
		// Pager settings cannot alter repository discovery.
		if name == "GIT_PAGER" {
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
