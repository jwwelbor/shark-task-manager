package viewer_test

import (
	"io/fs"
	"os/exec"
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
	htmlInlineHandlerRe = regexp.MustCompile(`(?i)\bon[a-z]+\s*=([^=]|$)`)
	domPropAssignRe     = regexp.MustCompile(`(?i)\.\s*on[a-z]+\s*=`)
	jsDeclAssignRe      = regexp.MustCompile(`\b(?:const|let|var)\s+on[A-Za-z]+\s*=`)
	shellStyleAttrRe    = regexp.MustCompile(`(?i)\bstyle\s*=`)
	scriptTagRe         = regexp.MustCompile(`(?is)<script\b([^>]*)>(.*?)</script>`)
	scriptSrcAttrRe     = regexp.MustCompile(`(?i)\bsrc\s*=\s*["']/assets/[^"']+["']`)
	esmAnyImportPathRe  = regexp.MustCompile(`(?m)^import\s+(?:[^;'"]*?\s+from\s+)?['"](\./[^'"]+)['"]`)
	esmImportFromRe     = regexp.MustCompile(`(?m)^import\s+\{([^}]+)\}\s+from\s+['"](\./[^'"]+)['"]`)
	esmExportListRe     = regexp.MustCompile(`(?m)^export\s+\{([^}]+)\}`)
	actionsUseRe        = regexp.MustCompile(`\bactions\.([A-Za-z_][A-Za-z0-9_]*)`)
	actionsAssignRe     = regexp.MustCompile(`(?s)Object\.assign\(actions,\s*\{([^}]+)\}\)`)
	cssExternalURLRe    = regexp.MustCompile(`(?i)url\(\s*['"]?(?:https?:|//)`)
	cssExternalImportRe = regexp.MustCompile(`(?i)@import\s+['"]?(?:url\(\s*['"]?)?(?:https?:|//)`)
	externalAssetURLRe  = regexp.MustCompile(`(?i)(?:src|href)\s*=\s*["']https?://`)
	fetchMethodRe       = regexp.MustCompile(`(?i)\bmethod\s*:\s*['"]([a-z]+)['"]`)
	inlineObjLiteralRe  = regexp.MustCompile(`(?s)^\s*\{.*\}\s*$`)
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

func assertCSSRuleContains(t *testing.T, cssText, selector string, wantDecls ...string) {
	t.Helper()
	re := regexp.MustCompile(regexp.QuoteMeta(selector) + `\s*\{([^}]*)\}`)
	m := re.FindStringSubmatch(cssText)
	require.Len(t, m, 2, "01-base-layout.css missing rule block for %s", selector)
	for _, decl := range wantDecls {
		assert.Contains(t, m[1], decl, "CSS rule %s must declare %q", selector, decl)
	}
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
		assert.False(t, cssExternalURLRe.MatchString(text), "%s must not reference off-origin url()", name)
		assert.False(t, cssExternalImportRe.MatchString(text), "%s must not reference off-origin @import", name)
		assert.Contains(t, shell, `href="/assets/css/`+name+`"`, "viewer.html must link stylesheet %s", name)
		if name == "01-base-layout.css" {
			assertCSSRuleContains(t, text, "#header-pick-folder-btn", "display: none;")
			assertCSSRuleContains(t, text, "#spec-modal", "display: none;", "position: fixed;")
		}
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

		matches := esmAnyImportPathRe.FindAllStringSubmatch(text, -1)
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

func splitCommaIdents(list string) []string {
	parts := strings.Split(list, ",")
	out := make([]string, 0, len(parts))
	for _, p := range parts {
		if id := strings.TrimSpace(p); id != "" {
			out = append(out, id)
		}
	}
	return out
}

func assertModuleImportsAndActions(t *testing.T, jsNames []string, textsByFile map[string]string) {
	t.Helper()
	exportsByFile := make(map[string]map[string]bool, len(jsNames))
	for _, name := range jsNames {
		exps := make(map[string]bool)
		for _, m := range esmExportListRe.FindAllStringSubmatch(textsByFile[name], -1) {
			for _, id := range splitCommaIdents(m[1]) {
				exps[id] = true
			}
		}
		exportsByFile[name] = exps
	}

	appAssign := actionsAssignRe.FindStringSubmatch(textsByFile["app.js"])
	require.Len(t, appAssign, 2, "app.js must populate Object.assign(actions, { ... })")
	registered := make(map[string]bool)
	for _, id := range splitCommaIdents(appAssign[1]) {
		registered[id] = true
	}

	for _, name := range jsNames {
		text := textsByFile[name]
		for _, m := range esmImportFromRe.FindAllStringSubmatch(text, -1) {
			target := filepath.Base(m[2])
			for _, id := range splitCommaIdents(m[1]) {
				assert.True(t, exportsByFile[target][id], "%s imports %q from %s, which does not export it", name, id, target)
			}
		}
		for _, m := range actionsUseRe.FindAllStringSubmatch(text, -1) {
			if m[1] == "js" {
				continue
			}
			assert.True(t, registered[m[1]], "%s uses actions.%s, which is not registered in app.js", name, m[1])
		}
	}
}

func TestModularAssets_AllESModulesParseLinkAndRegisterActions(t *testing.T) {
	jsNames := listEmbeddedAssetNames(t, viewer.JSFS, "assets/js", ".js")
	textsByFile := make(map[string]string, len(jsNames))
	for _, name := range jsNames {
		data, err := fs.ReadFile(viewer.JSFS, "assets/js/"+name)
		require.NoError(t, err)
		textsByFile[name] = string(data)
	}
	assertModuleImportsAndActions(t, jsNames, textsByFile)

	nodePath, err := exec.LookPath("node")
	require.NoError(t, err, "node is required for ESM syntax parse check")
	for _, name := range jsNames {
		cmd := exec.CommandContext(t.Context(), nodePath, "--input-type=module", "--check")
		cmd.Stdin = strings.NewReader(textsByFile[name])
		out, runErr := cmd.CombinedOutput()
		assert.NoError(t, runErr, "ESM syntax check failed for %s:\n%s", name, string(out))
	}
	badCmd := exec.CommandContext(t.Context(), nodePath, "--input-type=module", "--check")
	badCmd.Stdin = strings.NewReader("export { broken( };\n")
	assert.Error(t, badCmd.Run(), "negative control: broken ESM syntax must fail --check")
}

func hasInlineHTMLHandler(text string) bool {
	cleaned := domPropAssignRe.ReplaceAllString(text, ".__dom_prop__=")
	cleaned = jsDeclAssignRe.ReplaceAllString(cleaned, "__decl__=")
	return htmlInlineHandlerRe.MatchString(cleaned)
}

func firstTopLevelComma(args string) int {
	var st jsScanState
	paren := 0
	for i := 0; i < len(args); i++ {
		ch := args[i]
		if st.quote == 0 && !st.lineComment && !st.blockComment {
			switch ch {
			case '(':
				paren++
				continue
			case ')':
				paren--
				continue
			case ',':
				if st.depth == 0 && paren == 0 {
					return i
				}
				continue
			}
		}
		next, _ := st.step(args, i)
		i = next
	}
	return -1
}

func classifyFetchMethod(args string) string {
	comma := firstTopLevelComma(args)
	firstArg := args
	if comma >= 0 {
		firstArg = args[:comma]
	}
	if strings.Contains(firstArg, "Request") {
		return "DYNAMIC"
	}
	if comma < 0 {
		return "GET"
	}
	opts := strings.TrimSpace(args[comma+1:])
	if opts == "" {
		return "GET"
	}
	if !inlineObjLiteralRe.MatchString(opts) || strings.Contains(opts, "...") {
		return "DYNAMIC"
	}
	if m := fetchMethodRe.FindStringSubmatch(opts); len(m) == 2 {
		return strings.ToUpper(m[1])
	}
	if strings.Contains(opts, "method") {
		return "DYNAMIC"
	}
	return "GET"
}

func TestModularAssets_GuardNegativeControls(t *testing.T) {
	assert.Equal(t, "DYNAMIC", classifyFetchMethod("'/x', optsVar"))
	assert.Equal(t, "DYNAMIC", classifyFetchMethod("'/x', { method }"))
	assert.Equal(t, "DYNAMIC", classifyFetchMethod("'/x', { method: `POST` }"))
	assert.Equal(t, "DYNAMIC", classifyFetchMethod("'/x', { ...opts }"))
	assert.Equal(t, "DYNAMIC", classifyFetchMethod("new Request('/x', { method: 'POST' })"))
	assert.Equal(t, "POST", classifyFetchMethod("'/x', { method: 'POST', headers: mutationHeaders() }"))
	assert.Equal(t, "GET", classifyFetchMethod("'/x'"))

	assert.True(t, hasInlineHTMLHandler(`<div data="${a > b}" onclick=boom()></div>`))
	assert.True(t, hasInlineHTMLHandler(`<img onerror="alert(1)">`))
	assert.True(t, hasInlineHTMLHandler(`<details ontoggle="x()"></details>`))
	assert.True(t, hasInlineHTMLHandler(`<div onpointerdown=f()></div>`))
	assert.False(t, hasInlineHTMLHandler(`sidebarContent.onclick = function(e) {};`))
	assert.False(t, hasInlineHTMLHandler(`const onSelect = () => {}; let onClose = null; var one = 1;`))
	assert.False(t, hasInlineHTMLHandler(`if (only === x || one == 1) {}`))
	assert.True(t, hasInlineHTMLHandler(`const onSelect = '<div onclick="evil()"></div>';`))

	for _, imp := range []struct {
		src  string
		want string
	}{
		{`import def from './a.js';`, `./a.js`},
		{`import * as ns from './b.js';`, `./b.js`},
		{`import './c.js';`, `./c.js`},
		{"import {\n  a,\n  b,\n} from './d.js';", `./d.js`},
	} {
		m := esmAnyImportPathRe.FindStringSubmatch(imp.src)
		require.Len(t, m, 2, "import regex missed %q", imp.src)
		assert.Equal(t, imp.want, m[1])
	}
	multi := esmAnyImportPathRe.FindAllStringSubmatch("import './c.js';\nimport {\n  a,\n} from './d.js';", -1)
	require.Len(t, multi, 2, "consecutive side-effect and multi-line imports must both match")
	assert.Equal(t, `./c.js`, multi[0][1])
	assert.Equal(t, `./d.js`, multi[1][1])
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
	assert.False(t, hasInlineHTMLHandler(shell), "viewer.html shell must not contain inline on*= attributes")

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
		assert.False(t, hasInlineHTMLHandler(text), "%s must not emit inline HTML on*= event-handler attributes", name)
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
