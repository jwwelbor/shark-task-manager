// Package checkout binds a Shark project to one registered Git checkout so a
// parent can later prove that bytes it reads came from that exact checkout.
package checkout

import (
	"context"
	"encoding/json"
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
	return bind(ctx, root, nil)
}

// BindMatching binds only the project directory observed during selection.
// It checks before creating a registration marker.
func BindMatching(ctx context.Context, root string, selected os.FileInfo) (Binding, error) {
	if selected == nil {
		return Binding{}, fmt.Errorf("%w: missing selected directory identity", ErrMismatch)
	}
	return bind(ctx, root, selected)
}

func bind(ctx context.Context, root string, selected os.FileInfo) (Binding, error) {
	canonical, gitDir, err := locate(ctx, root)
	if err != nil {
		return Binding{}, err
	}
	binding := Binding{Root: canonical, GitDir: gitDir}
	project, err := os.OpenRoot(canonical)
	if err != nil {
		return Binding{}, err
	}
	defer func() { _ = project.Close() }()
	if selected != nil {
		current, err := project.Stat(".")
		if err != nil || !os.SameFile(selected, current) {
			return Binding{}, fmt.Errorf("%w: selected project changed before binding", ErrMismatch)
		}
	}
	admin, err := binding.openRegistration(ctx, project)
	if err != nil {
		return Binding{}, err
	}
	defer func() { _ = admin.Close() }()
	binding.Marker, err = ensureMarker(admin)
	if err != nil {
		return Binding{}, err
	}
	if err := binding.verifyRegistration(admin, project); err != nil {
		return Binding{}, fmt.Errorf("%w: %w", ErrMismatch, err)
	}
	return binding, nil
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
	admin, err := b.openRegistration(ctx, handle)
	if err != nil {
		return err
	}
	defer func() { _ = admin.Close() }()
	marker, err := readMarker(admin)
	if err != nil {
		return fmt.Errorf("%w: registration marker: %w", ErrMismatch, err)
	}
	if marker != b.Marker {
		return fmt.Errorf("%w: registration marker is different", ErrMismatch)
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

type contextKey struct{}

// WithBinding carries a persisted binding to the transition that may need to
// read the bound checkout's report.
func WithBinding(ctx context.Context, binding *Binding) context.Context {
	if binding == nil {
		return ctx
	}
	return context.WithValue(ctx, contextKey{}, binding)
}

// FromContext returns the binding WithBinding stored, or nil.
func FromContext(ctx context.Context) *Binding {
	binding, _ := ctx.Value(contextKey{}).(*Binding)
	return binding
}

// identityPrefix marks a run identity's evidence root as a checkout binding.
const identityPrefix = "checkout:"

// Encode returns the form a run identity stores for the binding.
func (b Binding) Encode() (string, error) {
	data, err := json.Marshal(b)
	if err != nil {
		return "", fmt.Errorf("encode checkout binding: %w", err)
	}
	return identityPrefix + string(data), nil
}

// IsEncoded reports whether a run identity's evidence root is a checkout binding.
func IsEncoded(value string) bool { return strings.HasPrefix(value, identityPrefix) }

// Decode parses a run identity's evidence root. An empty value means the
// parent project and yields nil.
func Decode(value string) (*Binding, error) {
	if value == "" {
		return nil, nil
	}
	raw, ok := strings.CutPrefix(value, identityPrefix)
	if !ok {
		return nil, fmt.Errorf("run identity evidence root is not a checkout binding")
	}
	var binding Binding
	if err := json.Unmarshal([]byte(raw), &binding); err != nil || binding.Root == "" || binding.GitDir == "" || binding.Marker == "" {
		return nil, fmt.Errorf("run identity checkout binding is invalid")
	}
	return &binding, nil
}
