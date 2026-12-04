package runner

// Checkout fixtures shared by the sub-repository identity tests.

import (
	"context"
	"path/filepath"
	"testing"
)

// isolateGit keeps the operator's Git configuration out of a fixture.
func isolateGit(t *testing.T) {
	t.Helper()
	t.Setenv("GIT_CONFIG_GLOBAL", "/dev/null")
	t.Setenv("GIT_CONFIG_NOSYSTEM", "1")
}

// addSubmodule registers and commits a new submodule and returns its path.
func addSubmodule(t *testing.T, repo, name string) string {
	t.Helper()
	source := reworkRepo(t)
	reworkGit(t, repo, "-c", "protocol.file.allow=always", "submodule", "add", "-q", source, name)
	reworkGit(t, repo, "commit", "-qm", "add "+name)
	return filepath.Join(repo, name)
}

// nestedRepo is a committed repository embedded, untracked, in another.
func nestedRepo(t *testing.T, repo, name string) string {
	t.Helper()
	dir := filepath.Join(repo, name)
	reworkWrite(t, dir, "source.txt", "one\n")
	reworkGit(t, dir, "init", "-q")
	reworkGit(t, dir, "add", "-A")
	reworkGit(t, dir, "commit", "-qm", "base")
	return dir
}

func limitedDigest(t *testing.T, root, project string, limits candidateLimits) (string, error) {
	t.Helper()
	pin := pinCheckout(root)
	defer pin.close()
	return boundedCandidateDigest(context.Background(), RunOptions{ProjectRoot: project, WorkingDir: root}, pin, limits)
}

func projectDigest(t *testing.T, root, project string) string {
	t.Helper()
	digest, err := limitedDigest(t, root, project, defaultCandidateLimits)
	if err != nil {
		t.Fatalf("identify %s: %v", root, err)
	}
	return digest
}
