// Package checkout binds a Shark project to one registered Git checkout so a
// parent can later prove that bytes it reads came from that exact checkout.
package checkout

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/jwwelbor/shark-task-manager/internal/gitutil"
)

// markerName is the parent-created opaque file kept in the per-worktree Git
// administrative directory, outside any report or worker result.
const markerName = "shark-checkout-marker"

// ErrMismatch reports that the checkout no longer matches its binding.
var ErrMismatch = errors.New("checkout binding mismatch")

// Binding identifies one registration of a checkout. A removed and re-created
// checkout can reuse the path, Git directory name and commit, so only the
// marker distinguishes the registration.
type Binding struct {
	Root   string `json:"root"`
	GitDir string `json:"git_dir"`
	Marker string `json:"marker"`
}

// Bind records the registration of the project at root. The marker is created
// once per registration and reused afterwards.
func Bind(ctx context.Context, root string) (Binding, error) {
	canonical, gitDir, err := locate(ctx, root)
	if err != nil {
		return Binding{}, err
	}
	marker, err := ensureMarker(gitDir)
	if err != nil {
		return Binding{}, err
	}
	return Binding{Root: canonical, GitDir: gitDir, Marker: marker}, nil
}

// Open verifies the registration and returns a handle on the project
// directory. Reads through the handle cannot follow a path change made after
// verification, and cannot leave the directory.
func (b Binding) Open(ctx context.Context) (*os.Root, error) {
	if b.Root == "" || b.GitDir == "" || b.Marker == "" {
		return nil, fmt.Errorf("%w: incomplete binding", ErrMismatch)
	}
	handle, err := os.OpenRoot(b.Root)
	if err != nil {
		return nil, fmt.Errorf("open bound checkout: %w", err)
	}
	if err := b.verify(ctx, handle); err != nil {
		_ = handle.Close() // Nothing was read; the verification error is the result.
		return nil, err
	}
	return handle, nil
}

func (b Binding) verify(ctx context.Context, handle *os.Root) error {
	opened, err := handle.Stat(".")
	if err != nil {
		return fmt.Errorf("stat bound checkout: %w", err)
	}
	canonical, gitDir, err := locate(ctx, b.Root)
	if err != nil {
		return fmt.Errorf("%w: %v", ErrMismatch, err)
	}
	current, err := os.Stat(canonical)
	if err != nil || !os.SameFile(opened, current) || canonical != b.Root {
		return fmt.Errorf("%w: project directory changed", ErrMismatch)
	}
	if gitDir != b.GitDir {
		return fmt.Errorf("%w: Git directory %q is not %q", ErrMismatch, gitDir, b.GitDir)
	}
	data, err := os.ReadFile(filepath.Join(gitDir, markerName))
	if err != nil || strings.TrimSpace(string(data)) != b.Marker {
		return fmt.Errorf("%w: registration marker is missing or different", ErrMismatch)
	}
	return nil
}

func locate(ctx context.Context, root string) (string, string, error) {
	absolute, err := filepath.Abs(root)
	if err != nil {
		return "", "", err
	}
	canonical, err := filepath.EvalSymlinks(absolute)
	if err != nil {
		return "", "", fmt.Errorf("resolve checkout %q: %w", root, err)
	}
	out, err := gitutil.Command(ctx, "-c", "core.fsmonitor=false", "-C", canonical, "rev-parse", "--absolute-git-dir").Output()
	if err != nil {
		return "", "", fmt.Errorf("find Git directory of %q: %w", canonical, err)
	}
	gitDir, err := filepath.EvalSymlinks(strings.TrimSpace(string(out)))
	if err != nil {
		return "", "", fmt.Errorf("resolve Git directory: %w", err)
	}
	return canonical, gitDir, nil
}

func ensureMarker(gitDir string) (string, error) {
	path := filepath.Join(gitDir, markerName)
	if data, err := os.ReadFile(path); err == nil {
		return strings.TrimSpace(string(data)), nil
	} else if !errors.Is(err, os.ErrNotExist) {
		return "", fmt.Errorf("read checkout marker: %w", err)
	}
	raw := make([]byte, 16)
	if _, err := rand.Read(raw); err != nil {
		return "", fmt.Errorf("create checkout marker: %w", err)
	}
	marker := hex.EncodeToString(raw)
	file, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if errors.Is(err, os.ErrExist) {
		data, readErr := os.ReadFile(path)
		return strings.TrimSpace(string(data)), readErr
	}
	if err != nil {
		return "", fmt.Errorf("create checkout marker: %w", err)
	}
	if _, err := file.WriteString(marker + "\n"); err != nil {
		_ = file.Close() // The write error is the result.
		return "", fmt.Errorf("write checkout marker: %w", err)
	}
	if err := file.Close(); err != nil {
		return "", fmt.Errorf("write checkout marker: %w", err)
	}
	return marker, nil
}
