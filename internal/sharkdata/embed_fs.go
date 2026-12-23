// Package sharkdata embeds the canonical shark-data/ tree shipped with the
// shark binary and exposes lifecycle helpers (init / upgrade / validate).
//
// Layout shipped:
//
//	shark-data/
//	  prompts/   skills/   agents/   workflow/   file_templates/   overrides/
//	  README.md
//
// All operations work against a project-local <root>/shark-data/ directory.
// `shark init` copies the embedded tree there; `shark upgrade` refreshes
// everything except <root>/shark-data/overrides/; `shark validate` checks the
// tree against the engine's expectations.
package sharkdata

import (
	"embed"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"strings"
)

// embeddedFS holds the canonical default shark-data/ tree shipped in the
// binary. The internal/sharkdata/default_data/ directory is the source (it is
// what ships with the tool); `shark init` materializes it to <project>/shark-data/.
// Files under default_data/overrides/ are intentionally embedded too — `shark
// init` copies them so a fresh project starts with the overrides/ skeleton
// already in place. `shark upgrade` skips overrides/.
//
//go:embed all:default_data
var embeddedFS embed.FS

// embedRootDir is the prefix every entry in embeddedFS carries. We strip it
// when materializing onto disk so that <project>/shark-data/<path> mirrors
// shark-data/<path> from the embedded tree.
const embedRootDir = "default_data"

// SharkDataDirName is the directory name that init lays down at the project
// root. It's a constant (not configurable) to keep harness/skill assumptions
// stable; users override behavior via shark-data/overrides/, not by renaming.
const SharkDataDirName = "shark-data"

// DiffSummary describes what `shark upgrade` did or would do. Files outside
// overrides/ are categorized; the overrides/ subtree is reported separately
// for visibility.
type DiffSummary struct {
	Added            []string
	Updated          []string
	Unchanged        []string
	SkippedOverrides []string
}

// ErrAlreadyInitialized signals that <projectRoot>/shark-data/ already exists
// and Init declined to overwrite it.
var ErrAlreadyInitialized = errors.New("shark-data/ already exists at project root (use 'shark upgrade' to refresh)")

// ReadEmbedded reads a file from the embedded canonical shark-data/ tree using
// a relative path (e.g. "prompts/task/draft.md"). This enables hybrid
// embed/disk resolution: callers first check disk, then fall back to this
// function when the file is absent on disk.
//
// The relPath must not be absolute and must not escape the bundle root via "..".
// Returns (nil, fs.ErrNotExist) when the path does not exist in the embedded tree.
func ReadEmbedded(relPath string) ([]byte, error) {
	if filepath.IsAbs(relPath) {
		return nil, fmt.Errorf("sharkdata.ReadEmbedded: path must be relative: %q", relPath)
	}
	// Convert OS-native separators to forward slashes (embed.FS always uses /).
	fsPath := strings.ReplaceAll(relPath, string(filepath.Separator), "/")
	// Reject upward traversal.
	if cleaned := path.Clean(fsPath); cleaned == ".." || strings.HasPrefix(cleaned, "../") {
		return nil, fmt.Errorf("sharkdata.ReadEmbedded: path must not escape bundle root: %q", relPath)
	}
	data, err := embeddedFS.ReadFile(embedRootDir + "/" + fsPath)
	if err != nil {
		return nil, err
	}
	return data, nil
}

// EmbeddedFS returns the raw embed.FS rooted at the default_data/ tree.
// The FS root prefix is embedRootDir ("default_data"); callers accessing
// individual files must include this prefix. Prefer ReadEmbedded for
// single-file access.
func EmbeddedFS() (fs.FS, string) {
	return embeddedFS, embedRootDir
}

// Init copies the embedded canonical shark-data/ tree to <projectRoot>/shark-data/.
//
// Behavior:
//   - Idempotent. If <projectRoot>/shark-data/ already exists, returns
//     ErrAlreadyInitialized rather than overwriting. Callers wanting a refresh
//     should use Upgrade.
//   - Creates parent directories as needed.
//   - Preserves embedded-file content byte-for-byte.
//   - Returns the destination path on success.
func Init(projectRoot string) (string, error) {
	return InitAt(filepath.Join(projectRoot, SharkDataDirName))
}

// InitAt is the resolution-aware variant of Init: it materializes the embedded
// tree at an explicit bundle root (dest) rather than assuming
// <projectRoot>/shark-data. Callers pass the root selected by shark_data_path
// so init writes to the same directory validate/workflow/prompt resolution read
// from. Init delegates here with the default <projectRoot>/shark-data.
func InitAt(dest string) (string, error) {
	if _, err := os.Stat(dest); err == nil {
		return dest, ErrAlreadyInitialized
	}

	if err := copyEmbedded(dest); err != nil {
		return "", fmt.Errorf("shark init: %w", err)
	}
	return dest, nil
}

// Upgrade refreshes <projectRoot>/shark-data/ from the embedded canonical
// tree, preserving <projectRoot>/shark-data/overrides/ untouched.
//
// Behavior:
//   - Refuses to operate when <projectRoot>/shark-data/ does not exist
//     (run Init first).
//   - For every embedded file outside overrides/, writes the embedded content
//     to disk (creating directories as needed). Removes nothing — files added
//     locally outside overrides/ are left in place but flagged in the diff
//     summary so the user can decide.
//   - Embedded files under overrides/ are NEVER applied. The overrides/
//     directory is exclusively user territory after Init.
//
// dryRun=true returns a non-nil DiffSummary describing what would change
// without writing anything.
func Upgrade(projectRoot string, dryRun bool) (*DiffSummary, error) {
	return UpgradeAt(filepath.Join(projectRoot, SharkDataDirName), dryRun)
}

