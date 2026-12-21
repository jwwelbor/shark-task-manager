package services

import (
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
)

// resolveCanonicalRoot resolves projectRoot to both its absolute and
// symlink-canonicalized forms.
func resolveCanonicalRoot(projectRoot, op string) (string, string, error) {
	absRoot, err := filepath.Abs(projectRoot)
	if err != nil {
		return "", "", fmt.Errorf("%s: failed to resolve project root: %w", op, err)
	}
	rootCanon, err := filepath.EvalSymlinks(absRoot)
	if err != nil {
		return "", "", fmt.Errorf("%s: failed to canonicalize project root: %w", op, err)
	}
	return absRoot, rootCanon, nil
}

// readScopedFile validates root containment and read file-scope policy before
// reading at most viewerFileSizeLimit bytes from filePath inside projectRoot.
func readScopedFile(projectRoot, filePath, op string, rejectAbs bool, authTokenFile string) (*FileResponse, error) {
	targetCanon, relPath, exists, err := resolveReadTarget(projectRoot, filePath, op, rejectAbs, authTokenFile)
	if err != nil {
		return nil, err
	}
	if !exists {
		return &FileResponse{Exists: false}, nil
	}
	return readBoundedFile(targetCanon, relPath, op)
}

func resolveReadTarget(projectRoot, filePath, op string, rejectAbs bool, authTokenFile string) (string, string, bool, error) {
	if rejectAbs && filepath.IsAbs(filePath) {
		return "", "", false, &SecurityError{Path: filePath}
	}
	absRoot, rootCanon, err := resolveCanonicalRoot(projectRoot, op)
	if err != nil {
		return "", "", false, err
	}
	absPath := filePath
	if !filepath.IsAbs(filePath) {
		absPath = filepath.Join(absRoot, filePath)
	}
	denied := resolveDeniedPaths(absRoot, rootCanon, authTokenFile)
	if err := checkPreflightReadScope(absRoot, rootCanon, absPath, denied); err != nil {
		return "", "", false, err
	}
	targetCanon, err := filepath.EvalSymlinks(absPath)
	if os.IsNotExist(err) {
		return "", "", false, nil
	}
	if err != nil {
		return "", "", false, fmt.Errorf("%s: failed to canonicalize file path: %w", op, err)
	}
	relPath, err := verifyCanonicalReadScope(rootCanon, targetCanon, denied)
	if err != nil {
		return "", "", false, err
	}
	return targetCanon, relPath, true, nil
}

func checkPreflightReadScope(absRoot, rootCanon, absPath string, denied []string) error {
	cleanAbs := filepath.Clean(absPath)
	baseRoot := ""
	switch {
	case isContained(absRoot, cleanAbs):
		baseRoot = absRoot
	case isContained(rootCanon, cleanAbs):
		baseRoot = rootCanon
	default:
		return &SecurityError{Path: cleanAbs}
	}
	cleanRel, err := filepath.Rel(baseRoot, cleanAbs)
	if err != nil {
		return &SecurityError{Path: cleanAbs}
	}
	if validateReadFileScope(cleanRel, denied...) != nil {
		return &SecurityError{Path: cleanAbs}
	}
	return nil
}

func verifyCanonicalReadScope(rootCanon, targetCanon string, denied []string) (string, error) {
	if !isContained(rootCanon, targetCanon) {
		return "", &SecurityError{Path: targetCanon}
	}
	relPath, err := filepath.Rel(rootCanon, targetCanon)
	if err != nil {
		return "", fmt.Errorf("failed to compute relative path: %w", err)
	}
	if validateReadFileScope(relPath, denied...) != nil {
		return "", &SecurityError{Path: targetCanon}
	}
	return relPath, nil
}

func readBoundedFile(targetCanon, relPath, op string) (*FileResponse, error) {
	f, err := os.Open(targetCanon)
	if os.IsNotExist(err) {
		return &FileResponse{Exists: false}, nil
	}
	if err != nil {
		return nil, fmt.Errorf("%s: failed to open %q: %w", op, targetCanon, err)
	}
	defer f.Close()

	raw, err := io.ReadAll(io.LimitReader(f, int64(viewerFileSizeLimit)+1))
	if err != nil {
		return nil, fmt.Errorf("%s: failed to read %q: %w", op, targetCanon, err)
	}
	if len(raw) > viewerFileSizeLimit {
		return nil, &FileTooLargeError{Path: targetCanon, LimitMiB: 2}
	}
	return &FileResponse{
		Exists:  true,
		Content: string(raw),
		Path:    relPath,
	}, nil
}

