package services

import (
	"path"
	"path/filepath"
	"strings"
)

// deniedPathSegments lists exact directory or file segments blocked for both
// viewer reads and edits at any depth inside projectRoot.
var deniedPathSegments = map[string]bool{
	".git":                 true,
	".shark":               true,
	".shark-backups":       true,
	".shark-run-worktrees": true,
	".sharkconfig.json":    true,
}

// deniedFileSuffixes lists lowercased filename suffixes blocked for both
// viewer reads and edits at any depth inside projectRoot.
var deniedFileSuffixes = []string{
	".db",
	".db-wal",
	".db-shm",
	".db-journal",
	".sqlite",
	".sqlite-wal",
	".sqlite-shm",
	".sqlite-journal",
	".sqlite3",
	".sqlite3-wal",
	".sqlite3-shm",
	".sqlite3-journal",
	".pem",
	".key",
}

// allowedWriteExtensions lists lowercased file extensions permitted for
// PUT /api/v1/edit/file (EditService.WriteFile).
var allowedWriteExtensions = map[string]bool{
	".md":       true,
	".markdown": true,
	".yaml":     true,
	".yml":      true,
	".txt":      true,
	".mmd":      true,
}

// validateReadFileScope rejects sensitive paths inside projectRoot for viewer
// read and folder-browse operations while allowing non-markdown files.
func validateReadFileScope(relFromRoot string, deniedPaths ...string) error {
	if isDeniedPath(relFromRoot, deniedPaths...) {
		return &SecurityError{Path: relFromRoot}
	}
	return nil
}

// validateEditFileScope rejects sensitive paths and non-documentation file
// extensions inside projectRoot for viewer write operations.
func validateEditFileScope(relFromRoot string, deniedPaths ...string) error {
	if err := validateReadFileScope(relFromRoot, deniedPaths...); err != nil {
		return err
	}
	if !isAllowedWriteExtension(relFromRoot) {
		return &SecurityError{Path: relFromRoot}
	}
	return nil
}

// isDeniedPath reports whether relFromRoot matches a sensitive path segment,
// sensitive file suffix, or configured extra denied path.
func isDeniedPath(relFromRoot string, deniedPaths ...string) bool {
	norm := normalizePolicyRelPath(relFromRoot)
	if norm == "" {
		return false
	}
	for _, seg := range strings.Split(norm, "/") {
		if isDeniedSegment(seg) {
			return true
		}
	}
	if hasDeniedSuffix(path.Base(norm)) {
		return true
	}
	return matchesExtraDeniedPath(norm, deniedPaths)
}

func isDeniedSegment(seg string) bool {
	return deniedPathSegments[seg] || seg == ".env" || strings.HasPrefix(seg, ".env.")
}

func hasDeniedSuffix(base string) bool {
	for _, suffix := range deniedFileSuffixes {
		if strings.HasSuffix(base, suffix) {
			return true
		}
	}
	return false
}

func isAllowedWriteExtension(relFromRoot string) bool {
	ext := strings.ToLower(path.Ext(normalizePolicyRelPath(relFromRoot)))
	return allowedWriteExtensions[ext]
}

func matchesExtraDeniedPath(norm string, deniedPaths []string) bool {
	for _, raw := range deniedPaths {
		denied := normalizePolicyRelPath(raw)
		if denied == "" {
			continue
		}
		if norm == denied || strings.HasPrefix(norm, denied+"/") {
			return true
		}
	}
	return false
}

func normalizePolicyRelPath(rel string) string {
	cleaned := filepath.ToSlash(filepath.Clean(rel))
	if cleaned == "." || cleaned == "" {
		return ""
	}
	return strings.ToLower(strings.TrimPrefix(cleaned, "./"))
}

// resolveDeniedPaths converts configured sensitive file paths (such as
// database.auth_token_file) into project-relative paths when they resolve
// inside projectRoot. Empty entries and direct JWT values are skipped.
func resolveDeniedPaths(absRoot, rootCanon string, configured ...string) []string {
	var denied []string
	for _, raw := range configured {
		denied = append(denied, resolveSingleDeniedPath(absRoot, rootCanon, raw)...)
	}
	return denied
}

func resolveSingleDeniedPath(absRoot, rootCanon, raw string) []string {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" || strings.HasPrefix(trimmed, "eyJ") {
		return nil
	}
	absCandidate := trimmed
	if !filepath.IsAbs(absCandidate) {
		absCandidate = filepath.Join(absRoot, absCandidate)
	}
	absCandidate = filepath.Clean(absCandidate)

	var out []string
	if isContained(absRoot, absCandidate) {
		if rel, err := filepath.Rel(absRoot, absCandidate); err == nil {
			out = append(out, rel)
		}
	}
	canon, err := filepath.EvalSymlinks(absCandidate)
	if err == nil && isContained(rootCanon, canon) {
		if rel, relErr := filepath.Rel(rootCanon, canon); relErr == nil {
			out = append(out, rel)
		}
	}
	return out
}
