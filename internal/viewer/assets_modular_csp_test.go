package viewer_test

import (
	"io/fs"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	viewer "github.com/jwwelbor/shark-task-manager/internal/viewer"
)

const (
	maxNonVendorAssetLines = 500
	maxViewerShellLines    = 120
)

var (
	htmlInlineHandlerRe = regexp.MustCompile(`<[^>` + "`" + `]*\bon[a-z]+\s*=\s*["']`)
	shellHandlerAttrRe  = regexp.MustCompile(`(?i)\bon[a-z]+\s*=`)
	shellStyleAttrRe    = regexp.MustCompile(`(?i)\bstyle\s*=`)
	scriptTagRe         = regexp.MustCompile(`(?is)<script\b([^>]*)>(.*?)</script>`)
	scriptSrcAttrRe     = regexp.MustCompile(`(?i)\bsrc\s*=\s*["']/assets/[^"']+["']`)
	esmImportFromRe     = regexp.MustCompile(`(?m)^import\s+[^;]*?\sfrom\s+['"](\./[^'"]+)['"]`)
	externalAssetURLRe  = regexp.MustCompile(`(?i)(?:src|href)\s*=\s*["']https?://`)
	fetchMethodRe       = regexp.MustCompile(`(?i)\bmethod\s*:\s*['"]([a-z]+)['"]`)
	dynamicMethodRe     = regexp.MustCompile(`\bmethod\s*:\s*[a-zA-Z_]`)
)

// requiredShellIDs lists all 21 DOM IDs promised by I-01 to E45-F02.
var requiredShellIDs = []string{
	"app",
	"header",
	"header-left",
	"header-dashboard-btn",
	"header-sprint-btn",
	"header-pills",
	"header-right",
	"header-refresh-btn",
	"header-pick-folder-btn",
	"body-row",
	"sidebar",
	"sidebar-content",
	"sidebar-resizer",
	"content",
	"pick-folder-screen",
	"pick-folder-btn",
	"toast-container",
	"spec-modal",
	"spec-modal-inner",
	"spec-modal-close",
	"spec-modal-body",
}

func countLines(content string) int {
	trimmed := strings.TrimSuffix(content, "\n")
	if trimmed == "" {
		return 0
	}
	return strings.Count(trimmed, "\n") + 1
}

func listEmbeddedAssetNames(t *testing.T, fsys fs.FS, dir, ext string) []string {
	t.Helper()
	entries, err := fs.ReadDir(fsys, dir)
	require.NoError(t, err, "ReadDir %s", dir)
	names := make([]string, 0, len(entries))
	for _, entry := range entries {
		require.False(t, entry.IsDir(), "unexpected subdirectory %s/%s", dir, entry.Name())
		require.True(t, strings.HasSuffix(entry.Name(), ext), "unexpected extension in %s/%s", dir, entry.Name())
		names = append(names, entry.Name())
	}
	sort.Strings(names)
	return names
}

func assertMacroOrderCoverage(t *testing.T, label string, actual, ordered []string) {
	t.Helper()
	got := append([]string(nil), ordered...)
	sort.Strings(got)
	assert.Equal(t, actual, got, "%s macro order list must match embedded files exactly", label)
}

func checkImportGraphAcyclic(t *testing.T, graph map[string][]string) {
	t.Helper()
	const (
		unvisited = 0
		visiting  = 1
		visited   = 2
	)
	color := make(map[string]int, len(graph))
	var stack []string
	var dfs func(node string)
	dfs = func(node string) {
		color[node] = visiting
		stack = append(stack, node)
		for _, next := range graph[node] {
			if _, ok := graph[next]; !ok {
				t.Errorf("module %s imports missing target %s", node, next)
				continue
			}
			switch color[next] {
			case visiting:
				t.Errorf("circular ES module import detected: %s -> %s (stack: %v)", node, next, stack)
			case unvisited:
				dfs(next)
			}
		}
		stack = stack[:len(stack)-1]
		color[node] = visited
	}
	for _, node := range sortedKeys(graph) {
		if color[node] == unvisited {
			dfs(node)
		}
	}
}