// listScopedFolderFiles validates containment and sensitive-path denylist on
// relPath before listing immediate children with sensitive entries omitted.
func (s *ViewerService) listScopedFolderFiles(relPath string) (*FolderFilesResponse, error) {
	if filepath.IsAbs(relPath) {
		return nil, &SecurityError{Path: relPath}
	}
	root, err := s.canonicalProjectRoot("folder files")
	if err != nil {
		return nil, err
	}
	denied := resolveDeniedPaths(root.absPath, root.canonical, s.authTokenFile)
	if err := checkFolderPreflightScope(root.absPath, relPath, denied); err != nil {
		return nil, err
	}
	resolved, err := root.resolveRelativePath(relPath)
	if err != nil {
		return nil, fmt.Errorf("folder files: resolve directory path: %w", err)
	}
	relDir, err := verifyCanonicalReadScope(root.canonical, resolved.canonical, denied)
	if err != nil {
		return nil, err
	}
	if !resolved.exists {
		return emptyFolderFiles(relPath), nil
	}
	entries, exists, err := readFolderEntries(resolved.canonical)
	if err != nil {
		return nil, fmt.Errorf("folder files: %w", err)
	}
	if !exists {
		return emptyFolderFiles(relPath), nil
	}
	visible := filterDeniedDirEntries(root.canonical, resolved.canonical, relDir, entries, denied)
	return &FolderFilesResponse{DirPath: relDir, Entries: folderFileEntries(relDir, visible)}, nil
}

func checkFolderPreflightScope(absRoot, relPath string, denied []string) error {
	cleanAbs := filepath.Clean(filepath.Join(absRoot, relPath))
	if !isContained(absRoot, cleanAbs) {
		return &SecurityError{Path: relPath}
	}
	cleanRel, err := filepath.Rel(absRoot, cleanAbs)
	if err != nil {
		return &SecurityError{Path: relPath}
	}
	if validateReadFileScope(cleanRel, denied...) != nil {
		return &SecurityError{Path: relPath}
	}
	return nil
}

func filterDeniedDirEntries(rootCanon, dirCanon, relDir string, entries []os.DirEntry, denied []string) []os.DirEntry {
	filtered := make([]os.DirEntry, 0, len(entries))
	for _, entry := range entries {
		entryRel := filepath.Join(relDir, entry.Name())
		if isDeniedPath(entryRel, denied...) {
			continue
		}
		if entry.Type()&os.ModeSymlink != 0 && isSymlinkToDeniedPath(rootCanon, filepath.Join(dirCanon, entry.Name()), denied) {
			continue
		}
		filtered = append(filtered, entry)
	}
	return filtered
}

func isSymlinkToDeniedPath(rootCanon, entryAbs string, denied []string) bool {
	targetCanon, err := filepath.EvalSymlinks(entryAbs)
	if err != nil {
		// Dangling ENOENT symlinks have no target; permission/loop errors fail closed.
		return !os.IsNotExist(err)
	}
	if !isContained(rootCanon, targetCanon) {
		return true
	}
	rel, err := filepath.Rel(rootCanon, targetCanon)
	if err != nil {
		return true
	}
	return isDeniedPath(rel, denied...)
}

func isDeniedNavFolder(root canonicalProjectRoot, rawPath, authTokenFile string) bool {
	trimmed := strings.TrimSpace(rawPath)
	if trimmed == "" || filepath.IsAbs(trimmed) {
		return false
	}
	cleanPath := filepath.Clean(trimmed)
	denied := resolveDeniedPaths(root.absPath, root.canonical, authTokenFile)
	if isDeniedPath(cleanPath, denied...) {
		return true
	}
	resolved, err := root.resolveRelativePath(cleanPath)
	if err != nil || !isContained(root.canonical, resolved.canonical) {
		return false
	}
	rel, err := filepath.Rel(root.canonical, resolved.canonical)
	return err == nil && isDeniedPath(rel, denied...)
}
