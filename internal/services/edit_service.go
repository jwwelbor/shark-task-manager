package services

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
)

// EditService provides filesystem write operations for the web viewer.
// It is the write-side counterpart to ViewerService.File / FileByPath.
// Kept separate per ADR-E27-003: ViewerService is explicitly read-only.
type EditService struct {
	projectRoot   string
	authTokenFile string
}

// NewEditService creates a new EditService rooted at projectRoot.
func NewEditService(projectRoot string) *EditService {
	return &EditService{projectRoot: projectRoot}
}

// WithAuthTokenFile configures an optional auth_token_file path to exclude
// from viewer writes when it resolves inside projectRoot.
func (s *EditService) WithAuthTokenFile(path string) *EditService {
	s.authTokenFile = path
	return s
}

// WriteFileResult is returned on successful writes.
type WriteFileResult struct {
	Path         string `json:"path"`
	BytesWritten int    `json:"bytes_written"`
}

// WriteFile writes content to the file at the given relative path within
// the project root.
//
// Security: rejects absolute paths, paths resolving outside projectRoot,
// sensitive paths, and extensions outside the documentation write allowlist.
//
// Atomicity: writes to a unique temp file in the same directory, then os.Rename.
// Removes the temp file on failure.
//
// Returns SecurityError if the path escapes projectRoot or violates scope policy.
func (s *EditService) WriteFile(ctx context.Context, relPath string, content string) (*WriteFileResult, error) {
	_ = ctx
	targetCanon, relResult, err := s.resolveWriteTarget(relPath)
	if err != nil {
		return nil, err
	}
	if err := writeAtomicFile(targetCanon, content); err != nil {
		return nil, err
	}
	return &WriteFileResult{
		Path:         relResult,
		BytesWritten: len(content),
	}, nil
}

func (s *EditService) resolveWriteTarget(relPath string) (string, string, error) {
	if filepath.IsAbs(relPath) {
		return "", "", &SecurityError{Path: relPath}
	}
	absRoot, rootCanon, err := resolveCanonicalRoot(s.projectRoot, "edit service")
	if err != nil {
		return "", "", err
	}
	absPath := filepath.Join(absRoot, relPath)
	if !isContained(absRoot, absPath) {
		return "", "", &SecurityError{Path: absPath}
	}
	denied := resolveDeniedPaths(absRoot, rootCanon, s.authTokenFile)
	if err := checkPreflightEditScope(absRoot, absPath, denied); err != nil {
		return "", "", err
	}
	targetCanon, err := canonicalizeWriteTarget(absPath)
	if err != nil {
		return "", "", err
	}
	relFromRoot, err := verifyCanonicalEditScope(rootCanon, targetCanon, denied)
	if err != nil {
		return "", "", err
	}
	return targetCanon, relFromRoot, nil
}

func checkPreflightEditScope(absRoot, absPath string, denied []string) error {
	cleanRel, err := filepath.Rel(absRoot, absPath)
	if err != nil {
		return &SecurityError{Path: absPath}
	}
	if validateEditFileScope(cleanRel, denied...) != nil {
		return &SecurityError{Path: absPath}
	}
	return nil
}

func verifyCanonicalEditScope(rootCanon, targetCanon string, denied []string) (string, error) {
	if !isContained(rootCanon, targetCanon) {
		return "", &SecurityError{Path: targetCanon}
	}
	relFromRoot, err := filepath.Rel(rootCanon, targetCanon)
	if err != nil {
		return "", fmt.Errorf("edit service: failed to compute relative path: %w", err)
	}
	if validateEditFileScope(relFromRoot, denied...) != nil {
		return "", &SecurityError{Path: targetCanon}
	}
	return relFromRoot, nil
}

func canonicalizeWriteTarget(absPath string) (string, error) {
	targetCanon, err := filepath.EvalSymlinks(absPath)
	if err == nil {
		return targetCanon, nil
	}
	if !os.IsNotExist(err) {
		return "", fmt.Errorf("edit service: failed to canonicalize file path: %w", err)
	}
	// File does not exist yet — evaluate parent directory instead.
	parentCanon, parentErr := filepath.EvalSymlinks(filepath.Dir(absPath))
	if parentErr != nil {
		return "", fmt.Errorf("edit service: failed to canonicalize parent directory: %w", parentErr)
	}
	return filepath.Join(parentCanon, filepath.Base(absPath)), nil
}

func writeAtomicFile(targetCanon, content string) error {
	dir := filepath.Dir(targetCanon)
	base := filepath.Base(targetCanon)
	mode := os.FileMode(0o644)
	if info, statErr := os.Stat(targetCanon); statErr == nil {
		mode = info.Mode().Perm()
	} else if !os.IsNotExist(statErr) {
		return fmt.Errorf("edit service: failed to stat %q: %w", targetCanon, statErr)
	}
	tmpFile, err := os.CreateTemp(dir, base+".*.tmp")
	if err != nil {
		return fmt.Errorf("edit service: failed to create temp file for %q: %w", targetCanon, err)
	}
	tmpPath := tmpFile.Name()
	removeTmp := func() {
		// Best-effort temp cleanup; the caller receives the primary write/chmod/close/rename error.
		_ = os.Remove(tmpPath)
	}

	if err := tmpFile.Chmod(mode); err != nil {
		_ = tmpFile.Close() // Best-effort close before removing temp file.
		removeTmp()
		return fmt.Errorf("edit service: failed to set mode on temp file %q: %w", tmpPath, err)
	}
	_, writeErr := tmpFile.WriteString(content)
	closeErr := tmpFile.Close()
	if writeErr != nil {
		removeTmp()
		return fmt.Errorf("edit service: failed to write to temp file %q: %w", tmpPath, writeErr)
	}
	if closeErr != nil {
		removeTmp()
		return fmt.Errorf("edit service: failed to close temp file %q: %w", tmpPath, closeErr)
	}
	if err := os.Rename(tmpPath, targetCanon); err != nil {
		removeTmp()
		return fmt.Errorf("edit service: failed to rename %q to %q: %w", tmpPath, targetCanon, err)
	}
	return nil
}