// UpgradeAt is the resolution-aware variant of Upgrade: it refreshes an
// explicit bundle root (dest) rather than assuming <projectRoot>/shark-data,
// so it honors a custom shark_data_path. Upgrade delegates here with the
// default <projectRoot>/shark-data. overrides/ is still never overwritten.
func UpgradeAt(dest string, dryRun bool) (*DiffSummary, error) {
	if err := validateUpgradeDest(dest); err != nil {
		return nil, err
	}

	summary := &DiffSummary{}
	err := walkEmbedded(func(relPath string, data []byte, isDir bool) error {
		return upgradeEntry(dest, dryRun, summary, relPath, data, isDir)
	})
	if err != nil {
		return summary, err
	}
	return summary, nil
}

func validateUpgradeDest(dest string) error {
	info, err := os.Stat(dest)
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return fmt.Errorf("shark upgrade: %s does not exist — run 'shark init' first", dest)
		}
		return fmt.Errorf("shark upgrade: failed to stat %s: %w", dest, err)
	}
	if !info.IsDir() {
		return fmt.Errorf("shark upgrade: %s is not a directory", dest)
	}
	return nil
}

func upgradeEntry(dest string, dryRun bool, summary *DiffSummary, relPath string, data []byte, isDir bool) error {
	// Skip the overrides/ subtree entirely. walkEmbedded always reports
	// POSIX (forward-slash) relative paths, so a single "overrides/" prefix
	// check is sufficient.
	if relPath == "overrides" || strings.HasPrefix(relPath, "overrides/") {
		summary.SkippedOverrides = append(summary.SkippedOverrides, relPath)
		return nil
	}

	dstPath := filepath.Join(dest, relPath)
	if isDir {
		if !dryRun {
			if err := os.MkdirAll(dstPath, 0755); err != nil {
				return fmt.Errorf("mkdir %s: %w", dstPath, err)
			}
		}
		return nil
	}
	return classifyAndWriteUpgradeFile(dstPath, relPath, data, dryRun, summary)
}

func classifyAndWriteUpgradeFile(dstPath, relPath string, data []byte, dryRun bool, summary *DiffSummary) error {
	existing, readErr := os.ReadFile(dstPath)
	switch {
	case errors.Is(readErr, fs.ErrNotExist):
		summary.Added = append(summary.Added, relPath)
	case readErr != nil:
		return fmt.Errorf("read %s: %w", dstPath, readErr)
	case string(existing) == string(data):
		summary.Unchanged = append(summary.Unchanged, relPath)
	default:
		summary.Updated = append(summary.Updated, relPath)
	}

	if dryRun {
		return nil
	}
	if err := os.MkdirAll(filepath.Dir(dstPath), 0755); err != nil {
		return fmt.Errorf("mkdir %s: %w", filepath.Dir(dstPath), err)
	}
	if err := os.WriteFile(dstPath, data, 0644); err != nil {
		return fmt.Errorf("write %s: %w", dstPath, err)
	}
	return nil
}

// copyEmbedded materializes the embedded tree under dest. Only called from
// Init, where the caller has already verified the destination does not exist.
func copyEmbedded(dest string) error {
	if err := os.MkdirAll(dest, 0755); err != nil {
		return fmt.Errorf("mkdir dest: %w", err)
	}

	return walkEmbedded(func(relPath string, data []byte, isDir bool) error {
		if relPath == "" {
			return nil
		}
		dstPath := filepath.Join(dest, relPath)
		if isDir {
			if err := os.MkdirAll(dstPath, 0755); err != nil {
				return fmt.Errorf("mkdir %s: %w", dstPath, err)
			}
			return nil
		}
		if err := os.MkdirAll(filepath.Dir(dstPath), 0755); err != nil {
			return fmt.Errorf("mkdir %s: %w", filepath.Dir(dstPath), err)
		}
		if err := os.WriteFile(dstPath, data, 0644); err != nil {
			return fmt.Errorf("write %s: %w", dstPath, err)
		}
		return nil
	})
}

// walkEmbedded invokes visit for every file and directory under embedRootDir
// in embeddedFS, passing paths RELATIVE to embedRootDir. Empty directories
// are reported (so init/upgrade preserve directory layout even when the only
// content is a .gitkeep).
func walkEmbedded(visit func(relPath string, data []byte, isDir bool) error) error {
	return fs.WalkDir(embeddedFS, embedRootDir, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, err := filepath.Rel(embedRootDir, p)
		if err != nil {
			return err
		}
		if rel == "." {
			rel = ""
		}
		// Convert OS-native separator output of filepath.Rel back to
		// forward slashes for consistency in summary output.
		relPosix := filepath.ToSlash(rel)
		if d.IsDir() {
			return visit(relPosix, nil, true)
		}
		// Files: read content.
		data, err := embeddedFS.ReadFile(p)
		if err != nil {
			return fmt.Errorf("read embedded %s: %w", p, err)
		}
		return visit(relPosix, data, false)
	})
}

// CopyEmbeddedTreeForTest exposes the embedded tree so tests can build
// expected file lists without re-walking embeddedFS through fs.WalkDir.
func CopyEmbeddedTreeForTest() ([]string, error) {
	var paths []string
	err := walkEmbedded(func(rel string, _ []byte, isDir bool) error {
		if !isDir && rel != "" {
			paths = append(paths, rel)
		}
		return nil
	})
	return paths, err
}

func relTo(root, full string) string {
	rel, err := filepath.Rel(root, full)
	if err != nil {
		return full
	}
	return filepath.ToSlash(rel)
}

func fileExists(p string) bool {
	info, err := os.Stat(p)
	if err != nil {
		return false
	}
	return !info.IsDir()
}
