package templates

import (
	"fmt"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"strings"

	"github.com/jwwelbor/shark-task-manager/internal/sharkdata"
)

// IncludeDepthCap is the maximum nesting depth for {{include:}} directives.
// A depth >= IncludeDepthCap during resolution is treated as a cycle / runaway
// recursion and aborts with an error.
const IncludeDepthCap = 5

// IncludeSizeWarnBytes is the threshold above which an inlined file logs a
// warning. The render still succeeds; the warning is informational so authors
// can spot prompts that have grown beyond a comfortable single-prompt budget.
const IncludeSizeWarnBytes = 50 * 1024 // 50KB

// includeDirectivePattern is sourced from sharkdata.IncludeDirectivePattern
// so static validation and render-time resolution share one regex definition.

// skillRelativePathPattern spots a body that mentions a sibling file or
// directory of its skill.
var skillRelativePathPattern = regexp.MustCompile(`(?:^|[^\w./-])(?:\.\./|(?:\.\./)*(?:workflows|context|references|assets|scripts)/)`)

// IncludeResolver resolves {{include:}} (and {{augment:}}) directives against
// a Shark 2.0 data root. Override resolution: a file at
// <dataRoot>/overrides/<path> fully replaces <dataRoot>/<path> — never merges.
//
// IncludeResolver is independent of Go's text/template; callers preprocess
// source text with Resolve before handing it to template.Parse.
type IncludeResolver struct {
	// dataRoot is the directory under which include paths resolve. For Shark
	// 2.0 this is the `shark-data/` directory (the parent of `prompts/`,
	// `skills/`, `agents/`, `overrides/`).
	dataRoot string

	// useEmbed enables hybrid resolution: when a file is not found on disk,
	// the resolver falls back to the embedded canonical tree (sharkdata.ReadEmbedded).
	// This allows zero-config operation without requiring `shark install-shark-data`.
	useEmbed bool

	// warnFn is called when an inlined file's size exceeds
	// IncludeSizeWarnBytes. Defaults to writing to os.Stderr; tests inject
	// their own to capture warnings.
	warnFn func(path string, size int)
}

// NewIncludeResolver constructs an IncludeResolver against the given data
// root. dataRoot may be empty — in that case Resolve becomes a no-op for any
// include directive (returns the directive's literal text).
func NewIncludeResolver(dataRoot string) *IncludeResolver {
	return &IncludeResolver{
		dataRoot: dataRoot,
		warnFn: func(path string, size int) {
			fmt.Fprintf(os.Stderr,
				"[shark] warning: included file %s is %d bytes (>%d threshold) — consider splitting\n",
				path, size, IncludeSizeWarnBytes,
			)
		},
	}
}

// NewIncludeResolverWithEmbed constructs an IncludeResolver with hybrid
// embed/disk resolution. When a file is not found on disk (under dataRoot),
// it falls back to the embedded canonical shark-data/ tree. dataRoot may be
// empty — disk lookup is skipped but embed fallback still applies.
//
// Precedence order:
//  1. <dataRoot>/overrides/<path>   (disk override, wins always)
//  2. <dataRoot>/<path>             (disk default)
//  3. embedded canonical tree       (zero-config backstop)
func NewIncludeResolverWithEmbed(dataRoot string) *IncludeResolver {
	r := NewIncludeResolver(dataRoot)
	r.useEmbed = true
	return r
}

// Resolve preprocesses content by inlining all {{include: <path>}} and
// {{augment: <path>}} directives. Resolution is recursive (included files may
// contain their own includes); cycle detection is enforced by a depth cap of
// IncludeDepthCap.
//
// Override semantics: for each include, <dataRoot>/overrides/<path> is checked
// first; if it exists, its content replaces the default at <dataRoot>/<path>.
// Override files are never merged with defaults — they win or they're absent.
//
// If dataRoot is empty and embed fallback is disabled, include directives are
// left in place verbatim. Embed-aware resolvers still resolve includes from the
// embedded bundle.
func (r *IncludeResolver) Resolve(content string) (string, error) {
	if r.dataRoot == "" && !r.useEmbed {
		return content, nil
	}
	return r.resolveDepth(content, 0, map[string]bool{})
}

func (r *IncludeResolver) resolveDepth(content string, depth int, visited map[string]bool) (string, error) {
	if depth >= IncludeDepthCap {
		return "", fmt.Errorf("include resolution exceeded depth cap of %d (likely cycle or runaway recursion)", IncludeDepthCap)
	}

	var firstErr error
	result := sharkdata.IncludeDirectivePattern.ReplaceAllStringFunc(content, func(match string) string {
		if firstErr != nil {
			return match
		}
		resolved, err := r.resolveSingleDirective(match, depth, visited)
		if err != nil {
			firstErr = err
			return match
		}
		return resolved
	})

	if firstErr != nil {
		return "", firstErr
	}
	return result, nil
}