func sortedKeys(m map[string][]string) []string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	return keys
}

func TestModularAssets_SizeCapOfflineAndAcyclicImports(t *testing.T) {
	shell := string(viewer.ViewerHTML)
	require.True(t, utf8.ValidString(shell), "viewer.html must be valid UTF-8")
	assert.LessOrEqual(t, countLines(shell), maxViewerShellLines, "viewer.html shell must stay <= %d LOC", maxViewerShellLines)
	assert.NotContains(t, shell, "cdn.jsdelivr.net")
	assert.False(t, externalAssetURLRe.MatchString(shell), "viewer.html must not load external HTTP(S) assets")

	for _, id := range requiredShellIDs {
		assert.Contains(t, shell, `id="`+id+`"`, "viewer.html shell missing I-01 DOM id %q", id)
	}

	cssNames := listEmbeddedAssetNames(t, viewer.CSSFS, "assets/css", ".css")
	assertMacroOrderCoverage(t, "CSSFS", cssNames, cssFilesInMacroOrder)
	for _, name := range cssNames {
		data, err := fs.ReadFile(viewer.CSSFS, "assets/css/"+name)
		require.NoError(t, err)
		text := string(data)
		assert.True(t, utf8.ValidString(text), "%s must be valid UTF-8", name)
		assert.LessOrEqual(t, countLines(text), maxNonVendorAssetLines, "%s exceeds %d LOC", name, maxNonVendorAssetLines)
		assert.NotContains(t, text, "cdn.jsdelivr.net", "%s must not reference CDN", name)
		assert.Contains(t, shell, `href="/assets/css/`+name+`"`, "viewer.html must link stylesheet %s", name)
	}

	jsNames := listEmbeddedAssetNames(t, viewer.JSFS, "assets/js", ".js")
	assertMacroOrderCoverage(t, "JSFS", jsNames, jsFilesInMacroOrder)
	graph := make(map[string][]string, len(jsNames))
	for _, name := range jsNames {
		data, err := fs.ReadFile(viewer.JSFS, "assets/js/"+name)
		require.NoError(t, err)
		text := string(data)
		assert.True(t, utf8.ValidString(text), "%s must be valid UTF-8", name)
		assert.LessOrEqual(t, countLines(text), maxNonVendorAssetLines, "%s exceeds %d LOC", name, maxNonVendorAssetLines)
		assert.NotContains(t, text, "cdn.jsdelivr.net", "%s must not reference CDN", name)
		assert.False(t, externalAssetURLRe.MatchString(text), "%s must not emit external HTTP(S) src/href", name)

		matches := esmImportFromRe.FindAllStringSubmatch(text, -1)
		deps := make([]string, 0, len(matches))
		for _, m := range matches {
			deps = append(deps, filepath.Base(m[1]))
		}
		graph[name] = deps
	}
	checkImportGraphAcyclic(t, graph)
}

func extractFetchCallArgs(src string, openParen int) string {
	var st jsScanState
	for i := openParen; i < len(src); i++ {
		ch := src[i]
		if st.quote == 0 && !st.lineComment && !st.blockComment {
			switch ch {
			case '(':
				st.depth++
			case ')':
				st.depth--
				if st.depth == 0 {
					return src[openParen+1 : i]
				}
			case '{', '}':
				// Track quotes/comments without altering paren depth.
			default:
				next, _ := st.step(src, i)
				i = next
			}
			continue
		}
		next, _ := st.step(src, i)
		i = next
	}
	return src[openParen:]
}

func isCommentedFetch(src string, idx int) bool {
	lineStart := strings.LastIndexByte(src[:idx], '\n') + 1
	prefix := strings.TrimSpace(src[lineStart:idx])
	return strings.HasPrefix(prefix, "//") || strings.HasPrefix(prefix, "*") || strings.HasPrefix(prefix, "/*")
}