func (r *IncludeResolver) resolveSingleDirective(match string, depth int, visited map[string]bool) (string, error) {
	submatches := sharkdata.IncludeDirectivePattern.FindStringSubmatch(match)
	if len(submatches) != 3 {
		return match, nil
	}
	includePath := submatches[2]

	resolvedPath, fileContent, err := r.resolveContent(includePath)
	if err != nil {
		return "", err
	}
	if visited[resolvedPath] {
		return "", fmt.Errorf("include cycle detected: %s already on the include stack", resolvedPath)
	}
	if len(fileContent) > IncludeSizeWarnBytes && r.warnFn != nil {
		r.warnFn(resolvedPath, len(fileContent))
	}

	body := string(fileContent)
	if filepath.Ext(resolvedPath) == ".md" || strings.HasSuffix(resolvedPath, ".md") {
		body = stripFrontmatter(body)
	}

	visited[resolvedPath] = true
	nested, err := r.resolveDepth(body, depth+1, visited)
	delete(visited, resolvedPath)
	if err != nil {
		return "", err
	}
	return bundledSkillNote(includePath, body) + nested, nil
}

// bundledSkillNote tells a worker how to read the files an inlined skill
// mentions: once the body is inlined its location is gone, and the relative
// paths would otherwise look like project files. Non-skill includes get no note.
func bundledSkillNote(includePath, body string) string {
	parts := strings.Split(path.Clean(strings.TrimSpace(includePath)), "/")
	if len(parts) < 3 || parts[0] != "skills" || path.Ext(includePath) != ".md" || !skillRelativePathPattern.MatchString(body) {
		return ""
	}
	name := parts[1]
	note := fmt.Sprintf("> Bundled `%s` skill: the relative paths below are not project files. Read them with `shark skill get %s <path>`.", name, name)
	if dir := strings.Join(parts[2:len(parts)-1], "/"); dir != "" {
		note += fmt.Sprintf(" A path starting `../` is relative to `%s/` (for example, read `../context/foo.md` with `shark skill get %s context/foo.md`).", dir, name)
	}
	return note + "\n\n"
}

// resolveContent resolves an include path to its content using the hybrid
// embed/disk precedence:
//  1. <dataRoot>/overrides/<path>   (disk override)
//  2. <dataRoot>/<path>             (disk default)
//  3. embedded canonical tree       (zero-config backstop, when useEmbed=true)
//
// Returns (resolvedKey, content, error). resolvedKey is the disk path for disk
// files, or "embed:<relPath>" for embedded files (used for cycle detection).
func (r *IncludeResolver) resolveContent(includePath string) (resolvedKey string, content []byte, err error) {
	cleanedPath, osPath, err := cleanIncludePath(includePath)
	if err != nil {
		return "", nil, err
	}

	if r.dataRoot != "" {
		if key, data, found, diskErr := readDiskInclude(r.dataRoot, osPath); diskErr != nil {
			return "", nil, diskErr
		} else if found {
			return key, data, nil
		}
	}

	if r.useEmbed {
		if data, readErr := sharkdata.ReadEmbedded(cleanedPath); readErr == nil {
			return "embed:" + cleanedPath, data, nil
		}
	}

	if r.dataRoot != "" {
		return "", nil, fmt.Errorf("include not found: %s (looked under %s and %s/overrides/)", cleanedPath, r.dataRoot, r.dataRoot)
	}
	return "", nil, fmt.Errorf("include not found: %s (no disk data root and embed fallback %v)", cleanedPath, r.useEmbed)
}

func cleanIncludePath(includePath string) (cleanedPath, osPath string, err error) {
	cleanedPath = strings.TrimSpace(includePath)
	if cleanedPath == "" {
		return "", "", fmt.Errorf("include path is empty")
	}
	if filepath.IsAbs(cleanedPath) {
		return "", "", fmt.Errorf("include path must be relative to data root: %q", cleanedPath)
	}
	osPath = filepath.FromSlash(cleanedPath)
	if cleaned := filepath.Clean(osPath); cleaned == ".." || strings.HasPrefix(cleaned, ".."+string(filepath.Separator)) {
		return "", "", fmt.Errorf("include path must not escape the data root: %q", cleanedPath)
	}
	return cleanedPath, osPath, nil
}

func readDiskInclude(dataRoot, osPath string) (resolvedKey string, content []byte, found bool, err error) {
	for _, candidate := range []string{
		filepath.Join(dataRoot, "overrides", osPath),
		filepath.Join(dataRoot, osPath),
	} {
		if _, statErr := os.Stat(candidate); statErr == nil {
			data, readErr := os.ReadFile(candidate)
			if readErr != nil {
				return "", nil, false, fmt.Errorf("failed to read include %s: %w", candidate, readErr)
			}
			return candidate, data, true, nil
		}
	}
	return "", nil, false, nil
}