func isStandaloneFetchCall(src string, pos int) bool {
	if isCommentedFetch(src, pos) {
		return false
	}
	if pos == 0 {
		return true
	}
	prev := src[pos-1]
	return !((prev >= 'a' && prev <= 'z') || (prev >= 'A' && prev <= 'Z') || (prev >= '0' && prev <= '9') || prev == '_')
}

func classifyFetchMethod(args string) string {
	if m := fetchMethodRe.FindStringSubmatch(args); len(m) == 2 {
		return strings.ToUpper(m[1])
	}
	if dynamicMethodRe.MatchString(args) {
		return "DYNAMIC"
	}
	return "GET"
}

func scanModuleFetches(t *testing.T, name, text string) int {
	t.Helper()
	mutating := 0
	for offset := 0; ; {
		idx := strings.Index(text[offset:], "fetch(")
		if idx < 0 {
			return mutating
		}
		pos := offset + idx
		offset = pos + len("fetch(")
		if !isStandaloneFetchCall(text, pos) {
			continue
		}
		args := extractFetchCallArgs(text, pos+len("fetch"))
		method := classifyFetchMethod(args)
		if method == "GET" || method == "HEAD" {
			continue
		}
		mutating++
		assert.Contains(t, args, "headers: mutationHeaders(",
			"%s: non-GET/HEAD fetch (method=%s) must attach headers: mutationHeaders(...): %s", name, method, args)
	}
}

func TestModularAssets_ZeroInlineAndExhaustiveCSRFFetchScan(t *testing.T) {
	shell := string(viewer.ViewerHTML)
	assert.NotContains(t, strings.ToLower(shell), "<style", "viewer.html shell must not contain <style> blocks")
	assert.False(t, shellStyleAttrRe.MatchString(shell), "viewer.html shell must not contain static style= attributes")
	assert.False(t, shellHandlerAttrRe.MatchString(shell), "viewer.html shell must not contain inline on*= attributes")

	scripts := scriptTagRe.FindAllStringSubmatch(shell, -1)
	require.Len(t, scripts, 5, "viewer.html must include exactly 4 vendor scripts and 1 module entry script")
	for _, s := range scripts {
		assert.True(t, scriptSrcAttrRe.MatchString(s[1]), "script tag must load local /assets/ src: %q", s[1])
		assert.Empty(t, strings.TrimSpace(s[2]), "script tag must not have inline body: %q", s[1])
	}

	jsNames := listEmbeddedAssetNames(t, viewer.JSFS, "assets/js", ".js")
	mutatingCount := 0
	for _, name := range jsNames {
		data, err := fs.ReadFile(viewer.JSFS, "assets/js/"+name)
		require.NoError(t, err)
		text := string(data)
		assert.NotContains(t, text, `onclick="selectSprintItem`, "%s must not contain removed duplicate L7309 onclick", name)
		assert.False(t, htmlInlineHandlerRe.MatchString(text), "%s must not emit inline HTML on*= event-handler attributes", name)
		mutatingCount += scanModuleFetches(t, name, text)
	}
	assert.Equal(t, 6, mutatingCount, "expected exactly 6 non-GET/HEAD fetch calls across assets/js/*.js")
}

func TestModularAssets_DOMPurifyForbidsStyleTagsAndAttrs(t *testing.T) {
	data, err := fs.ReadFile(viewer.JSFS, "assets/js/markdown-mermaid.js")
	require.NoError(t, err)
	fn := extractJSFunction(t, string(data), "function renderMarkdownFromString(")
	assert.Contains(t, fn, "FORBID_TAGS: ['style']", "DOMPurify must forbid <style> tags in Markdown")
	assert.Contains(t, fn, "FORBID_ATTR: ['style']", "DOMPurify must forbid style= attributes in Markdown")
	assert.Contains(t, fn, "USE_PROFILES: { html: true }", "DOMPurify must keep html profile for mermaid fences")
	assert.Less(t, strings.Index(fn, "DOMPurify.sanitize("), strings.Index(fn, "renderMermaidIn("),
		"DOMPurify sanitization must execute before Mermaid rendering")
}
